package main

import (
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestScreenAlerts(t *testing.T) {
	claude, codex := newPane("Claude", nil), newPane("Codex", nil)
	claude.pty, codex.pty = os.Stdin, os.Stdin // count as started
	s := newScreen(claude, codex)
	s.Update(tea.WindowSizeMsg{Width: 100, Height: 10})
	footer := func() string {
		lines := strings.Split(ansi.Strip(s.View().Content), "\n")
		return lines[len(lines)-1]
	}

	codex.term.Write([]byte("\x1b[?25l1. Yes  2. No"))
	if _, cmd := s.Update(alertMsg{codex, "Approve?", true}); cmd != nil {
		t.Error("notified while the user is looking at duo")
	}
	if !strings.HasSuffix(footer(), "Codex needs you") {
		t.Errorf("bottom line is %q", footer())
	}

	s.Update(tea.BlurMsg{})
	if _, cmd := s.Update(alertMsg{codex, "Approve?", true}); cmd == nil {
		t.Error("did not notify while the user is away")
	}
	s.Update(tea.FocusMsg{})
	if _, cmd := s.Update(alertMsg{codex, "Bye", false}); cmd != nil {
		t.Error("notified after the user came back")
	}

	s.Update(alertMsg{codex, "Approve?", true})
	codex.term.Write([]byte("\x1b[?25h")) // answered
	s.Update(outputMsg{})
	if strings.Contains(footer(), "needs you") {
		t.Errorf("bottom line is still %q", footer())
	}
}
