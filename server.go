package main

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

// startWebServer binds to $PORT so that platforms like Render / Heroku / Koyeb
// (which only run "web services") detect an open port and keep the bot alive.
// It is the Go equivalent of the tiny Flask app people usually add to Python bots.
func startWebServer() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080" // Local default. Render sets PORT (10000) automatically.
	}
	mux := http.NewServeMux()
	handler := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "Telegraph Go Bot is running.")
	}
	mux.HandleFunc("/", handler)
	mux.HandleFunc("/health", handler)
	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		fmt.Printf("Web server listening on port %v\n", port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Printf("Web server stopped: %v\n", err)
		}
	}()
}

// startKeepAlive pings the app's own public URL every few minutes.
// Render's free web services sleep after ~15 minutes without incoming HTTP traffic,
// which would also stop the bot's polling.
// Uses KEEP_ALIVE_URL, or RENDER_EXTERNAL_URL (set automatically by Render), or APP_URL.
func startKeepAlive() {
	u := os.Getenv("KEEP_ALIVE_URL")
	if u == "" {
		u = os.Getenv("RENDER_EXTERNAL_URL")
	}
	if u == "" {
		u = os.Getenv("APP_URL")
	}
	if u == "" {
		return
	}
	u = strings.TrimRight(u, "/") + "/health"
	go func() {
		client := &http.Client{Timeout: 20 * time.Second}
		ticker := time.NewTicker(10 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			resp, err := client.Get(u)
			if err != nil {
				fmt.Printf("Keep-alive ping failed: %v\n", err)
				continue
			}
			resp.Body.Close()
		}
	}()
	fmt.Printf("Keep-alive pinging %v every 10 minutes\n", u)
}
