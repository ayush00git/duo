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
	if footer := ansi.Strip(s.View().Content); strings.Contains(footer, "typing to both") || !strings.Contains(footer, "typing to Claude only") {
		t.Error("the bottom line doesn't say that only Claude gets the text")
	}
	codex.term.Write([]byte("\x1b[?25h")) // answered
	s.Update(outputMsg{})
	letter('d')
	expect("after the question", "d", "d")
	if footer := ansi.Strip(s.View().Content); !strings.Contains(footer, "typing to both") {
		t.Error("the bottom line doesn't say that both get the text again")
	}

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

func TestDragLine(t *testing.T) {
	s, claude, codex := twoPanes() // 101 wide
	var got [2]lockedBuffer
	for i, p := range s.panes {
		p.term.Write([]byte("\x1b[?1002h\x1b[?1006h")) // the app wants to know about the mouse
		go io.Copy(&got[i], p.term)
	}
	click := func(x int) { s.Update(tea.MouseClickMsg{X: x, Y: 3, Button: tea.MouseLeft}) }
	move := func(x int) { s.Update(tea.MouseMotionMsg{X: x, Y: 3, Button: tea.MouseLeft}) }
	release := func(x int) { s.Update(tea.MouseReleaseMsg{X: x, Y: 3, Button: tea.MouseLeft}) }
	expect := func(when string, left, right int) {
		t.Helper()
		if l, r := claude.term.Width(), codex.term.Width(); l != left || r != right {
			t.Errorf("%s: %d and %d wide, want %d and %d", when, l, r, left, right)
		}
	}

	expect("at the start", 50, 50)
	click(50)
	for x := 30; x <= 70; x++ {
		move(x)
		expect("while dragging", x, 100-x)
	}
	move(99)
	expect("too far right", 70, 30)
	move(0)
	expect("too far left", 30, 70)
	move(60)
	release(60)
	move(40)
	expect("after letting go", 60, 40)
	if s.focus != 0 {
		t.Error("dragging the line switched sides")
	}

	zoom := tea.KeyPressMsg{Code: '\\', Mod: tea.ModCtrl}
	s.Update(zoom)
	click(60)
	move(80)
	release(80)
	s.Update(zoom)
	expect("after zooming", 60, 40)
	for _, size := range []struct{ width, left, right int }{{201, 120, 80}, {41, 20, 20}, {101, 60, 40}} {
		s.Update(tea.WindowSizeMsg{Width: size.width, Height: 12})
		expect("in another terminal size", size.left, size.right)
	}

	// Everything until here was not for the apps, except for the click while zoomed.
	time.Sleep(50 * time.Millisecond)
	got[0].Reset()
	if got[1].String() != "" {
		t.Errorf("Codex got %q", got[1].String())
	}
	click(63)
	move(20) // selects text, over the line and beyond
	release(20)
	want := "\x1b[<0;3;4M\x1b[<32;1;4M\x1b[<0;1;4m"
	for end := time.Now().Add(2 * time.Second); got[1].String() != want && time.Now().Before(end); {
		time.Sleep(5 * time.Millisecond)
	}
	if got[0].String() != "" || got[1].String() != want {
		t.Errorf("selecting text: Claude got %q and Codex got %q", got[0].String(), got[1].String())
	}
	expect("after selecting text", 60, 40)
}

func TestHeldMessageAppExits(t *testing.T) {
	p := newPane("Claude", nil)
	p.term.Write([]byte("❯ draft"))
	draws := make(chan tea.Msg, 10)
	p.notify = func(msg tea.Msg) { draws <- msg }
	ended := make(chan struct{})
	go func() { p.deliver(); close(ended) }()
	p.post("hi")
	for !p.held.Load() {
		select {
		case <-draws:
		case <-time.After(5 * time.Second):
			t.Fatal("the message does not count as held")
		}
	}
	close(p.done)
	<-ended
	if p.held.Load() {
		t.Error("still held after the app has exited")
	}
}

func TestHeldMessage(t *testing.T) {
	s, claude, codex := twoPanes()
	draws := make(chan tea.Msg, 10)
	claude.notify = func(msg tea.Msg) { draws <- msg }
	defer close(claude.done)
	var typed lockedBuffer
	go io.Copy(&typed, claude.term)
	gets := func(want string) {
		t.Helper()
		for end := time.Now().Add(2 * time.Second); !strings.HasSuffix(typed.String(), want); {
			if time.Now().After(end) {
				t.Fatalf("Claude got %q, want %q", typed.String(), want)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	footer := func() string {
		lines := strings.Split(ansi.Strip(s.View().Content), "\n")
		return lines[len(lines)-1]
	}
	// drawn waits until the bottom line is drawn again and says so, or not.
	drawn := func(waiting bool) {
		t.Helper()
		timeout := time.After(5 * time.Second)
		for strings.Contains(footer(), "waiting") != waiting {
			select {
			case <-draws:
			case <-timeout:
				t.Fatalf("not drawn again, waiting should be %v", waiting)
			}
		}
	}
	const news = "a message is waiting for Claude's input box"

	claude.term.Write([]byte("\r\x1b[K❯ draft"))
	go claude.deliver()
	claude.post("[From Codex] hi")
	time.Sleep(300 * time.Millisecond)
	if strings.Contains(footer(), "waiting") {
		t.Errorf("too early: %q", footer())
	}
	drawn(true)
	for _, key := range []rune{']', '\\'} { // from the other side, and zoomed
		if !strings.HasSuffix(footer(), news) {
			t.Errorf("bottom line is %q", footer())
		}
		s.Update(tea.KeyPressMsg{Code: key, Mod: tea.ModCtrl})
	}
	if !strings.HasSuffix(footer(), news) {
		t.Errorf("zoomed: %q", footer())
	}

	s.switchTo(0)
	codex.term.Write([]byte("\x1b[?25l1. Yes  2. No"))
	s.Update(alertMsg{codex, "Approve?", true})
	if !strings.HasSuffix(footer(), "Codex needs you") {
		t.Errorf("a question comes first, but the bottom line is %q", footer())
	}
	codex.needy = false

	claude.term.Write([]byte("\r\x1b[K❯ ")) // the user has sent the draft
	gets("[From Codex] hi")
	claude.term.Write([]byte("[From Codex] hi"))
	gets("\r")
	if !strings.HasSuffix(footer(), news) {
		t.Errorf("the message was not sent yet, but the bottom line is %q", footer())
	}
	claude.term.Write([]byte("\r\x1b[K❯ "))
	drawn(false)
	if strings.Contains(footer(), "waiting") {
		t.Errorf("bottom line is still %q", footer())
	}
}
