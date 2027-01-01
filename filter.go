package main

import (
	"strings"

	"github.com/go-telegram/bot/models"
)

// messageText is what the filters look at: the text, or the caption for media.
func messageText(msg *models.Message) string {
	if msg.Text != "" {
		return msg.Text
	}
	return msg.Caption
}

// ruleMatches reports whether a message should be sent under this rule.
// An excluded word always wins; if there are include words, at least one
// must be present. threadID is the forum topic the message came from.
func ruleMatches(rule Rule, text string, threadID int) bool {
	if rule.SourceThread > 0 && rule.SourceThread != threadID {
		return false
	}

	lower := strings.ToLower(text)

	for _, word := range rule.Exclude {
		if word != "" && strings.Contains(lower, strings.ToLower(word)) {
			return false
		}
	}
	if len(rule.Include) == 0 {
		return true
	}
	for _, word := range rule.Include {
		if word != "" && strings.Contains(lower, strings.ToLower(word)) {
			return true
		}
	}
	return false
}

// splitWords turns "a, b, c" into ["a" "b" "c"], dropping blanks and the
// leading "+" or "-" people type out of habit.
func splitWords(raw string) []string {
	out := []string{}
	for _, part := range strings.Split(raw, ",") {
		word := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(part), "+"))
		word = strings.TrimSpace(strings.TrimPrefix(word, "-"))
		if word != "" {
			out = append(out, word)
		}
	}
	return out
}
