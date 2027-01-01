package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"
)

// gistAPIBase is a variable so tests can point it at a local server.
var gistAPIBase = "https://api.github.com"

// gistSync mirrors the rule file into a private gist. It exists because a
// PaaS container usually loses its disk on every deploy, and a gist is free
// durable storage that needs no volume.
type gistSync struct {
	token    string
	id       string
	filename string
	debounce time.Duration
	client   *http.Client

	mu     sync.Mutex
	latest []byte
	dirty  bool
	wake   chan struct{}
}

// newGistSyncFromEnv returns nil when the gist settings are absent, which
// keeps the local-file behaviour unchanged.
func newGistSyncFromEnv() *gistSync {
	id := os.Getenv("GIST_ID")
	token := os.Getenv("GIST_TOKEN")
	if id == "" || token == "" {
		return nil
	}

	filename := os.Getenv("GIST_FILENAME")
	if filename == "" {
		filename = "relays.json"
	}

	debounce := 3 * time.Second
	if raw := os.Getenv("GIST_DEBOUNCE_SECONDS"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			debounce = time.Duration(n) * time.Second
		}
	}

	return &gistSync{
		token:    token,
		id:       id,
		filename: filename,
		client:   &http.Client{Timeout: 15 * time.Second},
		wake:     make(chan struct{}, 1),
		debounce: debounce,
	}
}

func (g *gistSync) push(ctx context.Context, data []byte) error {
	payload := map[string]any{
		"files": map[string]any{
			g.filename: map[string]any{"content": string(data)},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, gistAPIBase+"/gists/"+g.id, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+g.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")

	resp, err := g.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("gist update: %s: %s", resp.Status, bytes.TrimSpace(detail))
	}
	return nil
}

func (g *gistSync) fetch(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, gistAPIBase+"/gists/"+g.id, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+g.token)
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := g.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("gist read: %s: %s", resp.Status, bytes.TrimSpace(detail))
	}

	var payload struct {
		Files map[string]struct {
			Content   string `json:"content"`
			Truncated bool   `json:"truncated"`
			RawURL    string `json:"raw_url"`
		} `json:"files"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}

	file, ok := payload.Files[g.filename]
	if !ok {
		// A brand new gist has no file yet; the first push creates it.
		return nil, nil
	}
	if file.Truncated && file.RawURL != "" {
		return g.fetchRaw(ctx, file.RawURL)
	}
	return []byte(file.Content), nil
}

func (g *gistSync) fetchRaw(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+g.token)

	resp, err := g.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("gist raw read: %s", resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

// enqueue is called by the store after each save. It never blocks.
func (g *gistSync) enqueue(data []byte) {
	g.mu.Lock()
	g.latest = append([]byte(nil), data...)
	g.dirty = true
	g.mu.Unlock()

	select {
	case g.wake <- struct{}{}:
	default:
	}
}

// run pushes the newest copy after a quiet moment, so a burst of edits
// becomes one write instead of one per edit.
func (g *gistSync) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			// One last attempt so a clean shutdown does not lose the last edit.
			g.flush(context.Background())
			return
		case <-g.wake:
			if g.debounce > 0 {
				select {
				case <-time.After(g.debounce):
				case <-ctx.Done():
					g.flush(context.Background())
					return
				}
			}
			g.flush(ctx)
		}
	}
}

func (g *gistSync) flush(ctx context.Context) {
	g.mu.Lock()
	if !g.dirty {
		g.mu.Unlock()
		return
	}
	data := g.latest
	g.dirty = false
	g.mu.Unlock()

	if err := g.push(ctx, data); err != nil {
		log.Printf("gist sync: %v (will retry on the next change)", err)
	}
}

// loadGistInto pulls the rules from the gist at startup. When the gist cannot
// be read the local file stays in charge, so a GitHub outage never stops the bot.
func loadGistInto(ctx context.Context, store *Store, g *gistSync) {
	data, err := g.fetch(ctx)
	if err != nil {
		log.Printf("gist load: %v (using the local config)", err)
		return
	}
	if len(data) == 0 {
		return
	}

	rules, err := parseRules(data)
	if err != nil {
		log.Printf("gist load: %v (using the local config)", err)
		return
	}
	if err := store.ReplaceAll(rules); err != nil {
		log.Printf("gist load: %v", err)
		return
	}
	log.Printf("gist load: %d rules from %s", store.Count(), g.filename)
}
