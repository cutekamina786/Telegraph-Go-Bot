package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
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
// real maximum. MAX_UPLOAD_MB can lower it (default and cap: 20). ImgBB itself accepts 32 MB.
const botAPIDownloadLimitMB = 20

func maxUploadBytes() int64 {
	mb := int64(botAPIDownloadLimitMB)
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

// Instant media -> link. Every image or video sent or forwarded to the bot gets its direct
// link immediately, without asking anything. The reply is ONLY the link (no extra text, and the
// caption of the message is ignored). Everything else (pdf, py, html, ...) is ignored.
// While a /Npost session is running, the media is added to that post instead.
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
	link, _, err := processMedia(b, fileID, kind, size)
	text := link
	failed := false
	if err != nil {
		failed = true
		text = "❌ Could not create a link\n\n" + err.Error()
	}
	// Plain text (no parse mode): only the link, shown with Telegram's link preview
	_, err = m.Reply(b, text, &gotgbot.SendMessageOpts{DisableWebPagePreview: failed})
	if err != nil {
		return fmt.Errorf("failed to send upload result message: %w", err)
	}
	return nil
}

// mediaFromMessage tells if the message is an image or a video we can make a link for.
// Returns file id, kind ("image" or "video"), size in bytes (0 if unknown) and ok.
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
		if mime != "" && mime != "video/mp4" {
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

// processMedia downloads a Telegram image/video and uploads it.
// Returns the direct link and the real kind ("image" or "video"). The error text is for the user.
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
		return "", kind, fmt.Errorf("unsupported format. Only jpg, png, gif, webp, bmp images and mp4 videos are supported.")
	}
	link, err := uploadMedia(bs, contentType, extn, realKind)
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
	case "image/bmp":
		return ct, "bmp", "image"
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

// ImgBB API key. Get a free one from https://api.imgbb.com
func imgbbKey() string {
	for _, name := range []string{"IMGBB_API_KEY", "IMGBB_KEY"} {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			return v
		}
	}
	return ""
}

// Uploads to ImgBB (https://api.imgbb.com) and returns the direct link,
// e.g. https://i.ibb.co/abc123/file.jpg
// Optional env IMGBB_EXPIRATION = seconds after which the file is deleted (60 - 15552000).
// Default: never deleted.
func uploadImgBB(bs []byte, contentType, extn string) (string, error) {
	key := imgbbKey()
	if key == "" {
		return "", fmt.Errorf("IMGBB_API_KEY is not set. Get a free API key from https://api.imgbb.com and add it as an environment variable.")
	}
	fields := map[string]string{}
	if v := os.Getenv("IMGBB_EXPIRATION"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 60 && n <= 15552000 {
			fields["expiration"] = strconv.Itoa(n)
		}
	}
	endpoint := "https://api.imgbb.com/1/upload?key=" + url.QueryEscape(key)
	body, status, err := postFile(endpoint, fields, "image", "file."+extn, contentType, bs)
	if err != nil {
		// never show the API key to users
		return "", fmt.Errorf("ImgBB upload failed: %v", truncate(strings.ReplaceAll(err.Error(), key, "***"), 160))
	}
	var r struct {
		Data struct {
			URL string `json:"url"`
		} `json:"data"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	// An error answer can have another shape, so a decoding error is not fatal here
	_ = json.Unmarshal([]byte(body), &r)
	if status == http.StatusOK && strings.HasPrefix(r.Data.URL, "http") {
		return r.Data.URL, nil
	}
	if r.Error.Message != "" {
		return "", fmt.Errorf("ImgBB said: %v (HTTP %v)", r.Error.Message, status)
	}
	return "", fmt.Errorf("ImgBB upload failed (HTTP %v): %v", status, truncate(strings.ReplaceAll(body, key, "***"), 120))
}

// catbox.moe : free hosting with direct links (https://files.catbox.moe/abc123.mp4).
// Only used as a fallback for videos, in case ImgBB doesn't accept them.
func uploadCatbox(bs []byte, contentType, extn string) (string, error) {
	body, status, err := postFile("https://catbox.moe/user/api.php", map[string]string{"reqtype": "fileupload"}, "fileToUpload", "file."+extn, contentType, bs)
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(strings.SplitN(body, "\n", 2)[0])
	if status == http.StatusOK && strings.HasPrefix(line, "http") {
		return line, nil
	}
	return "", fmt.Errorf("HTTP %v: %v", status, truncate(body, 100))
}

func shortErr(err error) string {
	return truncate(strings.ReplaceAll(err.Error(), "\n", " "), 140)
}

// Images: ImgBB only.
// Videos: ImgBB first, and catbox.moe if ImgBB refuses the video.
func uploadMedia(bs []byte, contentType, extn, kind string) (string, error) {
	link, err := uploadImgBB(bs, contentType, extn)
	if err == nil {
		return link, nil
	}
	if kind != "video" {
		return "", err
	}
	link2, err2 := uploadCatbox(bs, contentType, extn)
	if err2 == nil {
		return link2, nil
	}
	return "", fmt.Errorf("video upload failed.\n• ImgBB: %v\n• catbox.moe: %v", shortErr(err), shortErr(err2))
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
