package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
)

// Rule is one forwarding rule: what to do with a message seen in a source chat.
type Rule struct {
	Target  int64    `json:"target"`
	Copy    bool     `json:"copy,omitempty"`    // copy instead of forward
	Include []string `json:"include,omitempty"` // forward only if the text contains one of these
	Exclude []string `json:"exclude,omitempty"` // never forward if the text contains one of these

	// SourceThread limits the rule to one forum topic of the source chat.
	// Zero means every topic.
	SourceThread int `json:"source_thread,omitempty"`
	// TargetThread sends into one forum topic of the target chat.
	// Zero means the target's default topic.
	TargetThread int `json:"target_thread,omitempty"`
}

// Store keeps the rules on disk so a restart does not lose them.
type Store struct {
	mu     sync.Mutex
	path   string
	relays map[int64][]Rule

	// notify is called with the new file contents after every successful
	// save. It must not block: the store holds its lock while calling it.
	notify func([]byte)
}

// SetNotifier installs the hook used to mirror the config somewhere else,
// such as a gist. Call it before the bot starts serving updates.
func (s *Store) SetNotifier(fn func([]byte)) {
	s.mu.Lock()
	s.notify = fn
	s.mu.Unlock()
}

// ReplaceAll swaps the whole rule set, used when the config comes from a
// remote copy at startup.
func (s *Store) ReplaceAll(rules map[int64][]Rule) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.relays = rules
	return s.saveLocked()
}

type storeFile struct {
	Relays map[string][]Rule `json:"relays"`
}

func OpenStore(path string) (*Store, error) {
	s := &Store{path: path, relays: make(map[int64][]Rule)}

	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return s, nil
	}

	rules, err := parseRules(data)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	s.relays = rules
	return s, nil
}

// parseRules reads the JSON body shared by the local file and the gist copy.
func parseRules(data []byte) (map[int64][]Rule, error) {
	var file storeFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, err
	}

	rules := make(map[int64][]Rule, len(file.Relays))
	for rawSource, list := range file.Relays {
		source, err := strconv.ParseInt(rawSource, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("bad chat id %q: %w", rawSource, err)
		}
		rules[source] = dedupeRules(list)
	}
	return rules, nil
}

// AddRule appends a rule unless the source already sends to that target.
func (s *Store) AddRule(source, target int64) (bool, error) {
	if source == target {
		return false, errors.New("a chat cannot relay to itself")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, rule := range s.relays[source] {
		if rule.Target == target {
			return false, nil
		}
	}
	s.relays[source] = append(s.relays[source], Rule{Target: target})
	return true, s.saveLocked()
}

func (s *Store) Rules(source int64) []Rule {
	s.mu.Lock()
	defer s.mu.Unlock()

	rules := s.relays[source]
	out := make([]Rule, len(rules))
	copy(out, rules)
	return out
}

// UpdateRule rewrites one rule in place; the callback decides what changes.
func (s *Store) UpdateRule(source int64, index int, change func(*Rule)) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	rules := s.relays[source]
	if index < 0 || index >= len(rules) {
		return fmt.Errorf("rule %d does not exist", index)
	}
	change(&rules[index])
	return s.saveLocked()
}

func (s *Store) RemoveAt(source int64, index int) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rules := s.relays[source]
	if index < 0 || index >= len(rules) {
		return false, nil
	}
	s.relays[source] = append(rules[:index:index], rules[index+1:]...)
	if len(s.relays[source]) == 0 {
		delete(s.relays, source)
	}
	return true, s.saveLocked()
}

func (s *Store) Remove(source, target int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rules, ok := s.relays[source]
	if !ok {
		return false, nil
	}

	kept := make([]Rule, 0, len(rules))
	removed := false
	for _, rule := range rules {
		if rule.Target == target {
			removed = true
			continue
		}
		kept = append(kept, rule)
	}
	if !removed {
		return false, nil
	}

	if len(kept) == 0 {
		delete(s.relays, source)
	} else {
		s.relays[source] = kept
	}
	return true, s.saveLocked()
}

func (s *Store) RemoveAll(source int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	n := len(s.relays[source])
	if n == 0 {
		return 0, nil
	}
	delete(s.relays, source)
	return n, s.saveLocked()
}

func (s *Store) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	n := 0
	for _, rules := range s.relays {
		n += len(rules)
	}
	return n
}

// Sources lists every source chat that has rules, sorted.
func (s *Store) Sources() []int64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	sources := make([]int64, 0, len(s.relays))
	for source := range s.relays {
		sources = append(sources, source)
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i] < sources[j] })
	return sources
}

func (s *Store) Describe() string {
	sources := s.Sources()
	if len(sources) == 0 {
		return "Chưa có relay nào. Mở /settings để thêm."
	}

	out := "Các relay đang có:"
	for _, source := range sources {
		for _, rule := range s.Rules(source) {
			out += "\n" + describeRule(source, rule)
		}
	}
	return out
}

func describeRule(source int64, rule Rule) string {
	mode := "forward"
	if rule.Copy {
		mode = "copy"
	}
	line := fmt.Sprintf("%d -> %d (%s)", source, rule.Target, mode)
	if rule.SourceThread > 0 {
		line += fmt.Sprintf(" từ topic %d", rule.SourceThread)
	}
	if rule.TargetThread > 0 {
		line += fmt.Sprintf(" vào topic %d", rule.TargetThread)
	}
	if len(rule.Include) > 0 {
		line += " +[" + joinWords(rule.Include) + "]"
	}
	if len(rule.Exclude) > 0 {
		line += " -[" + joinWords(rule.Exclude) + "]"
	}
	return line
}

func joinWords(words []string) string {
	out := ""
	for i, w := range words {
		if i > 0 {
			out += ", "
		}
		out += w
	}
	return out
}

func (s *Store) saveLocked() error {
	file := storeFile{Relays: make(map[string][]Rule, len(s.relays))}
	for source, rules := range s.relays {
		file.Relays[fmt.Sprint(source)] = rules
	}

	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}

	if dir := filepath.Dir(s.path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}

	// Write then rename, so a crash mid-write cannot leave a half file behind.
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	if s.notify != nil {
		s.notify(data)
	}
	return nil
}

func dedupeRules(rules []Rule) []Rule {
	seen := make(map[int64]bool, len(rules))
	out := make([]Rule, 0, len(rules))
	for _, rule := range rules {
		if seen[rule.Target] {
			continue
		}
		seen[rule.Target] = true
		out = append(out, rule)
	}
	return out
}
