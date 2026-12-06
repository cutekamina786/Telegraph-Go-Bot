package main

import (
	"fmt"
	"strings"
	"sync"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
)

// UserID : Title
// Guarded by titleMu because updates are handled in parallel.
var titles = map[int64]string{}
var titleMu sync.Mutex

func getUserTitle(id int64) string {
	titleMu.Lock()
	defer titleMu.Unlock()
	return titles[id]
}

func setUserTitle(id int64, t string) {
	titleMu.Lock()
	defer titleMu.Unlock()
	titles[id] = t
}

func clearUserTitle(id int64) {
	titleMu.Lock()
	defer titleMu.Unlock()
	delete(titles, id)
}

func setTitle(b *gotgbot.Bot, ctx *ext.Context) error {
	id := ctx.EffectiveMessage.From.Id
	args := getArgs(ctx)
	var m string
	if len(args) == 0 {
		m = getUserTitle(id)
		if m == "" {
			m = "No Title is currently set. Set one using <code>/title your_title_here</code>."
		} else {
			m = fmt.Sprintf("Your Current Title : <code>%v</code>", esc(m))
		}
	} else {
		// Telegraph titles can be 256 characters at most
		setUserTitle(id, truncate(strings.Join(args, " "), 256))
		m = "Title set successfully."
	}
	_, err := ctx.EffectiveMessage.Reply(b, m, &gotgbot.SendMessageOpts{ParseMode: "html"})
	if err != nil {
		return fmt.Errorf("failed to send setTitle message: %w", err)
	}
	return nil
}
