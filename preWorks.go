package main

import (
	"fmt"
	"os"
	"strconv"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/StarkBotsIndustries/telegraph/v2"
)

// Change This As Per Convenience
func preWorks(b *gotgbot.Bot, ctx *ext.Context) error {
	if ctx.EffectiveMessage == nil || ctx.EffectiveMessage.From == nil {
		return nil
	}
	id := ctx.EffectiveMessage.From.Id
	if err := AddUser(id); err != nil {
		fmt.Printf("Failed to add user %v to database: %v\n", id, err)
	}
	if (os.Getenv("MUST_JOIN")) == "" {
		return nil
	}
	c, err := strconv.ParseInt(os.Getenv("MUST_JOIN"), 10, 64)
	if err != nil {
		fmt.Printf(parseIntFail, "MUST_JOIN")
		return nil
	}
	cm, err := b.GetChatMember(c, id)
	if err != nil {
		fmt.Println("Failed to check MUST_JOIN membership. Please check if MUST_JOIN is a valid Chat ID and the bot is an admin there.")
		return nil
	}
	status := cm.GetStatus()
	if status == "left" || status == "kicked" {
		text := "You must join the required chat to use this bot."
		ch, err := b.GetChat(c)
		if err == nil {
			link := ch.InviteLink
			if link == "" && ch.Username != "" {
				link = "https://t.me/" + ch.Username
			}
			if link != "" {
				text = fmt.Sprintf(`You must join <a href="%v">%v</a> to use this bot.`, link, esc(ch.Title))
			} else {
				text = fmt.Sprintf(`You must join %v to use this bot.`, esc(ch.Title))
			}
		}
		_, err = ctx.EffectiveMessage.Reply(
			b,
			text,
			&gotgbot.SendMessageOpts{
				ParseMode:             "html",
				DisableWebPagePreview: true,
			},
		)
		if err != nil {
			fmt.Println("Failed to send must join message")
		}
		return ext.EndGroups
	}
	return nil
}

func checkForDefaultAccount(b *gotgbot.Bot, ctx *ext.Context) error {
	if ctx.EffectiveMessage == nil || ctx.EffectiveMessage.From == nil {
		return nil
	}
	user := ctx.EffectiveMessage.From
	uDB, err := getUserChecked(user.Id)
	if err != nil {
		// Database problem. Do NOT create a new account now, it would overwrite the real default one.
		fmt.Printf("Error: '%v', while checking default account\n", err)
		return nil
	}
	if uDB.Account != "" {
		return nil
	}
	// The user's own name is NOT used as author anymore (it showed up as "by <name>" on every page).
	// Author is empty unless AUTHOR_NAME / AUTHOR_URL are set.
	shortName := user.FirstName
	authorURL := os.Getenv("AUTHOR_URL")
	authorName := os.Getenv("AUTHOR_NAME")
	if user.Username != "" {
		shortName = user.Username
	}
	// Telegraph limits : short name 1-32, author name 0-128 characters
	acc, err := telegraph.CreateAccount(telegraph.CreateAccountOpts{ShortName: truncate(shortName, 32), AuthorURL: authorURL, AuthorName: truncate(authorName, 128)})
	if err != nil {
		fmt.Printf("Error: '%v', while creating default account\n", err)
		_, _ = ctx.EffectiveMessage.Reply(b, "I couldn't create your default Telegraph account right now. Please try again in a moment.", &gotgbot.SendMessageOpts{})
		return nil
	}
	if err = SetDefaultAccount(user.Id, acc.AccessToken); err != nil {
		return nil
	}
	_, err = ctx.EffectiveMessage.Reply(b, defaultAccountMessage, &gotgbot.SendMessageOpts{ParseMode: "html"})
	if err != nil {
		return fmt.Errorf("failed to send defaultAccount Message: %w", err)
	}
	return nil
}

// Important for new users
var defaultAccountMessage = `
You seem to be a brand new user. I've created a new account for you which is now the default one. You can see it's info in /accounts message. 

Whenever, the bot asks you for an account number to act on, use 0 to specify the default account. The number is same as seen in <code>/accounts</code> message.

But of course, you can create more accounts using the /create command. To use the newly created account while doing things, pass it's number as seen in <code>/accounts</code> message. 

So want to create a page? Use <code>/page 0 page_title &lt;in reply to html message&gt;</code>
`
