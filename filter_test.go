package main

import (
	"reflect"
	"testing"
)

func TestRuleMatches(t *testing.T) {
	cases := []struct {
		name   string
		rule   Rule
		text   string
		thread int
		want   bool
	}{
		{"no filters passes", Rule{}, "anything at all", 0, true},
		{"include hit", Rule{Include: []string{"release"}}, "New RELEASE is out", 0, true},
		{"include miss", Rule{Include: []string{"release"}}, "just chatting", 0, false},
		{"one of several includes", Rule{Include: []string{"release", "deploy"}}, "deploying now", 0, true},
		{"exclude wins", Rule{Include: []string{"release"}, Exclude: []string{"skip"}}, "release skip", 0, false},
		{"exclude alone", Rule{Exclude: []string{"spam"}}, "buy SPAM now", 0, false},
		{"exclude miss", Rule{Exclude: []string{"spam"}}, "hello", 0, true},
		{"empty text with include", Rule{Include: []string{"x"}}, "", 0, false},
		{"empty text without filters", Rule{}, "", 0, true},
		{"source thread matches", Rule{SourceThread: 12}, "hi", 12, true},
		{"source thread differs", Rule{SourceThread: 12}, "hi", 13, false},
		{"source thread rejects untopiced chat", Rule{SourceThread: 12}, "hi", 0, false},
		{"no source thread accepts any topic", Rule{}, "hi", 99, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ruleMatches(tc.rule, tc.text, tc.thread); got != tc.want {
				t.Fatalf("ruleMatches = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSplitWords(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"a, b, c", []string{"a", "b", "c"}},
		{"  alpha ,, beta  ", []string{"alpha", "beta"}},
		{"+release, -draft", []string{"release", "draft"}},
		{"", []string{}},
	}
	for _, tc := range cases {
		if got := splitWords(tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("splitWords(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestParseThread(t *testing.T) {
	cases := []struct {
		in      string
		want    int
		wantErr bool
	}{
		{"42", 42, false},
		{" 42 ", 42, false},
		{"0", 0, false},
		{"-", 0, false},
		{"abc", 0, true},
		{"-5", 0, true},
	}
	for _, tc := range cases {
		got, err := parseThread(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("parseThread(%q) accepted a bad value", tc.in)
			}
			continue
		}
		if err != nil {
			t.Fatalf("parseThread(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("parseThread(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}
