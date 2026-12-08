package main

import (
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/callbackquery"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/message"
	"github.com/joho/godotenv"
)

func main() {
	// Needed for Local Deploys
	godotenv.Load()
	token := os.Getenv("TOKEN")
	if token == "" {
		panic("TOKEN is not set. Get one from @BotFather and set it as an environment variable.")
	}
	if os.Getenv("DATABASE_URL") == "" {
		panic("DATABASE_URL is not set. Please provide a Postgres connection URL.")
	}
	// Bind the port FIRST so Render/Heroku see an open port immediately
	// (fixes "No open ports detected" and the deploy getting cancelled).
	startWebServer()
	startKeepAlive()
	if err := initDB(); err != nil {
		panic("Failed to initialise database: " + err.Error())
	}
	// Telegram can be slow to answer on free hosts, so retry a few times.
	var b *gotgbot.Bot
	var err error
	for i := 1; i <= 5; i++ {
		b, err = gotgbot.NewBot(token, &gotgbot.BotOpts{
			Client:      http.Client{},
			GetTimeout:  gotgbot.DefaultGetTimeout,
			PostTimeout: gotgbot.DefaultPostTimeout,
		})
		if err == nil {
			break
		}
		fmt.Printf("Failed to create bot (attempt %v/5): %v\n", i, err)
		time.Sleep(time.Duration(i) * 3 * time.Second)
	}
	if err != nil {
		panic("Failed to create bot. Please check TOKEN: " + err.Error())
	}
	updater := ext.NewUpdater(&ext.UpdaterOpts{
		ErrorLog: nil,
		DispatcherOpts: ext.DispatcherOpts{
			Error: func(b *gotgbot.Bot, _ *ext.Context, err error) ext.DispatcherAction {
				logTg(b, "An error occurred while handling update : "+err.Error())
				return ext.DispatcherActionNoop
			},
			Panic:       nil,
			ErrorLog:    nil,
			MaxRoutines: 6, // Experimental
		},
	})
	// Dispatcher
	dispatcher := updater.Dispatcher
	// Basic Handlers
	dispatcher.AddHandler(handlers.NewCommand("start", start))
	dispatcher.AddHandler(handlers.NewCommand("help", help))
	dispatcher.AddHandler(handlers.NewCommand("about", about))
	dispatcher.AddHandler(handlers.NewCommand("guide", guide))
	dispatcher.AddHandler(handlers.NewCommand("html", html))
	dispatcher.AddHandler(handlers.NewCommand("stats", stats)) // Owner Only
	dispatcher.AddHandler(handlers.NewCommand("title", setTitle))
	// Accounts Handlers
	dispatcher.AddHandler(handlers.NewCommand("create", newAccount))
	dispatcher.AddHandler(handlers.NewCommand("new", newAccount))
	dispatcher.AddHandler(handlers.NewCommand("accounts", account))
	dispatcher.AddHandler(handlers.NewCommand("editshortname", editShortName))
	dispatcher.AddHandler(handlers.NewCommand("editauthorname", editAuthorName))
	dispatcher.AddHandler(handlers.NewCommand("editauthorurl", editAuthorURL))
	dispatcher.AddHandler(handlers.NewCommand("remove", removeAccount))
	dispatcher.AddHandler(handlers.NewCommand("get", getAccount))
	dispatcher.AddHandler(handlers.NewCommand("add", addAccount))
	// Npost : guided post builder (several spellings so capital letters / typos also work)
	for _, c := range []string{"npost", "Npost"} {
		dispatcher.AddHandler(handlers.NewCommand(c, npostStart))
	}
	for _, c := range []string{"skip", "Skip"} {
		dispatcher.AddHandler(handlers.NewCommand(c, npSkip))
	}
	for _, c := range []string{"done", "Done"} {
		dispatcher.AddHandler(handlers.NewCommand(c, npDone))
	}
	for _, c := range []string{"cancel", "Cancel"} {
		dispatcher.AddHandler(handlers.NewCommand(c, npCancel))
	}
	for _, c := range []string{"confirm", "Confirm", "cofirm", "Cofirm"} {
		dispatcher.AddHandler(handlers.NewCommand(c, npConfirmCmd))
	}
	// Pages Handlers
	dispatcher.AddHandler(handlers.NewCommand("page", newPage))
	dispatcher.AddHandler(handlers.NewCommand("newpage", newPage))
	dispatcher.AddHandler(handlers.NewCommand("editpage", editPage))
	dispatcher.AddHandler(handlers.NewCommand("pages", listPages))
	dispatcher.AddHandler(handlers.NewCommand("views", getViews))
	// Callbacks Handlers
	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Equal("home"), homeCB))
	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Equal("help"), helpCB))
	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Equal("about"), aboutCB))
	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Equal("direct"), directUploadCB))
	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Equal("page"), pageUploadCB))
	// Message Handlers
	// Order matters: register the user + must-join check, then make sure a default
	// account exists BEFORE any command runs, then commands (group 0), then media upload.
	dispatcher.AddHandlerToGroup(handlers.NewMessage(message.Private, preWorks), -2)
	dispatcher.AddHandlerToGroup(handlers.NewMessage(message.Private, checkForDefaultAccount), -1)
	dispatcher.AddHandlerToGroup(handlers.NewMessage(message.Private, upload), 1)
	dispatcher.AddHandlerToGroup(handlers.NewMessage(message.Private, npTextHandler), 2)
	// Polling
	// Request timeout must be comfortably higher than the long-poll timeout (10s),
	// otherwise slow networks give "context deadline exceeded" on getUpdates.
	err = updater.StartPolling(b, &ext.PollingOpts{
		Timeout:            35 * time.Second,
		GetUpdatesOpts:     gotgbot.GetUpdatesOpts{Timeout: 10},
		DropPendingUpdates: true,
	})
	if err != nil {
		panic("Failed to start polling: " + err.Error())
	}
	fmt.Printf("%s is now running...\n", b.User.Username)
	updater.Idle()
	updater.Stop() // Experimental for Production?
	fmt.Printf("%s is now exiting...\n", b.User.Username)
}
