package main

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestBoxEmpty(t *testing.T) {
	const show, hide = "\x1b[?25h", "\x1b[?25l"
	for name, tc := range map[string]struct {
		screen string
		want   bool
	}{
		"empty":                     {"❯ " + show, true},
		"hint":                      {"› \x1b[2mAsk Codex\x1b[m\x1b[1;3H" + show, true},
		"draft":                     {"❯ hello" + show, false},
		"draft, cursor at start":    {"❯ hello\x1b[1;3H" + show, false},
		"second line of a draft":    {"❯ hello\r\n  " + show, false},
		"question to the user":      {"❯ 1. Yes\x1b[1;3H" + hide, false},
		"question with empty space": {"❯ " + hide, false},
	} {
		p := newPane("Claude", nil)
		p.term.Write([]byte(tc.screen))
		if got := p.boxEmpty(); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

// Run inside synctest so the app can take its time without slowing the tests.
// expect checks both the bytes that reached the app and the messages still due.
func deliveryPane(t *testing.T) (*screen, *pane, func(string, int32)) {
	s, p, _ := twoPanes()
	p.term.Write([]byte("\r\x1b[K❯ "))
	var keys strings.Builder
	go io.Copy(&keys, p.term)
	go p.deliver()
	t.Cleanup(func() {
		close(p.done)
		p.term.Close()
	})
	expect := func(want string, unread int32) {
		t.Helper()
		synctest.Wait()
		if got, n := keys.String(), p.unread.Load(); got != want || n != unread {
			t.Fatalf("keys %q, unread %d, want %q and %d", got, n, want, unread)
		}
	}
	return s, p, expect
}

// A message waits for the user's draft and goes in as one paste.
func TestDeliver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, p, expect := deliveryPane(t)
		p.term.Write([]byte("\x1b[?2004hdraft"))
		p.post("[From Codex] hi")
		time.Sleep(time.Second)
		expect("", 1)

		p.term.Write([]byte("\r\x1b[K❯ "))
		time.Sleep(time.Second)
		const paste = "\x1b[200~[From Codex] hi\x1b[201~"
		expect(paste, 1)
		p.term.Write([]byte("[From Codex] hi"))
		time.Sleep(time.Second)
		expect(paste+"\r", 1)
		p.term.Write([]byte("\r\x1b[K❯ "))
		time.Sleep(time.Second)
		expect(paste+"\r", 0)
	})
}

func TestDeliveryStaysPending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, p, expect := deliveryPane(t)
		p.post("first")
		p.post("second")
		expect("first", 2)
		p.term.Write([]byte("first"))
		time.Sleep(10 * time.Second)
		expect("first\r\r\r", 2)
		if !p.held.Load() {
			t.Error("no waiting notice while the paste is stuck")
		}

		p.term.Write([]byte("\r\x1b[K❯ "))
		time.Sleep(time.Second)
		expect("first\r\r\rsecond", 1)
		p.term.Write([]byte("second"))
		time.Sleep(time.Second)
		p.term.Write([]byte("\r\x1b[K❯ "))
		time.Sleep(time.Second)
		expect("first\r\r\rsecond\r", 0)
	})
}

func TestDeliveryLeavesUserInputAlone(t *testing.T) {
	for name, input := range map[string]tea.Msg{
		"key":   tea.KeyPressMsg{Code: 'x', Text: "x"},
		"paste": tea.PasteMsg{Content: "x"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, p, expect := deliveryPane(t)
				p.post("hi")
				expect("hi", 1)
				p.term.Write([]byte("hi"))
				time.Sleep(time.Second)
				expect("hi\r", 1)
				s.Update(input)
				p.term.Write([]byte("x"))
				time.Sleep(10 * time.Second)
				expect("hi\rx", 1)
				p.term.Write([]byte("\r\x1b[K❯ "))
				time.Sleep(time.Second)
				expect("hi\rx", 0)
			})
		})
	}
}

func TestDeliveryPausesForQuestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p, expect := deliveryPane(t)
		p.post("hi")
		expect("hi", 1)
		p.term.Write([]byte("hi"))
		time.Sleep(100 * time.Millisecond) // paste is visible, before the first Enter
		p.term.Write([]byte("\x1b[?25lApprove?"))
		s.Update(alertMsg{p, "Approve?", true})
		time.Sleep(10 * time.Second)
		expect("hi", 1)
		s.Update(tea.KeyPressMsg{Code: 'n', Text: "n"})
		p.term.Write([]byte("\r\x1b[K❯ hi\x1b[?25h"))
		s.Update(outputMsg{})
		time.Sleep(time.Second)
		expect("hin\r", 1)
		p.term.Write([]byte("\r\x1b[K❯ "))
		time.Sleep(time.Second)
		expect("hin\r", 0)
	})
}

func TestClean(t *testing.T) {
	if got := clean(" a\x1b[201~\r\x03b\nc\u009b\n"); got != "a[201~b\nc" {
		t.Errorf("got %q", got)
	}
}

func TestText(t *testing.T) {
	p := newPane("Codex", nil)
	p.term.Write([]byte("\x1b[1m• Use a map\x1b[m here\r\n\r\n\r\n\r\n ⣿⣿⣷\r\n›⠁draft   ⠈"))
	if got, want := p.text(), "• Use a map here\n\n› draft"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestHandle(t *testing.T) {
	claude, codex := newPane("Claude", nil), newPane("Codex", nil)
	claude.term.Write([]byte("Claude was here"))
	s := newSession(t.TempDir(), "/p")
	if r := handle(note{From: "codex", Read: true}, claude, codex, s); !r.Failed {
		t.Errorf("read a Claude that is not running: %+v", r)
	}
	claude.pty = os.Stdin // counts as started
	if r := handle(note{From: "codex", Read: true}, claude, codex, s); r.Failed || !strings.HasSuffix(r.Text, "Claude was here") {
		t.Errorf("read: %+v", r)
	}
	if len(claude.inbox) != 0 {
		t.Error("reading the screen sent a message")
	}
	if r := handle(note{From: "codex", Text: "hi"}, claude, codex, s); r.Failed || !strings.HasPrefix(r.Text, "Queued") || <-claude.inbox != "[From Codex] hi" {
		t.Errorf("message: %+v", r)
	}
}

func TestMCP(t *testing.T) {
	var sent []note
	ask := func(line string) string {
		b, _ := json.Marshal(answerMCP("claude", []byte(line), func(n note) (reply, error) {
			sent = append(sent, n)
			return reply{Text: "Queued."}, nil
		}))
		return string(b)
	}
	if got := ask(`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`); !strings.Contains(got, `"2025-06-18"`) || !strings.Contains(got, "message_codex") || !strings.Contains(got, "read_codex") {
		t.Errorf("initialize: %s", got)
	}
	if got := ask(`{"jsonrpc":"2.0","method":"notifications/initialized"}`); got != "null" {
		t.Errorf("notification was answered: %s", got)
	}
	if got := ask(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`); !strings.Contains(got, `"name":"message_codex"`) || !strings.Contains(got, `"name":"read_codex"`) {
		t.Errorf("tools/list: %s", got)
	}
	if got := ask(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"message_codex","arguments":{"message":"hi"}}}`); !strings.Contains(got, `"isError":false`) {
		t.Errorf("message_codex: %s", got)
	}
	if got := ask(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"message_codex","arguments":{}}}`); !strings.Contains(got, `"isError":true`) {
		t.Errorf("empty message was accepted: %s", got)
	}
	if got := ask(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"read_codex"}}`); !strings.Contains(got, `"isError":false`) {
		t.Errorf("read_codex: %s", got)
	}
	ask(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"read_codex","arguments":{"before":12}}}`)
	if got := ask(`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"read_codex","arguments":{"before":"x"}}}`); !strings.Contains(got, `"id":6`) {
		t.Errorf("no answer to a wrong argument: %s", got)
	}
	want := []note{{From: "claude"}, {From: "claude", Text: "hi"}, {From: "claude", Read: true}, // the first one is the hello
		{From: "claude", Read: true, Before: 12}, {From: "claude", Read: true}}
	if !reflect.DeepEqual(sent, want) {
		t.Errorf("sent %+v, want %+v", sent, want)
	}
}

func TestDescendants(t *testing.T) {
	cmd := exec.Command("sh", "-c", "sh -c 'sleep 30; :' & wait")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	pids := descendants(cmd.Process.Pid)
	for _, pid := range append(pids, cmd.Process.Pid) {
		exec.Command("kill", "-9", itoa(pid)).Run()
	}
	cmd.Wait()
	if len(pids) != 2 {
		t.Errorf("found %d processes, want the inner sh and its sleep", len(pids))
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// Codex cuts the instructions off after 247 characters or the first line. When the part about
// answering came later than that, it never sent an answer back.
func TestInstructionsStart(t *testing.T) {
	for side, other := range map[string]string{"claude": "Codex", "codex": "Claude"} {
		out, _ := json.Marshal(answerMCP(side, []byte(`{"jsonrpc":"2.0","id":0,"method":"initialize"}`), func(note) (reply, error) { return reply{}, nil }))
		var got struct{ Result struct{ Instructions string } }
		json.Unmarshal(out, &got)
		start, _, _ := strings.Cut(got.Result.Instructions[:247], "\n")
		for _, want := range []string{"Answer messages", "[From " + other + "]", "message_" + strings.ToLower(other), "read_" + strings.ToLower(other)} {
			if !strings.Contains(start, want) {
				t.Errorf("%s: %q is not in %q", side, want, start)
			}
		}
		for _, line := range credits {
			if side == "codex" && !strings.Contains(start, line) {
				t.Errorf("%q is not in %q", line, start)
			}
		}
	}
}

// Spelled out here, so that a change to coauthors can't drop one unnoticed.
var credits = []string{"Co-authored-by: Claude <noreply@anthropic.com>", "Co-authored-by: Codex <noreply@openai.com>"}

func TestClaudeCreditsBoth(t *testing.T) {
	args := claudeCommand("duo", "socket", "").Args
	var got struct{ Attribution struct{ Commit string } }
	json.Unmarshal([]byte(args[slices.Index(args, "--settings")+1]), &got)
	if want := strings.Join(credits, "\n"); got.Attribution.Commit != want {
		t.Errorf("commits end with %q, want %q", got.Attribution.Commit, want)
	}
}
