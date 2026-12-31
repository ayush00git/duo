package main

// How duo remembers which Claude and Codex chats belong together.
//
// Each run of duo keeps one small file with the chat that is open on either
// side. The apps can switch chats at any time (/clear, /new, /resume), so duo
// follows along: Claude Code reports its chat through hooks, see alert.go, and
// Codex shows its chat in the window title, which nobody sees inside duo. The
// chats themselves are kept by the apps.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

// chat is a conversation in one of the apps. It has no ID until the user has
// said something, because the apps don't save empty chats.
type chat struct {
	ID    string
	Title string
	File  string `json:",omitempty"` // where Claude Code keeps it
}

// session is a pair of chats that were open side by side.
type session struct {
	Dir           string
	Claude, Codex chat
	Used          time.Time

	mu     sync.Mutex
	path   string
	window string // the chat's name in Claude Code's window title
	open   string // the file of the chat that is open in Claude Code
	empty  string // the ID of the open Codex chat, while it has no messages
}

func sessionsDir() (string, error) {
	config, err := os.UserConfigDir()
	return filepath.Join(config, "duo", "sessions"), err
}

func newSession(store, dir string) *session {
	return &session{Dir: dir, path: filepath.Join(store, time.Now().Format("20060102-150405.000000")+".json")}
}

// loadSessions returns the sessions of a directory, last used first.
func loadSessions(store, dir string) ([]*session, error) {
	files, err := filepath.Glob(filepath.Join(store, "*.json"))
	if err != nil {
		return nil, err
	}
	var all []*session
	for _, path := range files {
		s := &session{path: path}
		data, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(data, s) != nil || s.Dir != dir {
			continue
		}
		if _, err := os.Stat(s.Claude.File); errors.Is(err, os.ErrNotExist) {
			s.Claude = chat{} // Claude Code deletes old chats
		}
		if s.Claude.ID != "" || s.Codex.ID != "" {
			all = append(all, s)
		}
	}
	slices.SortFunc(all, func(a, b *session) int { return b.Used.Compare(a.Used) })
	return all, nil
}

// save writes the session down as used just now. The caller holds s.mu.
func (s *session) save() {
	if s.Claude.ID == "" && s.Codex.ID == "" {
		return
	}
	s.Used = time.Now()
	data, _ := json.MarshalIndent(s, "", "  ")
	os.MkdirAll(filepath.Dir(s.path), 0o700)
	if os.WriteFile(s.path+".new", data, 0o600) == nil {
		os.Rename(s.path+".new", s.path)
	}
}

func (s *session) touch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.save()
}

// claudeChat takes the chat that Claude Code reports. Its title is what the
// user just said, which only names a chat that is new.
func (s *session) claudeChat(c chat) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open = c.File
	if c.ID == "" { // the user has just cleared the chat
		return
	}
	if c.ID == s.Claude.ID {
		c.Title = s.Claude.Title
	} else if c.Title == "" {
		c.Title = s.window
	}
	s.Claude = c
	s.save()
}

// claudeTitle takes Claude Code's window title: a sign, then the chat's name.
func (s *session) claudeTitle(title string) {
	title = strings.TrimLeftFunc(title, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	s.mu.Lock()
	defer s.mu.Unlock()
	if title == "Claude Code" { // has no name yet
		title = ""
	}
	s.window = title
	if title != "" && title != s.Claude.Title && s.Claude.ID != "" {
		s.Claude.Title = title
		s.save()
	}
}

// claudeWorking tells from Claude Code's window title if it is working: the sign
// at the start is then not the usual one.
func claudeWorking(title string) bool {
	sign, _, _ := strings.Cut(title, " ")
	r := []rune(sign)
	return len(r) == 1 && r[0] != '✳' && !unicode.IsLetter(r[0]) && !unicode.IsNumber(r[0])
}

// codexTitles makes Codex show what it is doing and its chat, as
// "Ready | <start of the ID>... | <name>". The name of a chat without messages
// is its full ID.
const codexTitles = `tui.terminal_title=["run-state","thread-id","thread-title"]`

func codexWorking(title string) bool {
	state, _, _ := strings.Cut(title, " | ")
	return state != "" && state != "Ready"
}

var codexTitle = regexp.MustCompile(`^[^|]+ \| ([0-9a-f-]{20,})\.\.\. \| (.+)$`)

func (s *session) codexTitle(title string) {
	m := codexTitle.FindStringSubmatch(title)
	if m == nil {
		return
	}
	start, name := m[1], m[2]
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.HasPrefix(name, start) {
		s.empty = name
		if name == s.Codex.ID { // has messages, but was never given a name
			s.empty = ""
		}
		return
	}
	id := ""
	for _, known := range []string{s.Codex.ID, s.empty, savedCodexChat(start)} {
		if id == "" && strings.HasPrefix(known, start) {
			id = known
		}
	}
	if id == "" {
		return
	}
	s.empty = ""
	if c := (chat{ID: id, Title: name}); c != s.Codex {
		s.Codex = c
		s.save()
	}
}

// messages returns the chat that is open in the app with that name.
func (s *session) messages(name string) []message {
	s.mu.Lock()
	claude, codex := s.open, s.Codex.ID
	if s.empty != "" {
		codex = ""
	}
	s.mu.Unlock()
	switch {
	case name == "Claude" && claude != "":
		return claudeMessages(claude)
	case name == "Codex" && codex != "":
		return codexMessages(codex)
	}
	return nil
}

// savedCodexChat finds the full ID of a chat that was opened with /resume. It
// is in the file name, after the date.
func savedCodexChat(start string) string {
	id := ""
	for _, file := range codexFiles("*-" + start + "*") {
		name := filepath.Base(file)
		name = name[strings.Index(name, start):]
		name = name[:min(len(name), len("01234567-0123-0123-0123-0123456789ab"))]
		if id != "" && id != name {
			return "" // two chats start like this
		}
		id = name
	}
	return id
}

// codexFiles returns the files with such a name, oldest first. A chat has more
// than one if the user has undone something in it.
func codexFiles(name string) []string {
	files, _ := filepath.Glob(filepath.Join(codexHome(), "sessions", "*", "*", "*", name+".jsonl"))
	return files // sorted, and both folders and names start with the date
}

func codexHome() string {
	if home := os.Getenv("CODEX_HOME"); home != "" {
		return home
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".codex")
}
