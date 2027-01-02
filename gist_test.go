package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeGist is a tiny stand-in for the GitHub gist API.
type fakeGist struct {
	content   string
	getCalls  int
	patchCall int
	lastPatch map[string]any
}

func (f *fakeGist) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/gists/abc123", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			f.getCalls++
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"files": map[string]any{
					"relays.json": map[string]any{
						"content":   f.content,
						"truncated": false,
					},
				},
			})
		case http.MethodPatch:
			f.patchCall++
			body, _ := io.ReadAll(r.Body)
			var payload map[string]any
			_ = json.Unmarshal(body, &payload)
			f.lastPatch = payload

			files, _ := payload["files"].(map[string]any)
			entry, _ := files["relays.json"].(map[string]any)
			if text, ok := entry["content"].(string); ok {
				f.content = text
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"abc123"}`))
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	return mux
}

func withFakeGist(t *testing.T) (*fakeGist, func()) {
	t.Helper()

	fake := &fakeGist{content: `{"relays":{"100":[{"target":200}]}}`}
	srv := httptest.NewServer(fake.handler())

	previous := gistAPIBase
	gistAPIBase = srv.URL

	return fake, func() {
		gistAPIBase = previous
		srv.Close()
	}
}

func newTestSync(fake *fakeGist) *gistSync {
	return &gistSync{
		token:    "test-token",
		id:       "abc123",
		filename: "relays.json",
		debounce: 0,
		client:   &http.Client{Timeout: 5 * time.Second},
		wake:     make(chan struct{}, 1),
	}
}

func TestGistFetch(t *testing.T) {
	fake, cleanup := withFakeGist(t)
	defer cleanup()

	g := newTestSync(fake)
	data, err := g.fetch(context.Background())
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if string(data) != fake.content {
		t.Fatalf("fetch returned %q, want %q", data, fake.content)
	}
}

func TestGistPush(t *testing.T) {
	fake, cleanup := withFakeGist(t)
	defer cleanup()

	g := newTestSync(fake)
	want := `{"relays":{"1":[{"target":2}]}}`
	if err := g.push(context.Background(), []byte(want)); err != nil {
		t.Fatalf("push: %v", err)
	}
	if fake.patchCall != 1 {
		t.Fatalf("patch calls = %d, want 1", fake.patchCall)
	}
	if fake.content != want {
		t.Fatalf("gist content = %q, want %q", fake.content, want)
	}
}

func TestGistMissingFileReturnsNothing(t *testing.T) {
	fake := &fakeGist{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"files":{}}`))
	}))
	defer srv.Close()

	previous := gistAPIBase
	gistAPIBase = srv.URL
	defer func() { gistAPIBase = previous }()

	g := newTestSync(fake)
	data, err := g.fetch(context.Background())
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if len(data) != 0 {
		t.Fatalf("fetch of an empty gist returned %q", data)
	}
}

func TestEnqueueThenFlushPushesOnce(t *testing.T) {
	fake, cleanup := withFakeGist(t)
	defer cleanup()

	g := newTestSync(fake)
	g.enqueue([]byte(`{"relays":{}}`))
	g.enqueue([]byte(`{"relays":{"5":[{"target":6}]}}`))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		g.run(ctx)
		close(done)
	}()

	deadline := time.After(2 * time.Second)
	for fake.patchCall == 0 {
		select {
		case <-deadline:
			cancel()
			t.Fatal("no push happened")
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	<-done

	if fake.patchCall != 1 {
		t.Fatalf("patch calls = %d, want 1: the two edits should collapse into one write", fake.patchCall)
	}
	if !strings.Contains(fake.content, `"5"`) {
		t.Fatalf("the last edit did not win: %s", fake.content)
	}
}

func TestLoadGistIntoStore(t *testing.T) {
	fake, cleanup := withFakeGist(t)
	defer cleanup()

	store, err := OpenStore(filepath.Join(t.TempDir(), "relays.json"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	g := newTestSync(fake)
	loadGistInto(context.Background(), store, g)

	rules := store.Rules(100)
	if len(rules) != 1 || rules[0].Target != 200 {
		t.Fatalf("rules after load = %+v, want one rule to 200", rules)
	}
}

func TestLoadGistKeepsLocalOnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	previous := gistAPIBase
	gistAPIBase = srv.URL
	defer func() { gistAPIBase = previous }()

	store, err := OpenStore(filepath.Join(t.TempDir(), "relays.json"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := store.AddRule(1, 2); err != nil {
		t.Fatalf("add: %v", err)
	}

	g := newTestSync(&fakeGist{})
	loadGistInto(context.Background(), store, g)

	if got := store.Count(); got != 1 {
		t.Fatalf("rules after a failed load = %d, want the local 1", got)
	}
}

func TestFailedPushKeepsTheEditQueued(t *testing.T) {
	// First patch fails, second succeeds: the edit must survive the failure.
	var attempts int
	var stored string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		attempts++
		if attempts == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"boom"}`))
			return
		}
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		files, _ := payload["files"].(map[string]any)
		entry, _ := files["relays.json"].(map[string]any)
		stored, _ = entry["content"].(string)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	previous := gistAPIBase
	gistAPIBase = srv.URL
	defer func() { gistAPIBase = previous }()

	previousDelay := retryDelay
	retryDelay = time.Millisecond
	defer func() { retryDelay = previousDelay }()

	g := newTestSync(&fakeGist{})
	want := `{"relays":{"9":[{"target":10}]}}`
	g.enqueue([]byte(want))

	g.pushWithRetry(context.Background())

	if attempts < 2 {
		t.Fatalf("attempts = %d, want at least 2: a failed push must be retried", attempts)
	}
	if stored != want {
		t.Fatalf("stored %q, want %q: the edit was lost", stored, want)
	}
	if g.dirty {
		t.Fatal("still marked dirty after a successful retry")
	}
}
