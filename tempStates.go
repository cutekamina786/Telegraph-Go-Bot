package main

import (
	"fmt"
	"sync"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/StarkBotsIndustries/telegraph/v2"
)

type Img struct {
	Link    string
	Caption string
}

// UserID : Array of Links
// Updates are handled in parallel, so every access must go through stateMu.
var states = map[int64][]Img{}
var stateMu sync.Mutex

func addState(id int64, img Img) int {
	stateMu.Lock()
	defer stateMu.Unlock()
	states[id] = append(states[id], img)
	return len(states[id])
}

// takeStates returns the stored media of a user and clears it.
func takeStates(id int64) []Img {
	stateMu.Lock()
	defer stateMu.Unlock()
	imgs := states[id]
	delete(states, id)
	return imgs
}

// restoreStates puts media back (used when creating the page failed).
func restoreStates(id int64, imgs []Img) {
	stateMu.Lock()
	defer stateMu.Unlock()
	states[id] = append(imgs, states[id]...)
}

var uploadButtons = [][]gotgbot.InlineKeyboardButton{
	{{Text: "Upload as Separate Image Files", CallbackData: "direct"}},
	{{Text: "Upload as a Page", CallbackData: "page"}},
}

// Sends links in as few messages as possible (Telegram's limit is 4096 characters)
func sendLinks(b *gotgbot.Bot, chatId int64, links []string) error {
	msg := ""
	for _, l := range links {
		if msg != "" && len(msg)+len(l)+2 > 4000 {
			if _, err := b.SendMessage(chatId, msg, nil); err != nil {
				return err
			}
			msg = ""
		}
		if msg != "" {
			msg += "\n\n"
		}
		msg += l
	}
	if msg != "" {
		_, err := b.SendMessage(chatId, msg, nil)
		return err
	}
	return nil
}

func directUploadCB(b *gotgbot.Bot, ctx *ext.Context) error {
	cb := ctx.Update.CallbackQuery
	cb.Answer(b, &gotgbot.AnswerCallbackQueryOpts{})
	imgs := takeStates(cb.From.Id)
	if len(imgs) == 0 {
		_, _, err := cb.Message.EditText(b, "You currently have no media in state. Please send again.", nil)
		if err != nil && !isNotModified(err) {
			return fmt.Errorf("failed to edit 'no media in state' directUploadCB: %w", err)
		}
		return nil
	}
	links := []string{}
	for _, img := range imgs {
		links = append(links, img.Link)
	}
	err := sendLinks(b, cb.From.Id, links)
	if err != nil {
		restoreStates(cb.From.Id, imgs)
		return fmt.Errorf("failed to send link in directUploadCB: %w", err)
	}
	return nil
}

func pageUploadCB(b *gotgbot.Bot, ctx *ext.Context) error {
	cb := ctx.Update.CallbackQuery
	cb.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: "Creating page..."})
	imgs := takeStates(cb.From.Id)
	if len(imgs) == 0 {
		_, _, err := cb.Message.EditText(b, "You currently have no media in state. Please send again.", nil)
		if err != nil && !isNotModified(err) {
			return fmt.Errorf("failed to edit 'no media in state' pageUploadCB: %w", err)
		}
		return nil
	}
	token := GetUser(cb.From.Id).Account
	authorName, authorURL := getAuthor(token)
	t := getUserTitle(cb.From.Id)
	if t == "" {
		t = "Photos By " + cb.From.FirstName
	}
	page, err := telegraph.CreatePage(telegraph.CreatePageOpts{
		AccessToken: token,
		Title:       truncate(t, 256),
		AuthorName:  authorName,
		AuthorURL:   authorURL,
		HTMLContent: toImgTag(imgs),
	})
	if err != nil {
		restoreStates(cb.From.Id, imgs)
		_, _, err = cb.Message.EditText(b, "An Error Occurred: "+err.Error(), nil)
		if err != nil && !isNotModified(err) {
			return fmt.Errorf("failed to send pageUploadCB: %w", err)
		}
		return nil
	}
	clearUserTitle(cb.From.Id)
	_, err = b.SendMessage(cb.Message.Chat.Id, fixURL(page.URL), &gotgbot.SendMessageOpts{ReplyToMessageId: 0})
	if err != nil {
		return fmt.Errorf("failed to send pageUploadCB: %w", err)
	}
	return nil
}
