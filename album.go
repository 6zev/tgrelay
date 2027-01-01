package main

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

// Telegram delivers an album as one update per item, all sharing a
// media_group_id. Forwarding them one by one would scatter a photo set into
// separate messages, so they are collected for a moment and sent together.
const albumWindow = 800 * time.Millisecond

type albumKey struct {
	chatID int64
	group  string
}

type albumBuffer struct {
	ids      []int
	text     string
	threadID int
	timer    *time.Timer
}

type albumSet struct {
	mu      sync.Mutex
	pending map[albumKey]*albumBuffer
}

func (a *App) bufferAlbum(ctx context.Context, b *bot.Bot, msg *models.Message) {
	key := albumKey{chatID: msg.Chat.ID, group: msg.MediaGroupID}

	a.albums.mu.Lock()
	if a.albums.pending == nil {
		a.albums.pending = make(map[albumKey]*albumBuffer)
	}
	buf, ok := a.albums.pending[key]
	if !ok {
		buf = &albumBuffer{}
		a.albums.pending[key] = buf
	}
	buf.ids = append(buf.ids, msg.ID)
	buf.threadID = msg.MessageThreadID
	if buf.text == "" {
		buf.text = messageText(msg)
	}

	// Restart the window on each item: the album is done when nothing new
	// has arrived for albumWindow.
	if buf.timer != nil {
		buf.timer.Stop()
	}
	buf.timer = time.AfterFunc(albumWindow, func() {
		a.flushAlbum(b, key)
	})
	a.albums.mu.Unlock()
}

func (a *App) flushAlbum(b *bot.Bot, key albumKey) {
	a.albums.mu.Lock()
	buf, ok := a.albums.pending[key]
	if !ok {
		a.albums.mu.Unlock()
		return
	}
	delete(a.albums.pending, key)
	ids := buf.ids
	text := buf.text
	threadID := buf.threadID
	a.albums.mu.Unlock()

	if len(ids) == 0 {
		return
	}

	ctx := context.Background()
	for _, rule := range a.store.Rules(key.chatID) {
		if !ruleMatches(rule, text, threadID) {
			continue
		}
		if rule.Copy {
			// Telegram has no batch copy, so a copied album arrives as
			// separate messages. Forwarding keeps it whole.
			for _, id := range ids {
				if _, err := b.CopyMessage(ctx, &bot.CopyMessageParams{
					ChatID:          rule.Target,
					MessageThreadID: rule.TargetThread,
					FromChatID:      key.chatID,
					MessageID:       id,
				}); err != nil {
					log.Printf("copy album item %d -> %d: %v", key.chatID, rule.Target, err)
				}
			}
			continue
		}
		if _, err := b.ForwardMessages(ctx, &bot.ForwardMessagesParams{
			ChatID:          rule.Target,
			MessageThreadID: rule.TargetThread,
			FromChatID:      key.chatID,
			MessageIDs:      ids,
		}); err != nil {
			log.Printf("forward album %d -> %d (%d items): %v", key.chatID, rule.Target, len(ids), err)
		}
	}
}
