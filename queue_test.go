package main

import (
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// app plays Claude Code or Codex: it draws an input box, and reacts to the keys
// that matter for the queue.
type app struct {
	p     *pane
	keys  strings.Builder // everything it got
	box   string
	stash string   // Claude Code's
	sent  []string // also Codex's history
	past  int
	slow  time.Duration    // how long it takes to draw
	after func(key string) // called when a key was handled

	draws int
	mu    sync.Mutex
	drawn int
}

const clearScreen = "\x1b[2J\x1b[H\x1b[?25h"

func (a *app) draw() { a.p.term.Write([]byte(a.screen())) }

func (a *app) screen() string {
	above, sign := "", "❯ "
	if a.stash != "" {
		above = "draft stashed"
	}
	if a.p.name == "Codex" {
		sign = "› "
	}
	return clearScreen + above + "\r\n---\r\n" + sign + a.box
}

func (a *app) Write(b []byte) (int, error) {
	a.keys.Write(b)
	switch key := string(b); key {
	case "\r":
		a.sent, a.box, a.stash = append(a.sent, a.box), a.stash, ""
		a.past = 0
	case "\x13":
		a.stash, a.box = a.box, ""
	case "\x03":
		a.sent, a.box = append(a.sent, a.box), ""
	case "\x1b[A":
		a.past++
		a.box = a.sent[len(a.sent)-a.past]
	default:
		a.box += key
	}
	screen := a.screen()
	a.draws++
	nth := a.draws
	time.AfterFunc(a.slow, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if nth > a.drawn { // never an older screen over a newer one
			a.drawn = nth
			a.p.term.Write([]byte(screen))
		}
	})
	if a.after != nil {
		a.after(string(b))
	}
	return len(b), nil
}

func apps(t *testing.T) (s *screen, claude, codex *app) {
	s = newScreen(newPane("Claude", nil), newPane("Codex", nil))
	claude, codex = &app{p: s.panes[0]}, &app{p: s.panes[1]}
	for _, a := range []*app{claude, codex} {
		a.p.pty = os.Stdin // counts as started
		a.draw()
		go io.Copy(a, a.p.term)
		go a.p.deliver()
		t.Cleanup(func() { close(a.p.done); a.p.term.Close() })
	}
	s.Update(tea.WindowSizeMsg{Width: 101, Height: 24})
	return s, claude, codex
}

// pause lets the apps and duo go on for some seconds, and waits for them.
func pause(seconds int) {
	time.Sleep(time.Duration(seconds) * time.Second)
	synctest.Wait()
}

func rowsOf(s *screen) []string {
	s.updateQueue()
	return strings.Split(ansi.Strip(s.View().Content), "\n")
}

func rowWith(s *screen, text string) int {
	for y, row := range rowsOf(s) {
		if strings.Contains(row, text) {
			return y
		}
	}
	return -1
}

func click(s *screen, x, y int) {
	s.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	s.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
}

// The arrow sends a message ahead of the others, and the draft stays.
func TestSendNow(t *testing.T) {
	for side, name := range []string{"Claude", "Codex"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, claude, codex := apps(t)
				a := []*app{claude, codex}[side]
				a.box = "draft"
				a.draw()
				for _, text := range []string{"one", "two", "three"} {
					a.p.post(text)
				}
				pause(3)
				click(s, 90, 23)
				click(s, 1, rowWith(s, "↑ two"))
				pause(3)
				if got := a.sent[len(a.sent)-1]; got != "two" || a.box != "draft" {
					t.Fatalf("sent %q, and the box has %q", a.sent, a.box)
				}
				if rowWith(s, "↑ two") >= 0 || rowWith(s, "↑ one") < 0 || rowWith(s, "↑ three") < rowWith(s, "↑ one") {
					t.Errorf("the queue is wrong:\n%s", strings.Join(rowsOf(s), "\n"))
				}

				s.switchTo(side)
				s.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // sends the draft, then the rest follows
				pause(5)
				if got := strings.Join(a.sent, " "); !strings.HasSuffix(got, "two draft one three") || a.p.unread.Load() != 0 {
					t.Errorf("sent %q, %d left", got, a.p.unread.Load())
				}
				if s.updateQueue(); s.queue || a.p.term.Height() != 23 {
					t.Error("the queue is still open")
				}
			})
		})
	}
}

// Text that the user has set aside in Claude Code comes back when a message is
// sent. It must not be taken for the message, or Enter would send it.
func TestStashedDraft(t *testing.T) {
	for i, draft := range []string{"draft", "h i", "hi", "draft"} { // also if it looks like the message
		synctest.Test(t, func(t *testing.T) {
			_, claude, _ := apps(t)
			claude.after = func(got string) {
				if got == "hi" && i == 3 {
					claude.slow = 4 * time.Second // to show that it was sent
				}
			}
			claude.stash = draft
			claude.draw()
			claude.p.post("hi")
			pause(10)
			if got := claude.keys.String(); got != "hi\r" || claude.box != draft {
				t.Errorf("%q: Claude got %q, the box has %q", draft, got, claude.box)
			}
			if draft != "hi" && claude.p.unread.Load() != 0 {
				t.Errorf("%q: the message still counts as waiting", draft)
			}
		})
	}
}

func TestSendNowRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, claude, codex := apps(t)
		claude.box, claude.stash = "second draft", "first draft"
		claude.draw()
		notices := make(chan tea.Msg, 100)
		claude.p.notify = func(msg tea.Msg) {
			if _, ok := msg.(noticeMsg); ok {
				notices <- msg
			}
		}
		claude.p.post("hi")
		pause(3)
		claude.p.sendNow(claude.p.queued()[0])
		pause(3)
		if claude.keys.String() != "" || len(notices) != 1 || len(claude.p.queued()) != 1 {
			t.Errorf("with a stash: Claude got %q, %d notices, %d left", claude.keys.String(), len(notices), len(claude.p.queued()))
		}

		codex.p.post("hi")
		codex.p.term.Write([]byte(clearScreen + "\x1b[?25l1. Yes  2. No"))
		if got := codex.p.sendNow(codex.p.queued()[0]); !strings.Contains(got, "needs your answer") {
			t.Errorf("during a question: %q", got)
		}
		pause(3)
		if s.updateQueue(); codex.keys.String() != "" && codex.keys.String() != "hi" {
			t.Errorf("during a question, Codex got %q", codex.keys.String())
		}
	})
}

func TestQueuePanel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, claude, codex := apps(t)
		codex.p.term.Write([]byte("\x1b[?1002h\x1b[?1006h")) // the app wants to know about the mouse
		underlined := func() bool { return strings.Contains(s.View().Content, "\x1b[33;4ma message is waiting") }
		move := func(y int) { s.Update(tea.MouseMotionMsg{X: 90, Y: y, Button: tea.MouseNone}) }

		click(s, 90, 23)
		if s.queue {
			t.Error("opened without a message")
		}
		claude.box = "draft"
		claude.draw()
		claude.p.post("first " + strings.Repeat("世界 ", 60))
		claude.p.post("second\n" + strings.Repeat("line\n", 30) + "the end")
		pause(3)
		s.switchTo(1)

		move(5)
		if underlined() || s.View().MouseMode != tea.MouseModeAllMotion {
			t.Error("underlined without the mouse, or not following it")
		}
		move(23)
		if !underlined() {
			t.Error("not underlined with the mouse over it")
		}
		s.Update(tea.WindowSizeMsg{Width: 101, Height: 30})
		if underlined() {
			t.Error("still underlined after the line has moved")
		}
		s.Update(tea.WindowSizeMsg{Width: 101, Height: 24})

		s.panes[0].needy = true
		click(s, 90, 23)
		if s.queue {
			t.Error("opened although the bottom line says that Claude needs the user")
		}
		s.panes[0].needy = false

		click(s, 90, 23)
		rows := rowsOf(s)
		if top := rowWith(s, "Waiting for Claude's input box"); top != 17 || rowWith(s, "↑ first") != 18 || len(rows) != 24 {
			t.Errorf("the queue is not right above the bottom line:\n%s", strings.Join(rows, "\n"))
		}
		if claude.p.term.Height() != 16 || codex.p.term.Height() != 16 {
			t.Error("the queue covers the apps")
		}
		for i, row := range rows[:23] {
			if w := ansi.StringWidth(row); w != 101 {
				t.Errorf("row %d is %d wide", i, w)
			}
		}
		click(s, 90, 18) // not on the arrow
		s.Update(tea.MouseClickMsg{X: 1, Y: 18, Button: tea.MouseRight})
		s.Update(tea.MouseWheelMsg{X: 1, Y: 18, Button: tea.MouseWheelUp})
		s.Update(tea.MouseMotionMsg{X: 70, Y: 5, Button: tea.MouseRight})
		s.Update(tea.MouseReleaseMsg{X: 70, Y: 5, Button: tea.MouseRight})
		for range 50 {
			s.Update(tea.MouseWheelMsg{X: 5, Y: 18, Button: tea.MouseWheelDown})
		}
		if rowWith(s, "the end") != 22 {
			t.Errorf("not at the end after scrolling:\n%s", strings.Join(rowsOf(s), "\n"))
		}
		for _, size := range [][2]int{{1, 1}, {9, 3}, {20, 8}, {101, 24}} { // must not crash
			s.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			s.View()
		}
		synctest.Wait()
		if codex.keys.String() != "" || claude.keys.String() != "" {
			t.Errorf("meant for the queue, but Claude got %q and Codex got %q", claude.keys.String(), codex.keys.String())
		}

		click(s, 90, 23) // it has closed when there was no room
		s.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
		synctest.Wait()
		if !s.queue || codex.keys.String() != "x" {
			t.Errorf("typing: open %v, Codex got %q", s.queue, codex.keys.String())
		}
		s.View()
		s.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
		synctest.Wait()
		if s.queue || codex.keys.String() != "x" || codex.p.term.Height() != 23 {
			t.Errorf("esc: open %v, Codex got %q", s.queue, codex.keys.String())
		}

		// The last message leaves between a click and letting the button go.
		s.Update(tea.MouseClickMsg{X: 90, Y: 23, Button: tea.MouseLeft})
		claude.p.held.Store(false)
		s.Update(tea.MouseReleaseMsg{X: 90, Y: 23, Button: tea.MouseLeft})
		synctest.Wait()
		if codex.keys.String() != "x" {
			t.Errorf("Codex got %q from a click on the bottom line", codex.keys.String())
		}
	})
}

// Whatever the user does meanwhile, their text is never sent, and Codex never
// gets a ctrl+c with an empty box, which would stop it.
func TestSendNowWhileTyping(t *testing.T) {
	type key = tea.KeyPressMsg
	x := key{Code: 'x', Text: "x"}
	for name, side := range map[string]int{"Claude": 0, "Codex": 1} {
		start := func(t *testing.T) (*screen, *app) {
			s, claude, codex := apps(t)
			a := []*app{claude, codex}[side]
			s.switchTo(side)
			a.box = "draft"
			a.draw()
			a.p.post("hi")
			pause(3)
			return s, a
		}
		t.Run(name+", just sent", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, a := start(t)
				a.slow = 4 * time.Second // the draft is still on the screen
				a.after = func(string) { a.slow = 0 }
				s.Update(key{Code: tea.KeyEnter})
				a.p.sendNow(a.p.queued()[0])
				pause(9)
				if got := a.keys.String(); got != "\rhi\r" {
					t.Errorf("got %q", got)
				}
			})
		})
		t.Run(name+", key while the text is set aside", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, a := start(t)
				notices := make(chan tea.Msg, 100)
				a.p.notify = func(msg tea.Msg) {
					if _, ok := msg.(noticeMsg); ok {
						notices <- msg
					}
				}
				a.slow = 300 * time.Millisecond
				typed := false
				a.after = func(string) {
					if !typed {
						typed = true
						go func() { s.Update(x) }()
					}
				}
				a.p.sendNow(a.p.queued()[0])
				pause(5)
				if a.box != "x" || strings.Contains(a.keys.String(), "hi") || len(a.p.queued()) != 1 || len(notices) != 1 {
					t.Errorf("box %q, keys %q, %d left, %d notices", a.box, a.keys.String(), len(a.p.queued()), len(notices))
				}
			})
		})
		t.Run(name+", key while the message is sent", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, a := start(t)
				a.after = func(got string) {
					if got == "hi" {
						go func() { s.Update(x) }()
					}
				}
				a.p.sendNow(a.p.queued()[0])
				pause(10)
				if a.box != "hix" || strings.Contains(a.keys.String(), "\r") {
					t.Errorf("box %q, keys %q", a.box, a.keys.String())
				}
			})
		})
	}
}

func TestBoxText(t *testing.T) {
	for name, tc := range map[string]struct{ name, screen, want string }{
		"spaces first":     {"Codex", "› \x1b[4Cdraft\x1b[1;3H", "    draft"},
		"second row":       {"Claude", "❯ \r\n  draft\r\n───\x1b[1;3H", "\ndraft"},
		"empty rows first": {"Codex", "› \r\n  \r\n  draft\r\n\r\n  GPT\x1b[1;3H", "\n\ndraft"},
		"hint":             {"Codex", "› \x1b[2mAsk Codex\x1b[m\r\n\r\n  GPT\x1b[1;3H", ""},
		"faint, but text":  {"Claude", "❯ \x1b[2m[Pasted text]\x1b[m", "[Pasted text]"},
		"stars":            {"Codex", "›⠁\x1b[2mAsk\x1b[m ⠂\r\n ⠂\r\n  GPT\x1b[1;3H", ""},
		"blank screen":     {"Codex", "", ""},
	} {
		p := newPane(tc.name, nil)
		p.term.Write([]byte(clearScreen + tc.screen))
		if got := p.boxText(); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
		if empty := tc.want == "" && tc.screen != ""; p.boxEmpty() != empty {
			t.Errorf("%s: empty is %v", name, !empty)
		}
	}
}

// Claude Code's note about the stash can disappear while it draws a paste.
func TestStashNoteDisappears(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, claude, _ := apps(t)
		claude.stash = "draft"
		claude.draw()
		claude.after = func(got string) {
			if got == "hi" {
				go func() {
					time.Sleep(50 * time.Millisecond)
					claude.p.term.Write([]byte(clearScreen + "\r\n---\r\n❯ hi"))
				}()
			}
		}
		claude.p.post("hi")
		pause(10)
		if strings.Join(claude.sent, " ") != "hi" || claude.box != "draft" || claude.p.unread.Load() != 0 {
			t.Errorf("sent %q, the box has %q", claude.sent, claude.box)
		}
	})
}

func TestEqualMessages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, claude, _ := apps(t)
		claude.box, claude.stash = "draft", "stashed"
		claude.draw()
		for _, text := range []string{"a", "b", "a"} {
			claude.p.post(text)
		}
		pause(3)
		before := claude.p.queued()
		claude.p.sendNow(before[2]) // refused, because of the stash
		if got := claude.p.sendNow(before[1]); !strings.Contains(got, "on its way") {
			t.Errorf("a second one: %q", got)
		}
		pause(3)
		if !slices.Equal(claude.p.queued(), before) {
			t.Error("a refused message has changed the order")
		}
		claude.stash = ""
		claude.draw()
		claude.p.sendNow(before[2])
		pause(3)
		if !slices.Equal(claude.p.queued(), before[:2]) {
			t.Error("the wrong one of two equal messages was sent")
		}
	})
}
