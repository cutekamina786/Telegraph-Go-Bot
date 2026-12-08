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

// Telegraph's upload endpoint accepts files up to 5 MB only (jpg, png, gif, webp, mp4).
// A normal Telegram bot can also download files up to 20 MB only (Bot API limit).
// So the real maximum is 20 MB. MAX_UPLOAD_MB can change the default of 5 (capped at 20).
const botAPIDownloadLimitMB = 20

func maxUploadBytes() int64 {
	mb := int64(5)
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
	_, _, err = status.EditText(b, text, &gotgbot.EditMessageTextOpts{ChatId: status.Chat.Id, MessageId: status.MessageId, ParseMode: "html"})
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
		return "", kind, fmt.Errorf("This file is %v. Telegraph accepts only up to %v per file (and bots can download max %v MB), so a link can't be created for it. Please send a smaller file.", humanSize(size), humanSize(limit), botAPIDownloadLimitMB)
	}
	bs, err := downloadFile(fileID, b)
	if err != nil {
		if strings.Contains(err.Error(), "file is too big") {
			return "", kind, fmt.Errorf("This file is too big for bots to download (max %v MB). Telegraph accepts only up to %v anyway. Please send a smaller file.", botAPIDownloadLimitMB, humanSize(limit))
		}
		return "", kind, fmt.Errorf("download failed: %v", err)
	}
	if int64(len(bs)) > limit {
		return "", kind, fmt.Errorf("This file is %v. Telegraph accepts only up to %v per file. Please send a smaller file.", humanSize(int64(len(bs))), humanSize(limit))
	}
	contentType, extn, realKind := detectMedia(bs)
	if contentType == "" {
		return "", kind, fmt.Errorf("unsupported format. Only jpg, png, gif, webp images and mp4 videos can be uploaded.")
	}
	src, err := telegraphUpload(bs, contentType, extn)
	if err != nil {
		return "", realKind, fmt.Errorf("upload failed: %v", err)
	}
	return mediaURL(src), realKind, nil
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

// Final public link. Always on graph.org, e.g. https://graph.org/file/abc123.jpg
func mediaURL(src string) string {
	if strings.HasPrefix(src, "http") {
		return fixURL(src)
	}
	return "https://graph.org/" + strings.TrimLeft(src, "/")
}

var uploadEndpoints = []string{"https://telegra.ph/upload", "https://graph.org/upload"}

// Uploads to Telegraph. Tries both domains and retries once because the endpoint is flaky.
func telegraphUpload(bs []byte, contentType, extn string) (string, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		for _, endpoint := range uploadEndpoints {
			src, err := uploadTo(endpoint, bs, contentType, extn)
			if err == nil {
				return src, nil
			}
			lastErr = err
		}
		time.Sleep(time.Second)
	}
	return "", lastErr
}

func uploadTo(endpoint string, bs []byte, contentType, extn string) (string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	// The file part needs a real Content-Type, otherwise Telegraph rejects the file.
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="file.%v"`, extn))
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
	req, err := http.NewRequest("POST", endpoint, &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("User-Agent", "Mozilla/5.0 (Linux; Android 13) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Mobile Safari/537.36")
	resp, err := uploadClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	var arr []struct {
		Src string `json:"src"`
	}
	if json.Unmarshal(body, &arr) == nil && len(arr) > 0 && arr[0].Src != "" {
		return arr[0].Src, nil
	}
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error != "" {
		return "", fmt.Errorf("Telegraph said: %v", e.Error)
	}
	snippet := strings.TrimSpace(string(body))
	if len(snippet) > 150 {
		snippet = snippet[:150]
	}
	return "", fmt.Errorf("unexpected response from %v (HTTP %v): %v", endpoint, resp.StatusCode, snippet)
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
