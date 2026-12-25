package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func typeText(s *screen, text string) {
	for _, r := range text {
		s.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func TestAskBoth(t *testing.T) {
	s, claude, codex := twoPanes()
	open := tea.KeyPressMsg{Code: '6', Mod: tea.ModCtrl}

	s.Update(open)
	typeText(s, "Go or")
	s.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	s.Update(tea.PasteMsg{Content: "Rust?\nPick one."})
	v := s.View()
	lines := strings.Split(ansi.Strip(v.Content), "\n")
	if len(lines) != 12 || !strings.HasPrefix(lines[8], " ❯ Go or") || !strings.HasPrefix(lines[10], "   Pick one.") {
		t.Errorf("the box is wrong:\n%s", strings.Join(lines, "\n"))
	}
	if v.Cursor == nil || v.Cursor.Y != 10 || v.Cursor.X != 12 {
		t.Errorf("the cursor is at %+v", v.Cursor)
	}
	s.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	for _, p := range []*pane{claude, codex} {
		if len(p.inbox) != 1 {
			t.Fatalf("%s got %d messages", p.name, len(p.inbox))
		}
		if got := <-p.inbox; got != "Go or\nRust?\nPick one." {
			t.Errorf("%s got %q", p.name, got)
		}
	}
	if s.asking || s.ask.Value() != "" {
		t.Error("the box is still open or not empty")
	}

	// Closing with esc sends nothing and keeps the text, an empty text sends nothing.
	s.Update(open)
	s.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	s.Update(open)
	typeText(s, "later")
	s.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if s.asking || len(claude.inbox)+len(codex.inbox) != 0 || s.ask.Value() != "later" {
		t.Error("esc or an empty text went wrong")
	}

	// Long texts are kept whole although the box shows only a part.
	s.ask.Reset()
	s.Update(open)
	long := strings.TrimSpace(strings.Repeat("line\n", 300))
	s.Update(tea.PasteMsg{Content: long})
	if n := strings.Count(s.View().Content, "\n") + 1; n != 12 {
		t.Errorf("a long text makes the screen %d lines", n)
	}
	s.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := <-codex.inbox; got != long {
		t.Errorf("got %d of %d bytes", len(got), len(long))
	}

	close(codex.done) // Codex was closed
	if s.Update(open); s.asking {
		t.Error("asking both with only one app running")
	}
}
