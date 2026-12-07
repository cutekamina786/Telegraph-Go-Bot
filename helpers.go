// Helpers Functions
// Upload and Download helpers are in 'upload.go'
package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/StarkBotsIndustries/telegraph/v2"
)

var parseIntFail = "Could not parse %v var. Please check if it's a valid Integer and a valid Chat ID \n"

var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// esc makes user provided text safe to put inside a Telegram HTML message.
// Without it, names/titles containing < or & made Telegram reject the whole message.
func esc(s string) string {
	return htmlEscaper.Replace(s)
}

// truncate cuts a string to n characters (not bytes).
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// fixURL swaps the old Telegraph hosts (telegra.ph, edit.telegra.ph) for the new graph.org domain.
var urlFixer = strings.NewReplacer(
	"https://edit.telegra.ph", "https://graph.org",
	"http://edit.telegra.ph", "https://graph.org",
	"https://telegra.ph", "https://graph.org",
	"http://telegra.ph", "https://graph.org",
)

func fixURL(s string) string {
	return urlFixer.Replace(s)
}

func isNotModified(err error) bool {
	return err != nil && strings.Contains(err.Error(), "message is not modified")
}

func isHTMLFile(name string) bool {
	n := strings.ToLower(name)
	return strings.HasSuffix(n, ".html") || strings.HasSuffix(n, ".htm")
}

// cleanPath accepts either a page path or a full telegra.ph link and returns the path.
func cleanPath(p string) string {
	p = strings.TrimSpace(p)
	for _, pre := range []string{"https://telegra.ph/", "http://telegra.ph/", "telegra.ph/", "https://graph.org/", "http://graph.org/", "graph.org/"} {
		if strings.HasPrefix(p, pre) {
			p = strings.TrimPrefix(p, pre)
			break
		}
	}
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	return strings.Trim(p, "/")
}

// Everything after the command (joined by single spaces). Empty if there are no arguments.
func getString(ctx *ext.Context) string {
	return strings.Join(getArgs(ctx), " ")
}

func getArgsCount(ctx *ext.Context) int {
	return len(getArgs(ctx))
}

func getArgs(ctx *ext.Context) []string {
	args := strings.Fields(ctx.EffectiveMessage.Text)
	if len(args) == 0 {
		return nil
	}
	return args[1:]
}

// Returns the access token for an account number (0 = default account).
// If something other than a number is passed, it is used as the access token itself.
// The bool is true if the caller should stop (an error message was already sent).
func getToken(accountNumber string, b *gotgbot.Bot, ctx *ext.Context) (string, bool, error) {
	if idx, err := strconv.Atoi(accountNumber); err == nil {
		tokens := GetAllAccounts(ctx.EffectiveMessage.From.Id)
		if idx < 0 || idx >= len(tokens) {
			_, err = ctx.EffectiveMessage.Reply(b, "You don't have that many accounts. Give a valid account number. See /accounts", &gotgbot.SendMessageOpts{ParseMode: "html"})
			return "", true, err
		}
		if tokens[idx] == "" {
			_, err = ctx.EffectiveMessage.Reply(b, "You don't have a default account yet. Send me any message and I'll create one, or use /create.", &gotgbot.SendMessageOpts{ParseMode: "html"})
			return "", true, err
		}
		return tokens[idx], false, nil
	}
	return accountNumber, false, nil
}

// Author name and url of an account. Empty strings if they could not be fetched.
// If AUTHOR_NAME (and optionally AUTHOR_URL) env vars are set, they are used for every page.
func getAuthor(token string) (string, string) {
	if n := os.Getenv("AUTHOR_NAME"); n != "" {
		return n, os.Getenv("AUTHOR_URL")
	}
	acc, err := telegraph.GetAccountInfo(
		telegraph.GetAccountInfoOpts{
			AccessToken: token,
			Fields:      []string{"author_name", "author_url"},
		},
	)
	if err != nil {
		return "", ""
	}
	return acc.AuthorName, acc.AuthorURL
}

// Edit Account using different values
func editAccount(change string, b *gotgbot.Bot, ctx *ext.Context) error {
	args := getArgs(ctx)
	if len(args) < 2 {
		_, err := ctx.EffectiveMessage.Reply(b, fmt.Sprintf("Wrong format. You need to pass account number and %v to edit an account.", change), &gotgbot.SendMessageOpts{ParseMode: "html"})
		if err != nil {
			return fmt.Errorf("failed to send editAccount %v message : %w", change, err)
		}
		return nil
	}
	token, con, err := getToken(args[0], b, ctx)
	if err != nil {
		return fmt.Errorf("failed to send editAccount %v tokens message : %w", change, err)
	}
	if con {
		return nil
	}
	value := strings.Join(args[1:], " ")
	status, err := ctx.EffectiveMessage.Reply(b, "Wait...", &gotgbot.SendMessageOpts{})
	if err != nil {
		return fmt.Errorf("failed to send editAccount message: %w", err)
	}
	infoStr := fmt.Sprintf("<b>Edited Account [%v]</b>", change)
	var opts telegraph.EditAccountInfoOpts
	if change == "AuthorURL" {
		opts = telegraph.EditAccountInfoOpts{AccessToken: token, AuthorURL: value}
	} else if change == "AuthorName" {
		opts = telegraph.EditAccountInfoOpts{AccessToken: token, AuthorName: value}
	} else {
		opts = telegraph.EditAccountInfoOpts{AccessToken: token, ShortName: value}
	}
	acc, err := telegraph.EditAccountInfo(opts)
	if err != nil {
		_, err = ctx.EffectiveMessage.Reply(b, fmt.Sprintf("An Error Occurred \n\n%v", esc(err.Error())), &gotgbot.SendMessageOpts{ParseMode: "html"})
		if err != nil {
			return fmt.Errorf("failed to send editAccount %v message : %w", change, err)
		}
		return nil
	}
	infoStr += fmt.Sprintf("\n\n<b>Short Name</b>: %v \n\n<b>Access Token</b>: <code>%v</code>", esc(acc.ShortName), token)
	if acc.AuthorName != "" {
		infoStr += fmt.Sprintf("\n\n<b>Author Name</b>: %v", esc(acc.AuthorName))
	}
	if acc.AuthURL != "" {
		infoStr += fmt.Sprintf("\n\n<b>Auth URL</b>: %v", esc(fixURL(acc.AuthURL)))
	}
	if acc.AuthorURL != "" {
		infoStr += fmt.Sprintf("\n\n<b>Author URL</b>: %v", esc(acc.AuthorURL))
	}
	if acc.PageCount != 0 {
		infoStr += fmt.Sprintf("\n\n<b>Page Count</b>: %v", acc.PageCount)
	}
	_, _, err = status.EditText(b, infoStr, &gotgbot.EditMessageTextOpts{ChatId: status.Chat.Id, MessageId: status.MessageId, ParseMode: "html", DisableWebPagePreview: true})
	if err != nil {
		return fmt.Errorf("failed to send editAccount %v message : %w", change, err)
	}
	return nil
}

// If the text is too long for one Telegram message, it is sent as a .txt file instead.
// Returns true if it was sent as a file (so the caller must not send it again).
func checkIfLengthy(s string, b *gotgbot.Bot, ctx *ext.Context) bool {
	if len(s) <= 4096 {
		return false
	}
	// Strip the HTML tags and unescape the entities for the plain text file.
	r := strings.NewReplacer(
		"<b>", "", "</b>", "",
		"<code>", "", "</code>", "",
		"<u>", "", "</u>", "",
		"<i>", "", "</i>", "",
		"&lt;", "<", "&gt;", ">", "&amp;", "&",
	)
	s = r.Replace(s)
	file := fmt.Sprintf("%v_data.txt", ctx.EffectiveMessage.From.Id)
	if err := os.WriteFile(file, []byte(s), 0600); err != nil {
		fmt.Println(err)
		return false
	}
	defer os.Remove(file)
	f, err := os.Open(file)
	if err != nil {
		fmt.Println(err)
		return false
	}
	defer f.Close()
	_, err = b.SendDocument(ctx.EffectiveMessage.Chat.Id, gotgbot.NamedFile{File: f, FileName: "data.txt"}, &gotgbot.SendDocumentOpts{DisableNotification: true, ReplyToMessageId: ctx.EffectiveMessage.MessageId})
	if err != nil {
		fmt.Println(err)
	}
	return true
}

func toImgTag(a []Img) string {
	str := ""
	for _, l := range a { // SayNoToIJ
		str += fmt.Sprintf(`<img src="%v"><figcaption>%v</figcaption>`, l.Link, esc(l.Caption))
	}
	return str
}

// Returns the html content from the replied message (text or .html document).
// Returns "" (and nil error) if an explanation was already sent to the user.
func extractHTMLFromReply(b *gotgbot.Bot, ctx *ext.Context) (string, error) {
	reply := ctx.EffectiveMessage.ReplyToMessage
	if reply == nil {
		_, err := ctx.EffectiveMessage.Reply(b, "Wrong format. You need to reply to some html content text message or document.", &gotgbot.SendMessageOpts{ParseMode: "html"})
		if err != nil {
			return "", fmt.Errorf("failed to send 'no html content' message : %w", err)
		}
		return "", nil
	}
	var content string
	if reply.Document != nil {
		if !isHTMLFile(reply.Document.FileName) {
			_, err := ctx.EffectiveMessage.Reply(b, "File must be an HTML File. It must end with .html", &gotgbot.SendMessageOpts{ParseMode: "html"})
			if err != nil {
				return "", fmt.Errorf("failed to send 'no .html' message : %w", err)
			}
			return "", nil
		}
		bs, err := downloadFile(reply.Document.FileId, b)
		if err != nil {
			return "", fmt.Errorf("failed to download html document : %w", err)
		}
		content = string(bs)
	} else {
		content = reply.Text
	}
	if strings.TrimSpace(content) == "" {
		_, err := ctx.EffectiveMessage.Reply(b, "The message you replied to has no html content. Reply to a text message with HTML or to an .html document.", &gotgbot.SendMessageOpts{ParseMode: "html"})
		if err != nil {
			return "", fmt.Errorf("failed to send 'empty html content' message : %w", err)
		}
		return "", nil
	}
	return content, nil
}
