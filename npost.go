package main

// /Npost : guided post builder.
// Flow: /Npost [account] Title -> description -> images/videos -> text under them
//       -> (repeat media + text as often as wanted) -> /done -> promo text -> /confirm
// Media sent while a session is active is uploaded automatically and added to the post.

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/StarkBotsIndustries/telegraph/v2"
)

const (
	npDesc    = iota + 1 // waiting for the description (or /skip)
	npMedia              // waiting for images/videos (or /skip, /done)
	npText               // waiting for the text/link shown under the media (or /skip)
	npPromo              // waiting for the final promo text (or /skip)
	npConfirm            // waiting for /confirm or /cancel
)

type npItem struct {
	MsgID int64
	Kind  string // "image" or "video"
	URL   string
}

type npBlock struct {
	Items []npItem
	Text  string
}

type npSession struct {
	Step      int
	Token     string
	AccountNo int
	Title     string
	Desc      string
	Blocks    []npBlock
	Cur       []npItem // media of the block that is being built
	Promo     string
	Ver       int // bumped when uploads finish, used to send one "media added" message
	Pending   int // uploads currently running
}

// Updates are handled in parallel, so every access must go through npMu.
var npSessions = map[int64]*npSession{}
var npMu sync.Mutex

func npActive(id int64) bool {
	npMu.Lock()
	defer npMu.Unlock()
	return npSessions[id] != nil
}

const npUsage = `<b>Create a post with the bot</b>

<code>/Npost account_number Title here</code>

Example: <code>/Npost 0 My Awesome Post</code>

The account number is optional (default is 0). See /accounts for your accounts.`

func npReply(b *gotgbot.Bot, ctx *ext.Context, text string) error {
	_, err := ctx.EffectiveMessage.Reply(b, text, &gotgbot.SendMessageOpts{ParseMode: "html", DisableWebPagePreview: true})
	if err != nil {
		return fmt.Errorf("failed to send Npost message: %w", err)
	}
	return nil
}

const npPromptDesc = "📝 <b>Step 1: Description</b>\n\nSend a short description. It will be shown at the top of the post in normal text.\n\nOr send /skip to skip it. Use /cancel anytime to cancel."

const npPromptMedia = "📸 <b>Step 2: Images / Videos</b>\n\nSend or forward your images/videos (up to 5 together works great). I will upload them automatically and keep your order.\n\nOr send /skip to continue without media."

const npPromptMore = "➕ <b>More images / videos?</b>\n\nSend them now to add another group.\n\n/done - no more media, go to the last promo text\n/skip - add only a text line\n/cancel - cancel the post"

const npPromptText = "🔗 <b>Text / Link</b>\n\nSend the text or link to show right below these media (links become clickable).\n\nOr send /skip for no text."

const npPromptPromo = "📣 <b>Last step: Promo text</b>\n\nSend the promo text for the end of the post (links become clickable).\n\nOr send /skip to skip it."

func npSummary(s *npSession) string {
	media := 0
	for _, bl := range s.Blocks {
		media += len(bl.Items)
	}
	yn := func(v string) string {
		if strings.TrimSpace(v) == "" {
			return "no"
		}
		return "yes"
	}
	return fmt.Sprintf("📋 <b>Post Summary</b>\n\n<b>Account:</b> %v\n<b>Title:</b> %v\n<b>Description:</b> %v\n<b>Media:</b> %v in %v group(s)\n<b>Promo text:</b> %v\n\nSend /confirm to create the post or /cancel to cancel.", s.AccountNo, esc(s.Title), yn(s.Desc), media, len(s.Blocks), yn(s.Promo))
}

// ---------------------------------------------------------------- commands

func npostStart(b *gotgbot.Bot, ctx *ext.Context) error {
	id := ctx.EffectiveMessage.From.Id
	args := getArgs(ctx)
	accNo := 0
	titleParts := args
	if len(args) > 0 {
		if n, err := strconv.Atoi(args[0]); err == nil {
			accNo = n
			titleParts = args[1:]
		}
	}
	if len(titleParts) == 0 {
		return npReply(b, ctx, npUsage)
	}
	tokens := GetAllAccounts(id)
	if accNo < 0 || accNo >= len(tokens) || tokens[accNo] == "" {
		return npReply(b, ctx, fmt.Sprintf("❌ Account <b>%v</b> doesn't exist. You have accounts 0 to %v. See /accounts", accNo, len(tokens)-1))
	}
	s := &npSession{
		Step:      npDesc,
		Token:     tokens[accNo],
		AccountNo: accNo,
		Title:     truncate(strings.Join(titleParts, " "), 256),
	}
	npMu.Lock()
	old := npSessions[id]
	npSessions[id] = s
	npMu.Unlock()
	text := fmt.Sprintf("✅ <b>New post started</b>\n\n<b>Account:</b> %v\n<b>Title:</b> %v\n\n", accNo, esc(s.Title))
	if old != nil {
		text = "♻️ Your previous unfinished post was discarded.\n\n" + text
	}
	return npReply(b, ctx, text+npPromptDesc)
}

func npNoSession(b *gotgbot.Bot, ctx *ext.Context) error {
	return npReply(b, ctx, "You have no post in progress. Start one with <code>/Npost account_number Title</code>")
}

func npSkip(b *gotgbot.Bot, ctx *ext.Context) error {
	id := ctx.EffectiveMessage.From.Id
	npMu.Lock()
	s := npSessions[id]
	if s == nil {
		npMu.Unlock()
		return npNoSession(b, ctx)
	}
	reply := ""
	switch s.Step {
	case npDesc:
		s.Desc = ""
		s.Step = npMedia
		reply = npPromptMedia
	case npMedia:
		// No (more) media for this group, ask for the text instead
		s.Step = npText
		reply = npPromptText
	case npText:
		if len(s.Cur) > 0 {
			s.Blocks = append(s.Blocks, npBlock{Items: s.Cur})
			s.Cur = nil
		}
		s.Step = npMedia
		reply = npPromptMore
	case npPromo:
		s.Promo = ""
		s.Step = npConfirm
		reply = npSummary(s)
	default:
		reply = "Send /confirm to create the post or /cancel to cancel."
	}
	npMu.Unlock()
	return npReply(b, ctx, reply)
}

func npDone(b *gotgbot.Bot, ctx *ext.Context) error {
	id := ctx.EffectiveMessage.From.Id
	npMu.Lock()
	s := npSessions[id]
	if s == nil {
		npMu.Unlock()
		return npNoSession(b, ctx)
	}
	reply := ""
	switch s.Step {
	case npMedia, npText:
		if len(s.Cur) > 0 {
			s.Blocks = append(s.Blocks, npBlock{Items: s.Cur})
			s.Cur = nil
		}
		s.Step = npPromo
		reply = npPromptPromo
	case npDesc:
		reply = "First send the description, or /skip it."
	case npPromo:
		reply = "Send the promo text, or /skip it."
	default:
		reply = "Send /confirm to create the post or /cancel to cancel."
	}
	npMu.Unlock()
	return npReply(b, ctx, reply)
}

func npCancel(b *gotgbot.Bot, ctx *ext.Context) error {
	id := ctx.EffectiveMessage.From.Id
	npMu.Lock()
	s := npSessions[id]
	delete(npSessions, id)
	npMu.Unlock()
	if s == nil {
		return npNoSession(b, ctx)
	}
	return npReply(b, ctx, "❌ Post cancelled.")
}

func npConfirmCmd(b *gotgbot.Bot, ctx *ext.Context) error {
	id := ctx.EffectiveMessage.From.Id
	npMu.Lock()
	s := npSessions[id]
	if s == nil {
		npMu.Unlock()
		return npNoSession(b, ctx)
	}
	if s.Step != npConfirm {
		npMu.Unlock()
		return npReply(b, ctx, "Your post isn't ready yet. Please finish the steps first (or /cancel).")
	}
	token, title, desc, promo := s.Token, s.Title, s.Desc, s.Promo
	blocks := make([]npBlock, len(s.Blocks))
	copy(blocks, s.Blocks)
	npMu.Unlock()

	content := buildNpostHTML(desc, blocks, promo)
	if content == "" {
		return npReply(b, ctx, "Your post is empty. Use /cancel and start again with <code>/Npost</code>.")
	}
	b.SendChatAction(ctx.EffectiveMessage.Chat.Id, "typing")
	authorName, authorURL := getAuthor(token)
	page, err := telegraph.CreatePage(telegraph.CreatePageOpts{
		AccessToken: token,
		Title:       title,
		AuthorName:  authorName,
		AuthorURL:   authorURL,
		HTMLContent: content,
	})
	if err != nil {
		return npReply(b, ctx, "❌ Failed to create the post: "+esc(err.Error())+"\n\nYou can send /confirm to try again or /cancel.")
	}
	npMu.Lock()
	if npSessions[id] == s {
		delete(npSessions, id)
	}
	npMu.Unlock()
	_, err = ctx.EffectiveMessage.Reply(b, fmt.Sprintf("✅ <b>Post created!</b>\n\n<b>Title:</b> %v\n\n%v", esc(page.Title), fixURL(page.URL)), &gotgbot.SendMessageOpts{ParseMode: "html"})
	if err != nil {
		return fmt.Errorf("failed to send Npost result message: %w", err)
	}
	return nil
}

// ---------------------------------------------------------------- text input

// Handles the plain text answers (description, text under media, promo text).
func npTextHandler(b *gotgbot.Bot, ctx *ext.Context) error {
	m := ctx.EffectiveMessage
	if m == nil || m.From == nil || m.Text == "" || strings.HasPrefix(m.Text, "/") {
		return nil
	}
	id := m.From.Id
	npMu.Lock()
	s := npSessions[id]
	if s == nil {
		npMu.Unlock()
		return nil
	}
	reply := ""
	switch s.Step {
	case npDesc:
		s.Desc = m.Text
		s.Step = npMedia
		reply = npPromptMedia
	case npText:
		s.Blocks = append(s.Blocks, npBlock{Items: s.Cur, Text: m.Text})
		s.Cur = nil
		s.Step = npMedia
		reply = "✅ Added.\n\n" + npPromptMore
	case npPromo:
		s.Promo = m.Text
		s.Step = npConfirm
		reply = npSummary(s)
	case npMedia:
		reply = "Please send images/videos now, or use:\n\n/skip - add a text line instead\n/done - go to the last promo text\n/cancel - cancel the post"
	default:
		reply = "Send /confirm to create the post or /cancel to cancel."
	}
	npMu.Unlock()
	return npReply(b, ctx, reply)
}

// ---------------------------------------------------------------- media input

// Called from upload() when the user has a running /Npost session.
func npHandleMedia(b *gotgbot.Bot, ctx *ext.Context, fileID, kind string, size int64) error {
	m := ctx.EffectiveMessage
	id := m.From.Id
	chatID := m.Chat.Id
	npMu.Lock()
	s := npSessions[id]
	if s == nil {
		npMu.Unlock()
		return nil
	}
	if s.Step != npMedia && s.Step != npText {
		step := s.Step
		npMu.Unlock()
		hint := "I'm not expecting media right now. Please send the text asked in the last message, or /cancel."
		if step == npConfirm {
			hint = "Your post is ready. Send /confirm to create it or /cancel."
		}
		return npReply(b, ctx, hint)
	}
	s.Pending++
	npMu.Unlock()

	b.SendChatAction(chatID, "typing")
	url, realKind, err := processMedia(b, fileID, kind, size)

	npMu.Lock()
	s.Pending--
	if s.Pending < 0 {
		s.Pending = 0
	}
	current := npSessions[id] == s
	if err == nil && current {
		s.Cur = append(s.Cur, npItem{MsgID: m.MessageId, Kind: realKind, URL: url})
		// Keep the order in which the user sent them, even if uploads finish in another order
		sort.Slice(s.Cur, func(i, j int) bool { return s.Cur[i].MsgID < s.Cur[j].MsgID })
	}
	schedule := false
	ver := 0
	if current && s.Pending == 0 && len(s.Cur) > 0 {
		s.Ver++
		ver = s.Ver
		schedule = true
	}
	npMu.Unlock()

	if schedule {
		go npAfterMedia(b, chatID, id, s, ver)
	}
	if err != nil {
		return npReply(b, ctx, "⚠️ I couldn't add this media:\n\n"+esc(err.Error()))
	}
	return nil
}

// Waits a moment after the last upload, then sends ONE message for a whole forwarded album
// and asks for the text that goes below the media.
func npAfterMedia(b *gotgbot.Bot, chatID, userID int64, s *npSession, ver int) {
	time.Sleep(3 * time.Second)
	npMu.Lock()
	if npSessions[userID] != s || s.Ver != ver || s.Pending != 0 || len(s.Cur) == 0 || (s.Step != npMedia && s.Step != npText) {
		npMu.Unlock()
		return
	}
	s.Step = npText
	n := len(s.Cur)
	npMu.Unlock()
	text := fmt.Sprintf("✅ <b>%v media added</b> to this group.\n\nYou can still send more images/videos to add to this group.\n\n", n) + npPromptText
	_, err := b.SendMessage(chatID, text, &gotgbot.SendMessageOpts{ParseMode: "html", DisableWebPagePreview: true})
	if err != nil {
		fmt.Printf("Failed to send Npost media message: %v\n", err)
	}
}

// ---------------------------------------------------------------- page content

func buildNpostHTML(desc string, blocks []npBlock, promo string) string {
	var sb strings.Builder
	if strings.TrimSpace(desc) != "" {
		sb.WriteString("<p>" + linkify(desc) + "</p>")
	}
	for _, bl := range blocks {
		sb.WriteString(npMediaHTML(bl.Items))
		if strings.TrimSpace(bl.Text) != "" {
			sb.WriteString("<p>" + linkify(bl.Text) + "</p>")
		}
	}
	if strings.TrimSpace(promo) != "" {
		sb.WriteString("<hr><p>" + linkify(promo) + "</p>")
	}
	return sb.String()
}

// Consecutive images go into one <figure> (album, max 5). Each video gets its own <figure>.
func npMediaHTML(items []npItem) string {
	var sb strings.Builder
	imgs := []string{}
	flush := func() {
		if len(imgs) == 0 {
			return
		}
		sb.WriteString("<figure>")
		for _, u := range imgs {
			sb.WriteString(`<img src="` + u + `">`)
		}
		sb.WriteString("</figure>")
		imgs = []string{}
	}
	for _, it := range items {
		if it.Kind == "video" {
			flush()
			sb.WriteString(`<figure><video src="` + it.URL + `"></video></figure>`)
		} else {
			imgs = append(imgs, it.URL)
			if len(imgs) == 5 {
				flush()
			}
		}
	}
	flush()
	return sb.String()
}

// Escapes the text, keeps the line breaks and turns links into clickable links.
func linkify(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		words := strings.Split(line, " ")
		for i, w := range words {
			words[i] = linkWord(w)
		}
		out = append(out, strings.Join(words, " "))
	}
	return strings.Join(out, "<br>")
}

func linkWord(w string) string {
	core := strings.TrimRight(w, ".,;:!?)]}'")
	tail := w[len(core):]
	lower := strings.ToLower(core)
	href := ""
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		href = core
	} else if strings.HasPrefix(lower, "t.me/") || strings.HasPrefix(lower, "www.") {
		href = "https://" + core
	}
	if href == "" || len(core) < 6 || strings.ContainsAny(core, "\"<>") {
		return esc(w)
	}
	return `<a href="` + esc(href) + `">` + esc(core) + `</a>` + esc(tail)
}
