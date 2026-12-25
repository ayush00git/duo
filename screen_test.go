package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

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

func TestTypeToBoth(t *testing.T) {
	s, claude, codex := twoPanes()
	var got [2]lockedBuffer
	go io.Copy(&got[0], claude.term)
	go io.Copy(&got[1], codex.term)
	press := func(code rune, mod tea.KeyMod) { s.Update(tea.KeyPressMsg{Code: code, Mod: mod}) }
	// expect checks what each side has received since the last time.
	expect := func(what string, left, right string) {
		t.Helper()
		end := time.Now().Add(2 * time.Second)
		for (got[0].String() != left || got[1].String() != right) && time.Now().Before(end) {
			time.Sleep(5 * time.Millisecond)
		}
		if got[0].String() != left || got[1].String() != right {
			t.Errorf("%s: Claude got %q and Codex got %q", what, got[0].String(), got[1].String())
		}
		got[0].Reset()
		got[1].Reset()
	}
	letter := func(r rune) { s.Update(tea.KeyPressMsg{Code: r, Text: string(r)}) }

	letter('a')
	expect("one side", "a", "")
	press('6', tea.ModCtrl)
	letter('b')
	s.Update(tea.PasteMsg{Content: "c"})
	press(tea.KeyEnter, 0)
	expect("both", "bc\r", "bc\r")
	if footer := ansi.Strip(s.View().Content); !strings.Contains(footer, "typing to both") {
		t.Error("the bottom line doesn't say that both get the text")
	}

	codex.term.Write([]byte("\x1b[?25l1. Yes  2. No"))
	s.Update(alertMsg{codex, "Approve?", true})
	press(tea.KeyEnter, 0)
	expect("Codex asks a question", "\r", "")
	codex.term.Write([]byte("\x1b[?25h")) // answered
	s.Update(outputMsg{})
	letter('d')
	expect("after the question", "d", "d")

	press('6', tea.ModCtrl)
	letter('e')
	expect("back to one", "e", "")
	press('6', tea.ModCtrl)
	press(']', tea.ModCtrl)
	letter('f')
	expect("switching side", "", "f")

	close(codex.done) // Codex was closed
	press('6', tea.ModCtrl)
	if s.both {
		t.Error("typing to both with only one app running")
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func (l *lockedBuffer) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.b.Reset()
}
