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
// Note: Telegraph itself only accepts files up to 5 MB, bigger files go to the catbox.moe fallback.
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
			return "", "", 0, false // Telegraph only supports mp4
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

// processMedia downloads a Telegram file and uploads it to Telegraph.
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

// Short timeouts for the Telegraph hosts: if one is blocked/dead we move on quickly.
var tgClient = &http.Client{Timeout: 25 * time.Second}
var checkClient = &http.Client{Timeout: 8 * time.Second}

// Final public link of an uploaded file, e.g. https://graph.org/file/abc123.jpg
// MEDIA_BASE_URL (e.g. https://te.legra.ph) forces a domain. Otherwise graph.org is used,
// and if graph.org can't serve the file, te.legra.ph is used.
func mediaURL(src string) string {
	if strings.HasPrefix(src, "http") {
		return fixURL(src)
	}
	path := strings.TrimLeft(src, "/")
	if base := strings.TrimRight(os.Getenv("MEDIA_BASE_URL"), "/"); base != "" {
		return base + "/" + path
	}
	bases := []string{"https://graph.org", "https://te.legra.ph"}
	for _, base := range bases {
		if mediaReachable(base + "/" + path) {
			return base + "/" + path
		}
	}
	return bases[0] + "/" + path
}

func mediaReachable(u string) bool {
	req, err := http.NewRequest("HEAD", u, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", browserUA)
	resp, err := checkClient.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 400
}

var uploadEndpoints = []string{"https://telegra.ph/upload", "https://graph.org/upload", "https://te.legra.ph/upload"}

type uploadVariant struct {
	field     string // name of the multipart form field
	userAgent string
	referer   string
	plainName bool // send filename without extension, like some python clients do
	noType    bool // no Content-Type header on the file part (this is what python "requests" does)
}

// The first variant is exactly what the reference python bot (requests.post(..., files={'files': ...})) sends.
var uploadVariants = []uploadVariant{
	{field: "files", userAgent: "python-requests/2.25.1", noType: true},
	{field: "file", userAgent: browserUA, referer: "https://telegra.ph/"},
	{field: "files", userAgent: browserUA, referer: "https://telegra.ph/"},
	{field: "file", userAgent: "python-requests/2.25.1", plainName: true},
}

func shortErr(err error) string {
	return truncate(strings.ReplaceAll(err.Error(), "\n", " "), 140)
}

// Uploads a file and returns its public link.
// 1) Telegraph (telegra.ph, graph.org, te.legra.ph) - gives .../file/xxxx.jpg links.
// 2) If Telegraph refuses the upload (it often returns 400 "Unknown error" now), catbox.moe is used.
func uploadMedia(bs []byte, contentType, extn string) (string, error) {
	errs := []string{}
	for _, endpoint := range uploadEndpoints {
		host := strings.TrimSuffix(strings.TrimPrefix(endpoint, "https://"), "/upload")
		var hostErr error
		for _, v := range uploadVariants {
			src, err := uploadTo(endpoint, bs, contentType, extn, v)
			if err == nil {
				return mediaURL(src), nil
			}
			hostErr = err
			if strings.HasPrefix(err.Error(), "network error") {
				break // host unreachable, the other variant won't help
			}
		}
		errs = append(errs, "• "+host+": "+shortErr(hostErr))
	}
	link, err := uploadCatbox(bs, contentType, extn)
	if err == nil {
		return link, nil
	}
	errs = append(errs, "• catbox.moe: "+shortErr(err))
	return "", fmt.Errorf("all upload services failed:\n%v", strings.Join(errs, "\n"))
}

func uploadTo(endpoint string, bs []byte, contentType, extn string, v uploadVariant) (string, error) {
	name := "file." + extn
	if v.plainName {
		name = "file"
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	// The file part needs a real Content-Type, otherwise Telegraph rejects the file.
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%v"; filename="%v"`, v.field, name))
	if !v.noType {
		h.Set("Content-Type", contentType)
	}
	part, err := w.CreatePart(h)
	if err != nil {
		return "", err
	}
	if _, err = part.Write(bs); err != nil {
		return "", err
	}
	if err = w.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequest("POST", endpoint, &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("User-Agent", v.userAgent)
	req.Header.Set("Accept", "*/*")
	if v.referer != "" {
		req.Header.Set("Referer", v.referer)
		req.Header.Set("Origin", strings.TrimRight(v.referer, "/"))
	}
	resp, err := tgClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("network error: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("network error: %v", err)
	}
	var arr []struct {
		Src   string `json:"src"`
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &arr) == nil && len(arr) > 0 {
		if arr[0].Src != "" {
			return arr[0].Src, nil
		}
		if arr[0].Error != "" {
			return "", fmt.Errorf("HTTP %v: %v", resp.StatusCode, arr[0].Error)
		}
	}
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error != "" {
		return "", fmt.Errorf("HTTP %v: %v", resp.StatusCode, e.Error)
	}
	return "", fmt.Errorf("HTTP %v: %v", resp.StatusCode, truncate(strings.TrimSpace(string(body)), 100))
}

// catbox.moe: free anonymous hosting with direct links (https://files.catbox.moe/xxxxxx.jpg)
func uploadCatbox(bs []byte, contentType, extn string) (string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.WriteField("reqtype", "fileupload"); err != nil {
		return "", err
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="fileToUpload"; filename="file.%v"`, extn))
	h.Set("Content-Type", contentType)
	part, err := w.CreatePart(h)
	if err != nil {
		return "", err
	}
	if _, err = part.Write(bs); err != nil {
		return "", err
	}
	if err = w.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequest("POST", "https://catbox.moe/user/api.php", &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("User-Agent", browserUA)
	resp, err := uploadClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("network error: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(string(body))
	if resp.StatusCode == http.StatusOK && strings.HasPrefix(text, "https://") {
		return text, nil
	}
	return "", fmt.Errorf("HTTP %v: %v", resp.StatusCode, truncate(text, 100))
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
