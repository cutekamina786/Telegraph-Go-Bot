package main

import (
	"fmt"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/StarkBotsIndustries/telegraph/v2"
)

func editPage(b *gotgbot.Bot, ctx *ext.Context) error {
	args := getArgs(ctx)
	if len(args) < 3 {
		_, err := ctx.EffectiveMessage.Reply(b, "Wrong format. You need to pass account number, page path and page title to edit a page. \n\nUse <code>/editpage account_number page_path page_title &lt;in reply to html message&gt;</code> instead.", &gotgbot.SendMessageOpts{ParseMode: "html"})
		if err != nil {
			return fmt.Errorf("failed to send editPage message : %w", err)
		}
		return nil
	}
	content, err := extractHTMLFromReply(b, ctx)
	if err != nil {
		return err
	}
	if content == "" {
		return nil
	}
	accountNumber := args[0]
	pagePath := cleanPath(args[1])
	pageTitle := truncate(strings.Join(args[2:], " "), 256)
	token, con, err := getToken(accountNumber, b, ctx)
	if err != nil {
		return fmt.Errorf("failed to get token in editPage func : %w", err)
	}
	if con {
		return nil
	}
	authorName, authorURL := getAuthor(token)
	pg, err := telegraph.EditPage(
		telegraph.EditPageOpts{
			Path:        pagePath,
			AccessToken: token,
			Title:       pageTitle,
			HTMLContent: content,
			AuthorName:  authorName,
			AuthorURL:   authorURL,
		})
	if err != nil {
		_, err := ctx.EffectiveMessage.Reply(b, "failed to edit Page: "+esc(err.Error()), &gotgbot.SendMessageOpts{ParseMode: "html"})
		if err != nil {
			return fmt.Errorf("failed to send editPage error message : %w", err)
		}
		return nil
	}
	abouteditPage := fmt.Sprintf("<b>Edited Page</b> \n\n<b>URL</b> : %v \n\n<b>Path</b> : <code>%v</code> \n\n<b>Title</b> : %v", fixURL(pg.URL), pg.Path, esc(pg.Title))
	_, err = ctx.EffectiveMessage.Reply(b, abouteditPage, &gotgbot.SendMessageOpts{ParseMode: "html"})
	if err != nil {
		return fmt.Errorf("failed to send editPage message: %w", err)
	}
	return nil
}
