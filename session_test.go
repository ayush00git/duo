package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	idA = "01a2ae1e-e966-75c0-abb7-e0cc4987cc9a"
	idB = "01a2ae1e-fe8e-70e3-ac18-dc44f374d7d8"
	idC = "01a2ae1f-23f8-7913-9a9e-cab020a97403"
	idD = "01a2b257-d85c-75a1-9fea-f1723076f15e"
	idE = "01a2b258-31c1-7483-b87c-3a083daa1962"
)

func TestCodexChat(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	day := filepath.Join(home, "sessions", "2026", "12", "25")
	os.MkdirAll(day, 0o700)
	os.WriteFile(filepath.Join(day, "rollout-2026-12-25T22-15-05-"+idC+".jsonl"), nil, 0o600)
	os.WriteFile(filepath.Join(day, "rollout-2026-12-25T22-16-05-"+idD+".jsonl"), nil, 0o600)
	os.WriteFile(filepath.Join(day, "rollout-2026-12-25T22-17-05-"+idD+"_"+idA+".jsonl"), nil, 0o600)

	s := newSession(t.TempDir(), "/p")
	for _, step := range []struct {
		title string
		want  chat
	}{
		{"Ready", chat{}},
		{"Ready | " + idA[:29] + "... | " + idA, chat{}}, // no messages yet
		{"Ready | " + idA[:29] + "... | Fix the bug", chat{ID: idA, Title: "Fix the bug"}},
		{"Working | " + idB[:29] + "... | " + idB, chat{ID: idA, Title: "Fix the bug"}}, // after /new
		{"Working | " + idB[:29] + "... | Go | Rust", chat{ID: idB, Title: "Go | Rust"}},
		{"Ready | " + idC[:29] + "... | Old chat", chat{ID: idC, Title: "Old chat"}}, // after /resume
		{"Ready | " + idD[:29] + "... | Undone", chat{ID: idD, Title: "Undone"}},     // after /resume, and it has two files
		{"Ready | " + idC[:29] + "... | Old chat", chat{ID: idC, Title: "Old chat"}},
		{"Ready | 0000ae1f-23f8-7913-9a9e-cab02... | Unknown", chat{ID: idC, Title: "Old chat"}},
	} {
		if s.codexTitle(step.title); s.Codex != step.want {
			t.Errorf("after %q: got %+v, want %+v", step.title, s.Codex, step.want)
		}
	}
}

func TestWorking(t *testing.T) {
	for title, want := range map[string]bool{"": false, "Claude Code": false, "✳ Claude Code": false, "✳ Fix bug": false, "◐ Fix bug": true, "◑ Claude Code": true} {
		if got := claudeWorking(title); got != want {
			t.Errorf("Claude, %q: got %v", title, got)
		}
	}
	for title, want := range map[string]bool{"": false, "Ready": false, "Ready | 01a2... | Fix bug": false, "Working | 01a2... | Ready": true, "Starting | 01a2... | Fix bug": true} {
		if got := codexWorking(title); got != want {
			t.Errorf("Codex, %q: got %v", title, got)
		}
	}
}

func TestClaudeChat(t *testing.T) {
	s := newSession(t.TempDir(), "/p")
	check := func(when, id, title string) {
		t.Helper()
		if s.Claude.ID != id || s.Claude.Title != title {
			t.Errorf("%s: got %+v", when, s.Claude)
		}
	}
	s.claudeTitle("✳ Claude Code")
	check("at the start", "", "")
	s.claudeChat(chat{ID: "1", Title: "fix the bug please"})
	check("first message", "1", "fix the bug please")
	s.claudeTitle("◐ Fix bug")
	check("named", "1", "Fix bug")
	s.claudeChat(chat{ID: "1", Title: "thanks"})
	check("second message", "1", "Fix bug")
	s.claudeTitle("✳ Claude Code")
	s.claudeChat(chat{ID: "2", Title: "something new"})
	check("after /clear", "2", "something new")
	s.claudeTitle("✳ Old chat")
	s.claudeChat(chat{ID: "3"})
	check("after /resume", "3", "Old chat")
}

func TestLoadSessions(t *testing.T) {
	store := t.TempDir()
	file := filepath.Join(t.TempDir(), "chat.jsonl")
	os.WriteFile(file, nil, 0o600)
	add := func(dir string, claude, codex chat) *session {
		s := newSession(store, dir)
		s.Claude, s.Codex = claude, codex
		s.touch()
		time.Sleep(2 * time.Millisecond) // for a new file name and time
		return s
	}
	first := add("/p", chat{"1", "one", file}, chat{ID: "x"})
	add("/other", chat{"2", "two", file}, chat{})
	add("/p", chat{}, chat{}) // nothing was said
	add("/p", chat{"3", "three", file + ".gone"}, chat{ID: "y"})
	add("/p", chat{"4", "four", file + ".gone"}, chat{})
	first.touch() // used again

	got, err := loadSessions(store, "/p")
	if err != nil || len(got) != 2 {
		t.Fatalf("got %d sessions, %v", len(got), err)
	}
	if got[0].Claude != first.Claude || got[0].Codex != first.Codex {
		t.Errorf("the last used session is %+v", got[0])
	}
	if got[1].Claude.ID != "" || got[1].Codex.ID != "y" {
		t.Errorf("a deleted Claude chat was kept: %+v", got[1])
	}
	got[0].touch()
	if files, _ := filepath.Glob(filepath.Join(store, "*")); len(files) != 4 {
		t.Errorf("resuming made a new file: %v", files)
	}
}

func TestCommands(t *testing.T) {
	if a := claudeCommand("duo", "s", "").Args; slices.Contains(a, "--resume") {
		t.Errorf("new Claude chat: %q", a)
	}
	if a := claudeCommand("duo", "s", "1").Args; !slices.Equal(a[len(a)-2:], []string{"--resume", "1"}) {
		t.Errorf("earlier Claude chat: %q", a)
	}
	if a := codexCommand("duo", "s", "/p", "").Args; a[1] == "resume" {
		t.Errorf("new Codex chat: %q", a)
	}
	if a := codexCommand("duo", "s", "/p", "1").Args; a[1] != "resume" || a[len(a)-1] != "1" {
		t.Errorf("earlier Codex chat: %q", a)
	}
}

func TestPicker(t *testing.T) {
	var all []*session
	for _, title := range []string{"first", "second", "third"} {
		all = append(all, &session{Claude: chat{ID: "1", Title: title}, Used: time.Now().Add(-3 * time.Hour)})
	}
	p := &picker{sessions: all}
	p.Update(tea.WindowSizeMsg{Width: 60, Height: 13}) // room for two
	p.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	p.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	p.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	view := ansi.Strip(p.View().Content)
	if strings.Contains(view, "first") || !strings.Contains(view, "❯ 3 hours ago\n     ✻  third\n     >_ new chat") {
		t.Errorf("view:\n%s", view)
	}
	if n := strings.Count(view, "\n") + 1; n > 13 {
		t.Errorf("%d lines don't fit", n)
	}
	p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if p.chosen != all[2] {
		t.Error("enter chose the wrong session")
	}
}
