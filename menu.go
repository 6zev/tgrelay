package main

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

// The settings menu is a small set of screens driven by callback data:
//
//	m:main          main menu
//	m:list          rules for this chat
//	m:r:<i>         one rule
//	m:mode:<i>      flip forward/copy on rule i
//	m:inc:<i>       ask for include words on rule i
//	m:exc:<i>       ask for exclude words on rule i
//	m:del:<i>       delete rule i
//	m:help          help

func (a *App) onCallback(ctx context.Context, b *bot.Bot, cb *models.CallbackQuery) {
	if _, err := b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
		CallbackQueryID: cb.ID,
	}); err != nil {
		log.Printf("answer callback: %v", err)
	}

	chatID, messageID, ok := callbackTarget(cb)
	if !ok {
		return
	}

	data := cb.Data
	switch {
	case data == "m:main":
		a.showMenu(ctx, b, chatID, messageID)
	case data == "m:list":
		a.showList(ctx, b, chatID, messageID)
	case data == "m:help":
		a.render(ctx, b, chatID, messageID, helpText, backRow())
	case data == "m:add":
		a.setPending(chatID, pendingInput{action: "add"})
		a.render(ctx, b, chatID, messageID,
			"Gửi chat id đích. Ví dụ: -1001234567890\n\nGõ /id trong chat đích để lấy số.",
			backRow())
	case strings.HasPrefix(data, "m:r:"):
		a.showRule(ctx, b, chatID, messageID, indexOf(data))
	case strings.HasPrefix(data, "m:mode:"):
		a.toggleMode(ctx, b, chatID, messageID, indexOf(data))
	case strings.HasPrefix(data, "m:inc:"):
		a.setPending(chatID, pendingInput{action: "include", index: indexOf(data)})
		a.render(ctx, b, chatID, messageID,
			"Gửi các từ khoá bắt buộc, cách nhau bằng dấu phẩy.\nTin chỉ được chuyển khi có ít nhất một từ khoá.\nGửi dấu trừ để xoá hết.",
			backRow())
	case strings.HasPrefix(data, "m:exc:"):
		a.setPending(chatID, pendingInput{action: "exclude", index: indexOf(data)})
		a.render(ctx, b, chatID, messageID,
			"Gửi các từ khoá loại trừ, cách nhau bằng dấu phẩy.\nTin có từ khoá này sẽ không được chuyển.\nGửi dấu trừ để xoá hết.",
			backRow())
	case strings.HasPrefix(data, "m:src:"):
		a.setPending(chatID, pendingInput{action: "srcthread", index: indexOf(data)})
		a.render(ctx, b, chatID, messageID,
			"Gửi topic id nguồn, chỉ tin trong topic đó mới được chuyển.\nGõ /id trong topic để lấy số. Gửi 0 để nhận mọi topic.",
			backRow())
	case strings.HasPrefix(data, "m:dst:"):
		a.setPending(chatID, pendingInput{action: "dstthread", index: indexOf(data)})
		a.render(ctx, b, chatID, messageID,
			"Gửi topic id đích, tin sẽ được chuyển vào topic đó.\nGõ /id trong topic đích để lấy số. Gửi 0 để dùng topic mặc định.",
			backRow())
	case strings.HasPrefix(data, "m:del:"):
		if _, err := a.store.RemoveAt(chatID, indexOf(data)); err != nil {
			log.Printf("remove rule: %v", err)
		}
		a.showList(ctx, b, chatID, messageID)
	default:
		a.showMenu(ctx, b, chatID, messageID)
	}
}

func callbackTarget(cb *models.CallbackQuery) (chatID int64, messageID int, ok bool) {
	msg := cb.Message.Message
	if msg == nil {
		return 0, 0, false
	}
	return msg.Chat.ID, msg.ID, true
}

func indexOf(data string) int {
	parts := strings.Split(data, ":")
	if len(parts) < 3 {
		return -1
	}
	n, err := strconv.Atoi(parts[2])
	if err != nil {
		return -1
	}
	return n
}

func backRow() [][]models.InlineKeyboardButton {
	return [][]models.InlineKeyboardButton{
		{{Text: "« Quay lại", CallbackData: "m:main"}},
	}
}

func (a *App) showMenu(ctx context.Context, b *bot.Bot, chatID int64, messageID int) {
	text := fmt.Sprintf("Cấu hình relay\n\nChat này: %d\nSố relay: %d", chatID, len(a.store.Rules(chatID)))
	rows := [][]models.InlineKeyboardButton{
		{
			{Text: "➕ Thêm relay", CallbackData: "m:add"},
			{Text: "📋 Danh sách", CallbackData: "m:list"},
		},
		{
			{Text: "❓ Trợ giúp", CallbackData: "m:help"},
		},
	}
	a.render(ctx, b, chatID, messageID, text, rows)
}

func (a *App) showList(ctx context.Context, b *bot.Bot, chatID int64, messageID int) {
	rules := a.store.Rules(chatID)
	if len(rules) == 0 {
		a.render(ctx, b, chatID, messageID, "Chat này chưa có relay nào.", [][]models.InlineKeyboardButton{
			{{Text: "➕ Thêm relay", CallbackData: "m:add"}},
			{{Text: "« Quay lại", CallbackData: "m:main"}},
		})
		return
	}

	text := "Các relay của chat này:"
	rows := make([][]models.InlineKeyboardButton, 0, len(rules)+1)
	for i, rule := range rules {
		text += "\n" + describeRule(chatID, rule)
		rows = append(rows, []models.InlineKeyboardButton{{
			Text:         fmt.Sprintf("%d · %s", rule.Target, modeLabel(rule)),
			CallbackData: fmt.Sprintf("m:r:%d", i),
		}})
	}
	rows = append(rows, []models.InlineKeyboardButton{
		{Text: "➕ Thêm relay", CallbackData: "m:add"},
		{Text: "« Quay lại", CallbackData: "m:main"},
	})
	a.render(ctx, b, chatID, messageID, text, rows)
}

func (a *App) showRule(ctx context.Context, b *bot.Bot, chatID int64, messageID int, index int) {
	a.renderRule(ctx, b, chatID, messageID, index)
}

func (a *App) renderRule(ctx context.Context, b *bot.Bot, chatID int64, messageID int, index int) {
	rules := a.store.Rules(chatID)
	if index < 0 || index >= len(rules) {
		a.showList(ctx, b, chatID, messageID)
		return
	}
	rule := rules[index]

	text := fmt.Sprintf("Relay %d\n\nTừ: %d\nĐến: %d\nKiểu: %s", index+1, chatID, rule.Target, modeLabel(rule))
	text += "\nTopic nguồn: " + sourceThreadLabel(rule)
	text += "\nTopic đích: " + targetThreadLabel(rule)
	if len(rule.Include) > 0 {
		text += "\nBắt buộc có: " + joinWords(rule.Include)
	}
	if len(rule.Exclude) > 0 {
		text += "\nLoại trừ: " + joinWords(rule.Exclude)
	}

	rows := [][]models.InlineKeyboardButton{
		{{Text: "Đổi kiểu: " + modeLabel(rule), CallbackData: fmt.Sprintf("m:mode:%d", index)}},
		{
			{Text: "Từ khoá bắt buộc", CallbackData: fmt.Sprintf("m:inc:%d", index)},
			{Text: "Từ khoá loại trừ", CallbackData: fmt.Sprintf("m:exc:%d", index)},
		},
		{{Text: "Nguồn: " + sourceThreadLabel(rule), CallbackData: fmt.Sprintf("m:src:%d", index)}},
		{{Text: "Đích: " + targetThreadLabel(rule), CallbackData: fmt.Sprintf("m:dst:%d", index)}},
		{{Text: "🗑 Xoá relay này", CallbackData: fmt.Sprintf("m:del:%d", index)}},
		{{Text: "« Quay lại", CallbackData: "m:list"}},
	}
	a.render(ctx, b, chatID, messageID, text, rows)
}

func (a *App) toggleMode(ctx context.Context, b *bot.Bot, chatID int64, messageID int, index int) {
	err := a.store.UpdateRule(chatID, index, func(rule *Rule) {
		rule.Copy = !rule.Copy
	})
	if err != nil {
		log.Printf("toggle mode: %v", err)
	}
	a.renderRule(ctx, b, chatID, messageID, index)
}

func sourceThreadLabel(rule Rule) string {
	if rule.SourceThread <= 0 {
		return "mọi topic"
	}
	return fmt.Sprintf("topic %d", rule.SourceThread)
}

func targetThreadLabel(rule Rule) string {
	if rule.TargetThread <= 0 {
		return "mặc định"
	}
	return fmt.Sprintf("topic %d", rule.TargetThread)
}

func modeLabel(rule Rule) string {
	if rule.Copy {
		return "copy"
	}
	return "forward"
}

func (a *App) render(ctx context.Context, b *bot.Bot, chatID int64, messageID int, text string, rows [][]models.InlineKeyboardButton) {
	markup := &models.InlineKeyboardMarkup{InlineKeyboard: rows}

	if messageID > 0 {
		if _, err := b.EditMessageText(ctx, &bot.EditMessageTextParams{
			ChatID:      chatID,
			MessageID:   messageID,
			Text:        text,
			ReplyMarkup: markup,
		}); err == nil {
			return
		}
	}

	if _, err := b.SendMessage(ctx, &bot.SendMessageParams{
		ChatID:      chatID,
		Text:        text,
		ReplyMarkup: markup,
	}); err != nil {
		log.Printf("menu to %d: %v", chatID, err)
	}
}
