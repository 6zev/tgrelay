package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"time"
)

// startHealthServer listens on $PORT when the platform sets one, which is how
// Render, Koyeb and similar hosts expect a web service to behave. It does
// nothing when PORT is empty, so running the bot on a plain server is unchanged.
func startHealthServer(ctx context.Context, store *Store, started time.Time) {
	port := os.Getenv("PORT")
	if port == "" {
		return
	}

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           healthHandler(store, started),
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	go func() {
		log.Printf("health server listening on :%s", port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("health server: %v", err)
		}
	}()
}

// healthHandler answers the platform's health check and a small status page.
// It reports counts only: chat ids are private and this page may be public.
func healthHandler(store *Store, started time.Time) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		payload := struct {
			Service string `json:"service"`
			Uptime  string `json:"uptime"`
			Sources int    `json:"sources"`
			Rules   int    `json:"rules"`
		}{
			Service: "tgrelay",
			Uptime:  time.Since(started).Round(time.Second).String(),
			Sources: len(store.Sources()),
			Rules:   store.Count(),
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(payload)
	})

	return mux
}
