package main

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"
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

// A message must wait while the user is typing, then go in as a paste, then be
// sent with Enter.
func TestDeliver(t *testing.T) {
	p := newPane("Claude", nil)
	p.term.Write([]byte("\x1b[?2004h❯ draft"))
	keys := make(chan string, 10)
	go func() {
		buf := make([]byte, 1024)
		for {
			n, err := p.term.Read(buf)
			if err != nil {
				return
			}
			keys <- string(buf[:n])
		}
	}()
	go p.deliver()
	defer close(p.done)
	p.inbox <- "[From Codex] hi"

	select {
	case k := <-keys:
		t.Fatalf("typed %q into the user's draft", k)
	case <-time.After(300 * time.Millisecond):
	}

	p.term.Write([]byte("\r\x1b[K❯ "))
	got := ""
	for !strings.Contains(got, "\x1b[201~") {
		got += <-keys
	}
	if got != "\x1b[200~[From Codex] hi\x1b[201~" {
		t.Fatalf("pasted %q", got)
	}
	p.term.Write([]byte("[From Codex] hi"))
	if k := <-keys; k != "\r" {
		t.Fatalf("pressed %q, want Enter", k)
	}
	p.term.Write([]byte("\r\x1b[K❯ "))
}

func TestClean(t *testing.T) {
	if got := clean(" a\x1b[201~\r\x03b\nc\u009b\n"); got != "a[201~b\nc" {
		t.Errorf("got %q", got)
	}
}

func TestMCP(t *testing.T) {
	var sent []string
	ask := func(line string) string {
		b, _ := json.Marshal(answerMCP("claude", []byte(line), func(s string) (string, error) {
			sent = append(sent, s)
			return "Sent.", nil
		}))
		return string(b)
	}
	if got := ask(`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`); !strings.Contains(got, `"2025-06-18"`) || !strings.Contains(got, "message_codex") {
		t.Errorf("initialize: %s", got)
	}
	if got := ask(`{"jsonrpc":"2.0","method":"notifications/initialized"}`); got != "null" {
		t.Errorf("notification was answered: %s", got)
	}
	if got := ask(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`); !strings.Contains(got, `"name":"message_codex"`) {
		t.Errorf("tools/list: %s", got)
	}
	if got := ask(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"message_codex","arguments":{"message":"hi"}}}`); !strings.Contains(got, `"isError":false`) {
		t.Errorf("tools/call: %s", got)
	}
	if got := ask(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"message_codex","arguments":{}}}`); !strings.Contains(got, `"isError":true`) {
		t.Errorf("empty message was accepted: %s", got)
	}
	if strings.Join(sent, "|") != "|hi" { // the first one is the hello
		t.Errorf("sent %q", sent)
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
