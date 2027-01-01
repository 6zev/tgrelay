package main

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestAddRuleRemoveAndReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relays.json")

	store, err := OpenStore(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if got := store.Count(); got != 0 {
		t.Fatalf("new store has %d rules, want 0", got)
	}

	added, err := store.AddRule(100, 200)
	if err != nil || !added {
		t.Fatalf("add: added=%v err=%v", added, err)
	}
	if _, err := store.AddRule(100, 300); err != nil {
		t.Fatalf("add: %v", err)
	}
	added, err = store.AddRule(100, 200)
	if err != nil {
		t.Fatalf("add duplicate: %v", err)
	}
	if added {
		t.Fatal("duplicate target was added twice")
	}

	targets := targetsOf(store.Rules(100))
	if want := []int64{200, 300}; !reflect.DeepEqual(targets, want) {
		t.Fatalf("targets = %v, want %v", targets, want)
	}

	// A restart must see the same rules.
	reloaded, err := OpenStore(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if got := targetsOf(reloaded.Rules(100)); !reflect.DeepEqual(got, targets) {
		t.Fatalf("after reload targets = %v, want %v", got, targets)
	}

	removed, err := reloaded.Remove(100, 200)
	if err != nil || !removed {
		t.Fatalf("remove: removed=%v err=%v", removed, err)
	}
	if got := targetsOf(reloaded.Rules(100)); !reflect.DeepEqual(got, []int64{300}) {
		t.Fatalf("after remove targets = %v", got)
	}

	removed, err = reloaded.Remove(100, 999)
	if err != nil || removed {
		t.Fatalf("remove unknown: removed=%v err=%v", removed, err)
	}

	n, err := reloaded.RemoveAll(100)
	if err != nil || n != 1 {
		t.Fatalf("remove all: n=%d err=%v", n, err)
	}
	if got := reloaded.Count(); got != 0 {
		t.Fatalf("store still has %d rules", got)
	}
}

func TestUpdateAndRemoveAt(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "relays.json"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := store.AddRule(1, 2); err != nil {
		t.Fatalf("add: %v", err)
	}

	if err := store.UpdateRule(1, 0, func(rule *Rule) {
		rule.Copy = true
		rule.Include = []string{"release"}
	}); err != nil {
		t.Fatalf("update: %v", err)
	}

	rule := store.Rules(1)[0]
	if !rule.Copy || !reflect.DeepEqual(rule.Include, []string{"release"}) {
		t.Fatalf("rule not updated: %+v", rule)
	}

	if err := store.UpdateRule(1, 5, func(rule *Rule) {}); err == nil {
		t.Fatal("updating a rule that does not exist was accepted")
	}

	removed, err := store.RemoveAt(1, 0)
	if err != nil || !removed {
		t.Fatalf("remove at: removed=%v err=%v", removed, err)
	}
	if got := store.Count(); got != 0 {
		t.Fatalf("store still has %d rules", got)
	}
}

func TestAddRejectsSelfRelay(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "relays.json"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := store.AddRule(7, 7); err == nil {
		t.Fatal("relaying a chat to itself was accepted")
	}
}

func TestDescribeWhenEmpty(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "relays.json"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if got := store.Describe(); got == "" {
		t.Fatal("empty describe returned an empty string")
	}
}

func targetsOf(rules []Rule) []int64 {
	out := make([]int64, 0, len(rules))
	for _, rule := range rules {
		out = append(out, rule.Target)
	}
	return out
}
