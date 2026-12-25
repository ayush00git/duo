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

func twoPanes() (*screen, *pane, *pane) {
	claude, codex := newPane("Claude", nil), newPane("Codex", nil)
	claude.pty, codex.pty = os.Stdin, os.Stdin // count as started
	claude.term.Write([]byte("left side"))
	codex.term.Write([]byte("right side"))
	s := newScreen(claude, codex)
	s.Update(tea.WindowSizeMsg{Width: 101, Height: 12})
	return s, claude, codex
}

func TestZoom(t *testing.T) {
	s, claude, codex := twoPanes()
	key := func(code rune) { s.Update(tea.KeyPressMsg{Code: code, Mod: tea.ModCtrl}) }
	first := func() string { return strings.TrimSpace(strings.Split(ansi.Strip(s.View().Content), "\n")[0]) }

	key('\\')
	if first() != "left side" || claude.term.Width() != 101 {
		t.Errorf("zoomed on the left: %q, %d wide", first(), claude.term.Width())
	}
	key(']')
	if first() != "right side" || codex.term.Width() != 101 {
		t.Errorf("zoomed on the right: %q, %d wide", first(), codex.term.Width())
	}
	s.Update(tea.MouseClickMsg{X: 3, Y: 3, Button: tea.MouseLeft})
	if s.focus != 1 {
		t.Error("a click switched to the hidden side")
	}
	key('\\')
	if !strings.Contains(first(), "│") || claude.term.Width() != 50 || codex.term.Width() != 50 {
		t.Errorf("back to both: %q", first())
	}
}
