package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/StarkBotsIndustries/telegraph/v2"
)

// Downloads can be slow on free hosts, but must never hang forever.
var downloadClient = &http.Client{Timeout: 2 * time.Minute}

func upload(b *gotgbot.Bot, ctx *ext.Context) error {
	str, s := uploadToTelegraph(b, ctx.EffectiveMessage)
	if str == "" {
		return nil
	}
	b.SendChatAction(ctx.EffectiveMessage.From.Id, "typing")
	if s {
		_, err := ctx.EffectiveMessage.Reply(b, str, &gotgbot.SendMessageOpts{ParseMode: "html"})
		if err != nil {
			return fmt.Errorf("failed to send upload str message: %w", err)
		}
		return nil
	}
	userID := ctx.EffectiveMessage.From.Id
	total := addState(userID, Img{Link: str, Caption: ctx.EffectiveMessage.Caption})
	_, err := ctx.EffectiveMessage.Reply(
		b,
		fmt.Sprintf("File is ready to Upload. Where do you want me to upload? \n\nIf you don't understand this, just tap on the first option. \n\nTotal Files : %v", total),
		&gotgbot.SendMessageOpts{
			ReplyMarkup: gotgbot.InlineKeyboardMarkup{
				InlineKeyboard: uploadButtons,
			},
		},
	)
	if err != nil {
		return fmt.Errorf("failed to send upload str message: %w", err)
	}
	return nil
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

// Returns link to telegraph uploaded media or error as string.
// String because, users should know the error. Weird logic anyway
func uploadToTelegraph(b *gotgbot.Bot, m *gotgbot.Message) (string, bool) {
	var f string
	mt := "photo"
	if m.Animation != nil {
		f = m.Animation.FileId
		mt = "video"
	} else if m.Audio != nil {
		return "", false
	} else if m.Document != nil {
		if isHTMLFile(m.Document.FileName) {
			return "", false
		}
		mime := strings.ToLower(m.Document.MimeType)
		if strings.HasPrefix(mime, "video/") {
			mt = "video"
		} else if mime != "" && !strings.HasPrefix(mime, "image/") {
			return "Unsupported file type. Telegraph only accepts images (jpg, png, gif) and mp4 videos up to 5 MB.", true
		}
		f = m.Document.FileId
	} else if m.Video != nil {
		f = m.Video.FileId
		mt = "video"
	} else if m.Sticker != nil {
		return "", false
	} else if m.Voice != nil {
		return "", false
	} else if m.Photo != nil {
		// Usually 3 file ids are provided. (Maybe always)
		// Quality increases in ascending order.
		// Last one is usually the best one. (Maybe always)
		f = m.Photo[len(m.Photo)-1].FileId
	} else if m.Text != "" {
		return "", false
	} else if m.PinnedMessage != nil {
		return "", false
	} else {
		return "Please send a valid media", true
	}
	bs, err := downloadFile(f, b)
	if err != nil {
		return "An error occurred while downloading. \n\n" + esc(err.Error()), true
	}
	res, err := telegraph.Upload(bytes.NewReader(bs), mt)
	if err != nil {
		return "An error occurred while uploading. \n\n" + esc(err.Error()), true
	}
	if strings.HasPrefix(res, "http") {
		return fixURL(res), false
	}
	return "https://graph.org/" + strings.TrimLeft(res, "/"), false
}
