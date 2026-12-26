package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// show writes a chat as "user text | app text", with the user's in capitals.
func show(chat []message) string {
	var all []string
	for _, m := range chat {
		if m.user {
			m.text = strings.ToUpper(m.text)
		}
		all = append(all, m.text)
	}
	return strings.Join(all, " | ")
}

func TestClaudeMessages(t *testing.T) {
	file := filepath.Join(t.TempDir(), "1.jsonl")
	read := func(lines ...string) string {
		os.WriteFile(file, []byte(strings.Join(lines, "\n")), 0o600)
		return show(claudeMessages(file))
	}
	lines := []string{
		`{"type":"mode","mode":"auto"}`,
		`{"type":"user","uuid":"1","parentUuid":null,"message":{"role":"user","content":"fix it"}}`,
		`{"type":"attachment","uuid":"2","parentUuid":"1"}`,
		`{"type":"assistant","uuid":"3","parentUuid":"2","message":{"content":[{"type":"thinking","thinking":"hm"}]}}`,
		`{"type":"assistant","uuid":"4","parentUuid":"3","message":{"content":[{"type":"text","text":"looking"},{"type":"tool_use","input":{"text":"x"}}]}}`,
		`{"type":"user","uuid":"5","parentUuid":"4","message":{"content":[{"type":"tool_result","content":[{"type":"text","text":"output"}]}]}}`,
		`{"type":"user","uuid":"6","parentUuid":"5","isMeta":true,"message":{"content":"hidden"}}`,
		`{"type":"assistant","uuid":"7","parentUuid":"6","message":{"content":[{"type":"text","text":"fixed"}]}}`,
		`{"type":"assistant","uuid":"a","parentUuid":"4","isSidechain":true,"message":{"content":[{"type":"text","text":"a subagent"}]}}`,
	}
	if got, want := read(lines...), "FIX IT | looking | fixed"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	lines = append(lines,
		`{"type":"user","uuid":"8","parentUuid":"7","message":{"content":"undone"}}`,
		`{"type":"assistant","uuid":"9","parentUuid":"8","message":{"content":[{"type":"text","text":"undone too"}]}}`,
		`{"type":"user","uuid":"10","parentUuid":"7","message":{"content":[{"type":"text","text":"instead"},{"type":"image"}]}}`,
	)
	if got, want := read(lines...), "FIX IT | looking | fixed | INSTEAD"; got != want {
		t.Errorf("after an undo: got %q, want %q", got, want)
	}
	lines = append(lines,
		`{"type":"system","uuid":"11","parentUuid":null,"logicalParentUuid":"10"}`,
		`{"type":"user","uuid":"12","parentUuid":"11","isCompactSummary":true,"message":{"content":"summary"}}`,
		`{"type":"assistant","uuid":"13","parentUuid":"12","message":{"content":[{"type":"text","text":"done"}]}}`,
		`{"type":"assistant","uuid":"14","parentUuid":"13","mess`, // being written
	)
	if got, want := read(lines...), "FIX IT | looking | fixed | INSTEAD | done"; got != want {
		t.Errorf("after compacting: got %q, want %q", got, want)
	}
	if got := read(`{"type":"user","uuid":"1","parentUuid":"2","message":{"content":"a"}}`, `{"type":"user","uuid":"2","parentUuid":"1","message":{"content":"b"}}`); got != "A | B" {
		t.Errorf("in a circle: got %q", got)
	}
	if got := read("something else"); got != "" {
		t.Errorf("unknown format: got %q", got)
	}
}

// codexChat saves the messages like Codex does. "?" marks the user's. The
// messages get the numbers from first on.
func codexChat(t *testing.T, name string, first int, base string, texts ...string) {
	t.Helper()
	lines := []string{fmt.Sprintf(`{"ordinal":%d,"type":"session_meta","payload":{"id":"x"%s}}`, first, base)}
	for _, text := range texts {
		first++
		kind, part := "AgentMessage", "Text"
		if strings.HasSuffix(text, "?") {
			kind, part = "UserMessage", "text"
		}
		lines = append(lines,
			`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hidden"}]}}`,
			`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"Reasoning","content":[]}}}`,
			fmt.Sprintf(`{"ordinal":%d,"type":"event_msg","payload":{"type":"item_completed","item":{"type":%q,"content":[{"type":%q,"text":%q}]}}}`, first, kind, part, text))
	}
	dir := filepath.Join(os.Getenv("CODEX_HOME"), "sessions", "2026", "12", "25")
	os.MkdirAll(dir, 0o700)
	if err := os.WriteFile(filepath.Join(dir, "rollout-2026-12-25T"+name+".jsonl"), []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCodexMessages(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	base := func(id string, end int) string {
		return fmt.Sprintf(`,"history_base":{"thread_id":%q,"end_ordinal_exclusive":%d}`, id, end)
	}
	codexChat(t, "10-00-00-"+idA, 0, "", "one?", "1", "two?", "2")
	if got, want := show(codexMessages(idA)), "ONE? | 1 | TWO? | 2"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	codexChat(t, "10-00-05-"+idA+"_"+idC, 3, base(idA, 3), "three?", "3", "four?", "4")
	codexChat(t, "10-00-09-"+idA+"_"+idD, 6, base(idC, 6), "five?", "5")
	if got, want := show(codexMessages(idA)), "ONE? | 1 | THREE? | 3 | FIVE? | 5"; got != want {
		t.Errorf("after two undos: got %q, want %q", got, want)
	}
	codexChat(t, "10-00-20-"+idB, 8, base(idD, 8), "fork?", "6")
	if got, want := show(codexMessages(idB)), "ONE? | 1 | THREE? | 3 | FIVE? | FORK? | 6"; got != want {
		t.Errorf("a fork: got %q, want %q", got, want)
	}
	codexChat(t, "10-00-30-"+idB+"_"+idE, 2, base(idC, 2), "seven?")
	if got, want := show(codexMessages(idB)), "ONE? | SEVEN?"; got != want {
		t.Errorf("far back: got %q, want %q", got, want)
	}
	if got := codexMessages("0000"); got != nil {
		t.Errorf("unknown chat: got %q", show(got))
	}
}

func TestRead(t *testing.T) {
	p := newPane("Codex", nil)
	p.term.Write([]byte("on the screen"))
	if got := p.read(nil, 0); !strings.HasSuffix(got, "on the screen") || strings.Contains(got, "Messages") {
		t.Errorf("without a chat: %q", got)
	}

	long := strings.Repeat("ü", pageSize) + "end"
	chat := []message{{user: true, text: "first"}, {text: long}, {user: true, text: "short"}, {text: "last"}}
	got := p.read(chat, 0)
	if !strings.Contains(got, "before=3.\n\n[3] User: short\n\n[4] Codex: last\n\n---") || !strings.HasSuffix(got, "on the screen") {
		t.Errorf("latest: %q", got)
	}
	got = p.read(chat, 3)
	if !strings.HasSuffix(got, "before=2.\n\n[2] Codex: "+long) {
		t.Errorf("a long answer is not complete: %d bytes", len(got))
	}
	if got = p.read(chat, 2); got != "Messages in Codex's chat with the user: 4.\n\n[1] User: first" {
		t.Errorf("the start: %q", got)
	}
	if got = p.read(chat, 1); strings.Contains(got, "[") {
		t.Errorf("before the start: %q", got)
	}
	if got = p.read([]message{{text: strings.Repeat("ü", 3*messageSize)}}, 0); len(got) > 2*messageSize+500 || !strings.Contains(got, "too long") {
		t.Errorf("a huge message was not cut: %d bytes", len(got))
	}
}

// Only the chat that is open may be read, not the last one that had messages.
func TestOpenChat(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	codexChat(t, "10-00-00-"+idA, 0, "", "codex?")
	file := filepath.Join(t.TempDir(), "1.jsonl")
	os.WriteFile(file, []byte(`{"type":"user","uuid":"1","message":{"content":"claude?"}}`), 0o600)

	s := newSession(t.TempDir(), "/p")
	expect := func(when, claude, codex string) {
		t.Helper()
		if a, b := show(s.messages("Claude")), show(s.messages("Codex")); a != claude || b != codex {
			t.Errorf("%s: got %q and %q", when, a, b)
		}
	}
	expect("at the start", "", "")
	s.claudeChat(chat{ID: "1", File: file})
	s.codexTitle("Ready | " + idA[:29] + "... | Fix the bug")
	expect("both have a chat", "CLAUDE?", "CODEX?")
	s.claudeChat(chat{File: file + ".new"})
	s.codexTitle("Ready | " + idB[:29] + "... | " + idB)
	expect("after /clear and /new", "", "")
	if s.Claude.ID != "1" || s.Codex.ID != idA {
		t.Errorf("an empty chat replaced the saved ones: %+v, %+v", s.Claude, s.Codex)
	}
	s.claudeChat(chat{ID: "1", File: file})
	s.codexTitle("Ready | " + idA[:29] + "... | Fix the bug")
	expect("back again with /resume", "CLAUDE?", "CODEX?")
}
