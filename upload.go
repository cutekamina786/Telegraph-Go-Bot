package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
)

// Downloads/uploads can be slow on free hosts, but must never hang forever.
var downloadClient = &http.Client{Timeout: 3 * time.Minute}
var uploadClient = &http.Client{Timeout: 3 * time.Minute}

// A normal Telegram bot can download files up to 20 MB only (Bot API limit), so 20 MB is the
// real maximum. MAX_UPLOAD_MB can lower it (default and cap: 20).
const botAPIDownloadLimitMB = 20

func maxUploadBytes() int64 {
	mb := int64(20)
	if v := os.Getenv("MAX_UPLOAD_MB"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			mb = n
		}
	}
	if mb > botAPIDownloadLimitMB {
		mb = botAPIDownloadLimitMB
	}
	return mb * 1024 * 1024
}

func humanSize(n int64) string {
	return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
}

// Instant media -> link. Every image / video sent or forwarded to the bot gets its link
// immediately, without asking anything. Other files (pdf, py, html, ...) are ignored.
// While a /Npost session is running, media is added to that post instead.
func upload(b *gotgbot.Bot, ctx *ext.Context) error {
	m := ctx.EffectiveMessage
	if m == nil || m.From == nil {
		return nil
	}
	fileID, kind, size, ok := mediaFromMessage(m)
	if !ok {
		return nil // Not an image/video, ignore silently
	}
	if npActive(m.From.Id) {
		return npHandleMedia(b, ctx, fileID, kind, size)
	}
	b.SendChatAction(m.Chat.Id, "typing")
	status, err := m.Reply(b, "⏳ Processing your media...", &gotgbot.SendMessageOpts{})
	if err != nil {
		return fmt.Errorf("failed to send upload status message: %w", err)
	}
	url, kind, err := processMedia(b, fileID, kind, size)
	text := ""
	if err != nil {
		text = "❌ <b>Could not create a link</b>\n\n" + esc(err.Error())
	} else if kind == "video" {
		text = fmt.Sprintf("🎬 <b>Video URL</b> (.mp4)\n\n%v\n\n<b>Tap to copy:</b>\n<code>%v</code>\n\n<b>HTML tag:</b>\n<code>%v</code>", url, url, esc(fmt.Sprintf(`<video src="%v"></video>`, url)))
	} else {
		text = fmt.Sprintf("🖼 <b>Image URL</b>\n\n%v\n\n<b>Tap to copy:</b>\n<code>%v</code>\n\n<b>HTML tag:</b>\n<code>%v</code>", url, url, esc(fmt.Sprintf(`<img src="%v">`, url)))
	}
	_, _, err = status.EditText(b, text, &gotgbot.EditMessageTextOpts{ChatId: status.Chat.Id, MessageId: status.MessageId, ParseMode: "html", DisableWebPagePreview: err != nil})
	if err != nil {
		return fmt.Errorf("failed to send upload result message: %w", err)
	}
	return nil
}

// mediaFromMessage tells if the message is an image or a video we can make a link for.
// kind is "image" or "video". size is the file size in bytes (0 if unknown).
func mediaFromMessage(m *gotgbot.Message) (string, string, int64, bool) {
	limit := maxUploadBytes()
	if len(m.Photo) > 0 {
		// Sizes are in ascending order. Pick the biggest one that fits the limit.
		for i := len(m.Photo) - 1; i >= 0; i-- {
			sz := int64(m.Photo[i].FileSize)
			if sz == 0 || sz <= limit || i == 0 {
				return m.Photo[i].FileId, "image", sz, true
			}
		}
	}
	if m.Video != nil {
		mime := strings.ToLower(m.Video.MimeType)
		if mime != "" && mime != "video/mp4" {
			return "", "", 0, false // only mp4 videos work inside Telegraph articles
		}
		return m.Video.FileId, "video", int64(m.Video.FileSize), true
	}
	if m.Animation != nil {
		mime := strings.ToLower(m.Animation.MimeType)
		if mime != "" && mime != "video/mp4" && mime != "image/gif" {
			return "", "", 0, false
		}
		return m.Animation.FileId, "video", int64(m.Animation.FileSize), true
	}
	if m.Document != nil {
		// Images/videos sent "as file". Any other file (pdf, py, html, zip...) is ignored.
		mime := strings.ToLower(m.Document.MimeType)
		if strings.HasPrefix(mime, "image/") {
			return m.Document.FileId, "image", int64(m.Document.FileSize), true
		}
		if mime == "video/mp4" {
			return m.Document.FileId, "video", int64(m.Document.FileSize), true
		}
	}
	return "", "", 0, false
}

// processMedia downloads a Telegram file and uploads it to a file host (see uploadHosts).
// Returns the final link and the real kind of media ("image" or "video").
// The error text is meant to be shown to the user.
func processMedia(b *gotgbot.Bot, fileID, kind string, size int64) (string, string, error) {
	limit := maxUploadBytes()
	if size > limit {
		return "", kind, fmt.Errorf("This file is %v. The maximum supported size is %v (Telegram bots can't download bigger files). Please send a smaller file.", humanSize(size), humanSize(limit))
	}
	bs, err := downloadFile(fileID, b)
	if err != nil {
		if strings.Contains(err.Error(), "file is too big") {
			return "", kind, fmt.Errorf("This file is too big for bots to download (max %v MB). Please send a smaller file.", botAPIDownloadLimitMB)
		}
		return "", kind, fmt.Errorf("download failed: %v", err)
	}
	if int64(len(bs)) > limit {
		return "", kind, fmt.Errorf("This file is %v. The maximum supported size is %v. Please send a smaller file.", humanSize(int64(len(bs))), humanSize(limit))
	}
	contentType, extn, realKind := detectMedia(bs)
	if contentType == "" {
		return "", kind, fmt.Errorf("unsupported format. Only jpg, png, gif, webp images and mp4 videos can be uploaded.")
	}
	link, err := uploadMedia(bs, contentType, extn)
	if err != nil {
		return "", realKind, err
	}
	return link, realKind, nil
}

// Looks at the real bytes of the file (more reliable than what Telegram says).
func detectMedia(bs []byte) (string, string, string) {
	ct := http.DetectContentType(bs)
	switch ct {
	case "image/jpeg":
		return ct, "jpg", "image"
	case "image/png":
		return ct, "png", "image"
	case "image/gif":
		return ct, "gif", "image"
	case "image/webp":
		return ct, "webp", "image"
	case "video/mp4":
		return ct, "mp4", "video"
	}
	return "", "", ""
}

const browserUA = "Mozilla/5.0 (Linux; Android 13) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Mobile Safari/537.36"

// postFile sends one file as multipart/form-data and returns the response body and HTTP status.
func postFile(endpoint string, fields map[string]string, fileField, fileName, contentType string, bs []byte) (string, int, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			return "", 0, err
		}
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%v"; filename="%v"`, fileField, fileName))
	h.Set("Content-Type", contentType)
	part, err := w.CreatePart(h)
	if err != nil {
		return "", 0, err
	}
	if _, err = part.Write(bs); err != nil {
		return "", 0, err
	}
	if err = w.Close(); err != nil {
		return "", 0, err
	}
	req, err := http.NewRequest("POST", endpoint, &buf)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Accept", "*/*")
	resp, err := uploadClient.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("network error: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", resp.StatusCode, err
	}
	return strings.TrimSpace(string(body)), resp.StatusCode, nil
}

// For hosts that answer with the plain link as text.
func plainLink(body string, status int, err error) (string, error) {
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(strings.SplitN(body, "\n", 2)[0])
	if status == http.StatusOK && strings.HasPrefix(line, "http") {
		return line, nil
	}
	return "", fmt.Errorf("HTTP %v: %v", status, truncate(body, 100))
}

// catbox.moe : permanent, direct links like https://files.catbox.moe/abc123.jpg
func uploadCatbox(bs []byte, contentType, extn string) (string, error) {
	body, status, err := postFile("https://catbox.moe/user/api.php", map[string]string{"reqtype": "fileupload"}, "fileToUpload", "file."+extn, contentType, bs)
	return plainLink(body, status, err)
}

// litterbox (by catbox) : same API, but files are deleted after 72 hours
func uploadLitterbox(bs []byte, contentType, extn string) (string, error) {
	body, status, err := postFile("https://litterbox.catbox.moe/resources/internals/api.php", map[string]string{"reqtype": "fileupload", "time": "72h"}, "fileToUpload", "file."+extn, contentType, bs)
	return plainLink(body, status, err)
}

// 0x0.st : direct links like https://0x0.st/AbCd.jpg
func upload0x0(bs []byte, contentType, extn string) (string, error) {
	body, status, err := postFile("https://0x0.st", map[string]string{}, "file", "file."+extn, contentType, bs)
	return plainLink(body, status, err)
}

// uguu.se : direct links, files are deleted after a few hours
func uploadUguu(bs []byte, contentType, extn string) (string, error) {
	body, status, err := postFile("https://uguu.se/upload", map[string]string{}, "files[]", "file."+extn, contentType, bs)
	if err != nil {
		return "", err
	}
	var r struct {
		Files []struct {
			URL string `json:"url"`
		} `json:"files"`
	}
	if json.Unmarshal([]byte(body), &r) == nil && len(r.Files) > 0 && strings.HasPrefix(r.Files[0].URL, "http") {
		return r.Files[0].URL, nil
	}
	return "", fmt.Errorf("HTTP %v: %v", status, truncate(body, 100))
}

type uploadHost struct {
	name   string
	upload func(bs []byte, contentType, extn string) (string, error)
}

// Tried in this order. The first one that works gives the link.
// Telegraph / graph.org are NOT used for media links anymore (their upload is disabled).
var uploadHosts = []uploadHost{
	{"catbox.moe", uploadCatbox},
	{"0x0.st", upload0x0},
	{"litterbox", uploadLitterbox},
	{"uguu.se", uploadUguu},
}

func shortErr(err error) string {
	return truncate(strings.ReplaceAll(err.Error(), "\n", " "), 140)
}

// Uploads a file and returns its direct public link.
func uploadMedia(bs []byte, contentType, extn string) (string, error) {
	errs := []string{}
	for _, h := range uploadHosts {
		link, err := h.upload(bs, contentType, extn)
		if err == nil {
			return link, nil
		}
		errs = append(errs, "• "+h.name+": "+shortErr(err))
	}
	return "", fmt.Errorf("all upload services failed:\n%v", strings.Join(errs, "\n"))
}

func downloadFile(fileId string, b *gotgbot.Bot) ([]byte, error) {
	bs := make([]byte, 0)
	file, err := b.GetFile(fileId)
	if err != nil {
		return bs, fmt.Errorf("failed to getFile using FileID: %w", err)
	}
	r, err := downloadClient.Get("https://api.telegram.org/file/bot" + b.Token + "/" + file.FilePath)
	if err != nil {
		return bs, fmt.Errorf("failed to get file from servers: %w", err)
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return bs, fmt.Errorf("telegram file server returned status %v", r.StatusCode)
	}
	bs, err = io.ReadAll(r.Body)
	if err != nil {
		return bs, fmt.Errorf("failed to read response while getting file bytes: %w", err)
	}
	return bs, nil
}
