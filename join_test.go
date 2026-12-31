package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	claudeID = "11111111-1111-1111-1111-111111111111"
	codexID  = "22222222-2222-2222-2222-222222222222"
)

// saved makes a folder with chats from both apps. The fake Codex answers in two
// pages, with a notification in between.
func saved(t *testing.T) (dir string, write func(id string, lines ...string)) {
	dir, _ = filepath.EvalSymlinks(t.TempDir())
	claude, bin := t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	folder := strings.Map(func(r rune) rune {
		if strings.ContainsRune("/_.", r) {
			return '-'
		}
		return r
	}, dir)
	write = func(id string, lines ...string) {
		file := filepath.Join(claude, "projects", folder, id+".jsonl")
		os.MkdirAll(filepath.Dir(file), 0o700)
		if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	script := fmt.Sprintf(`#!/bin/sh
[ "$*" = "app-server --stdio" ] || exit 1
read -r line; printf '%%s\n' '{"id":1,"result":{"userAgent":"x"}}'
read -r line
read -r line; case "$line" in *'"cwd":"%s"'*) ;; *) printf '%%s\n' '{"id":2,"error":{"message":"wrong folder"}}'; exit;; esac
printf '%%s\n' '{"method":"some/news","params":{}}'
printf '%%s\n' '{"id":2,"result":{"data":[{"id":"%s","name":"Fix the parser","preview":"x","updatedAt":100}],"nextCursor":"more"}}'
read -r line; case "$line" in *'"cursor":"more"'*) ;; *) exit 1;; esac
printf '%%s\n' '{"id":3,"result":{"data":[],"nextCursor":"last"}}'
read -r line
printf '%%s\n' '{"id":4,"result":{"data":[{"id":"33333333-3333-3333-3333-333333333333","name":null,"preview":"Say hello\n\nplease","updatedAt":50}],"nextCursor":null}}'
read -r line
`, dir, codexID)
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir, write
}

func said(dir, id, parent, kind, text string) string {
	b, _ := json.Marshal(map[string]any{"type": kind, "uuid": id, "parentUuid": parent, "cwd": dir, "message": map[string]any{"content": text}})
	return string(b)
}

func TestClaudeChats(t *testing.T) {
	dir, write := saved(t)
	write("unnamed", said(dir, "a", "", "user", "How does it work?\n\nTell me."))
	write("made", said(dir, "a", "", "user", "hi"), `{"type":"ai-title","aiTitle":"Old"}`, `{"type":"ai-title","aiTitle":"New"}`)
	write("given", said(dir, "a", "", "user", "hi"), `{"type":"custom-title","customTitle":"Mine"}`, `{"type":"ai-title","aiTitle":"Not this"}`)
	write("quoted", said(dir, "a", "", "user", `{"type":"custom-title","customTitle":"Only text"}`))
	write("empty", `{"type":"mode"}`)
	write("elsewhere", said(dir+"/other", "a", "", "user", "hi"))
	got := map[string]string{}
	chats, err := claudeChats(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range chats {
		got[c.ID] = c.Title
		if c.app != "Claude" || c.used.IsZero() || filepath.Base(c.File) != c.ID+".jsonl" {
			t.Errorf("wrong: %+v", c)
		}
	}
	want := map[string]string{"unnamed": "How does it work?", "made": "New", "given": "Mine",
		"quoted": `{"type":"custom-title","customTitle":"Only text"}`}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}

	// A chat that can't be read may have the same name as another one.
	if os.Getuid() != 0 {
		os.Chmod(chats[0].File, 0)
		if _, err := joinSession(t.TempDir(), dir, "Fix the parser"); err == nil {
			t.Error("went on although a chat can't be read")
		}
		os.Chmod(chats[0].File, 0o600)
		os.Chmod(filepath.Dir(chats[0].File), 0)
		if _, err := claudeChats(dir); err == nil {
			t.Error("went on although the folder can't be read")
		}
		os.Chmod(filepath.Dir(chats[0].File), 0o700)
	}
	if chats, err := claudeChats(dir + "/new"); len(chats) != 0 || err != nil {
		t.Errorf("without a folder: %v, %v", chats, err)
	}
}

func TestCodexChats(t *testing.T) {
	dir, _ := saved(t)
	got, err := codexChats(dir)
	want := []savedChat{{chat{ID: codexID, Title: "Fix the parser"}, "Codex", time.Unix(100, 0)},
		{chat{ID: "33333333-3333-3333-3333-333333333333", Title: "Say hello"}, "Codex", time.Unix(50, 0)}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
	if _, err := codexChats("/elsewhere"); err == nil || err.Error() != "wrong folder" {
		t.Errorf("Codex's error is %v", err)
	}
	if _, err := joinSession(t.TempDir(), "/elsewhere", "x"); err == nil || !strings.Contains(err.Error(), "wrong folder") {
		t.Errorf("went on without Codex's chats: %v", err)
	}
}

// Whatever goes wrong with Codex, duo says so in time, and leaves nothing behind.
func TestCodexFails(t *testing.T) {
	dir, _ := saved(t)
	defer func(d time.Duration) { codexTimeout = d }(codexTimeout)
	codexTimeout = time.Second
	file, _ := exec.LookPath("codex")
	pids := filepath.Join(t.TempDir(), "pid")
	const hello = "#!/bin/sh\nread -r l; echo '{\"id\":1,\"result\":{}}'\nread -r l; read -r l\n"
	for name, script := range map[string]string{
		"exits":           "#!/bin/sh\nexit 1\n",
		"no list":         hello + `echo '{"id":2,"result":{"data":null}}'; read -r l`,
		"same page again": hello + `for i in 2 3 4 5; do echo "{\"id\":$i,\"result\":{\"data\":[],\"nextCursor\":\"x\"}}"; read -r l; done`,
		"child hangs":     "#!/bin/sh\nsleep 60 & echo $! > " + pids + "\nwait\n",
		"child stays":     "#!/bin/sh\nsleep 60 & echo $! > " + pids + "\nexit 1\n",
	} {
		os.Remove(pids)
		os.WriteFile(file, []byte(script), 0o700)
		start := time.Now()
		chats, err := codexChats(dir)
		if err == nil || time.Since(start) > 4*time.Second {
			t.Errorf("%s: got %v, %v after %v", name, chats, err, time.Since(start))
		}
		if data, err := os.ReadFile(pids); err == nil {
			pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
			for end := time.Now().Add(2 * time.Second); !gone(pid) && time.Now().Before(end); {
				time.Sleep(10 * time.Millisecond)
			}
			if !gone(pid) {
				t.Errorf("%s: its child is still running", name)
			}
		}
	}
}

func TestChooseChat(t *testing.T) {
	chats := []savedChat{
		{chat{ID: "1", Title: "Fix  the parser"}, "Claude", time.Unix(1, 0)},
		{chat{ID: "2", Title: "Twice"}, "Claude", time.Unix(2, 0)},
		{chat{ID: "3", Title: "twice"}, "Codex", time.Unix(3, 0)},
		{chat{ID: "4", Title: "2"}, "Codex", time.Unix(4, 0)},
		{chat{ID: "5", Title: "bad\x1b[2Jname"}, "Codex", time.Unix(5, 0)},
	}
	for name, want := range map[string]string{" fix the PARSER ": "1", "3": "3", "2": "2"} { // an ID comes before a name
		if c, err := chooseChat(chats, name); err != nil || c.ID != want {
			t.Errorf("%q: got %q, %v", name, c.ID, err)
		}
	}
	for name, want := range map[string][2]string{ // what the error has, and has not
		"twice":  {"more than one chat", "parser"},
		"Fix":    {"no chat in this folder is named", "\x1b"},
		"parser": {"Fix the parser", "more than one"},
	} {
		_, err := chooseChat(chats, name)
		if err == nil || !strings.Contains(err.Error(), want[0]) || strings.Contains(err.Error(), want[1]) {
			t.Errorf("%q: %v", name, err)
		}
	}
	for _, name := range []string{"", "  \t"} { // like from a shell variable that is not set
		if c, err := chooseChat([]savedChat{{chat{ID: "1"}, "Codex", time.Unix(1, 0)}}, name); err == nil {
			t.Errorf("%q: opens %+v, which has no name", name, c)
		}
	}
	bracketed := []savedChat{
		{chat{ID: "1", Title: "[one]"}, "Claude", time.Unix(1, 0)},
		{chat{ID: "2", Title: "two"}, "Codex", time.Unix(2, 0)},
		{chat{ID: "3", Title: "both"}, "Codex", time.Unix(3, 0)},
		{chat{ID: "4", Title: "[both]"}, "Claude", time.Unix(4, 0)},
		{chat{ID: "5", Title: "[]"}, "Claude", time.Unix(5, 0)},
	}
	for name, want := range map[string]string{"one": "1", "[ONE]": "1", "[two]": "2", "both": "3", "[both]": "4", "[]": "5", "[": "", "[ ]": ""} {
		if c, err := chooseChat(bracketed, name); c.ID != want || (err == nil) != (want != "") {
			t.Errorf("%q: got %q, %v", name, c.ID, err)
		}
	}
	many := make([]savedChat, 30)
	for i := range many {
		many[i] = savedChat{chat{ID: fmt.Sprintf("id-%02d", i), Title: "same"}, "Codex", time.Unix(int64(i), 0)}
	}
	if _, err := chooseChat(many, "same"); !strings.Contains(err.Error(), "id-29") {
		t.Error("does not show all chats with that name")
	}
	if _, err := chooseChat(many, "x"); strings.Contains(err.Error(), "id-29") || !strings.Contains(err.Error(), "20 older") {
		t.Errorf("suggests too many: %v", err)
	}
}

// The other app can read the chat before the joined one has reported anything,
// and the pair can be opened again even if nothing else is said.
func TestJoin(t *testing.T) {
	dir, write := saved(t)
	write(claudeID, said(dir, "a", "", "user", "What is 1+1?"), said(dir, "b", "a", "assistant", "2"), `{"type":"ai-title","aiTitle":"Sums"}`)
	day := filepath.Join(os.Getenv("CODEX_HOME"), "sessions", "2027", "01", "01")
	os.MkdirAll(day, 0o700)
	os.WriteFile(filepath.Join(day, "rollout-2027-01-01T00-00-00-"+codexID+".jsonl"),
		[]byte(`{"ordinal":1,"payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"What is 2+2?"}]}}}`+"\n"), 0o600)

	for _, tc := range []struct{ name, app, said, claude, codex string }{
		{"sums", "Claude", "What is 1+1?", claudeID, ""},
		{"fix the parser", "Codex", "What is 2+2?", "", codexID},
	} {
		store := t.TempDir()
		s, err := joinSession(store, dir, tc.name)
		if err != nil {
			t.Fatal(err)
		}
		if s.Claude.ID != tc.claude || s.Codex.ID != tc.codex {
			t.Errorf("%s: joined %+v and %+v", tc.name, s.Claude, s.Codex)
		}
		if m := s.messages(tc.app); len(m) == 0 || m[0].text != tc.said {
			t.Errorf("%s: the other app reads %+v", tc.name, m)
		}
		if all, _ := loadSessions(store, dir); len(all) != 0 {
			t.Errorf("%s: saved before the apps have started", tc.name)
		}
		claude, codex := newPane("Claude", nil), newPane("Codex", nil)
		codex.pty = os.Stdin // counts as started
		handle(note{From: "claude"}, claude, codex, s)
		if all, _ := loadSessions(store, dir); len(all) != 1 || all[0].Claude.ID != tc.claude || all[0].Codex.ID != tc.codex {
			t.Errorf("%s: --continue finds %+v", tc.name, all)
		}
	}
}

// Codex shows the ID of a chat without a name, just like that of an empty chat.
func TestJoinCodexWithoutName(t *testing.T) {
	const other = "44444444-4444-4444-4444-444444444444"
	t.Setenv("CODEX_HOME", t.TempDir())
	day := filepath.Join(os.Getenv("CODEX_HOME"), "sessions", "2027", "01", "01")
	os.MkdirAll(day, 0o700)
	os.WriteFile(filepath.Join(day, "rollout-2027-01-01T00-00-00-"+codexID+".jsonl"),
		[]byte(`{"ordinal":1,"payload":{"type":"item_completed","item":{"type":"UserMessage","content":"hi"}}}`+"\n"), 0o600)
	s := newSession(t.TempDir(), "/p")
	s.Codex = chat{ID: codexID, Title: "hi"}
	s.codexTitle("Ready | " + codexID[:23] + "... | " + codexID)
	if len(s.messages("Codex")) != 1 {
		t.Error("the messages are gone")
	}
	s.codexTitle("Ready | " + other[:23] + "... | " + other) // after /new
	if len(s.messages("Codex")) != 0 {
		t.Error("still shows the messages of the chat before")
	}
}

func TestJoinOpenChat(t *testing.T) {
	dir, write := saved(t)
	write(claudeID, said(dir, "a", "", "user", "hi"), `{"type":"ai-title","aiTitle":"Sums"}`)
	refused := func(name string) bool {
		t.Helper()
		_, err := joinSession(t.TempDir(), dir, name)
		if err != nil && !strings.Contains(err.Error(), "still open") {
			t.Fatal(err)
		}
		return err != nil
	}
	fails := func(name string) bool {
		_, err := joinSession(t.TempDir(), dir, name)
		return err != nil && strings.Contains(err.Error(), "could not check")
	}

	locks := filepath.Join(os.Getenv("CODEX_HOME"), "thread-writer-locks")
	os.MkdirAll(locks, 0o700)
	lock, err := os.Create(filepath.Join(locks, codexID+".lock"))
	if err != nil {
		t.Fatal(err)
	}
	if refused("Fix the parser") {
		t.Error("Codex: refused because of a file that nobody has locked")
	}
	syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)
	if !refused("Fix the parser") {
		t.Error("Codex: opened a chat that is still open")
	}
	lock.Close()
	if os.Getuid() != 0 {
		os.Chmod(lock.Name(), 0)
		if !fails("Fix the parser") {
			t.Error("Codex: went on without being able to check")
		}
	}

	running := exec.Command("sleep", "30")
	running.Args[0] = "claude"
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	sessions := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "sessions")
	os.MkdirAll(sessions, 0o700)
	record := filepath.Join(sessions, strconv.Itoa(running.Process.Pid)+".json")
	setRecord := func(start string) {
		os.WriteFile(record, fmt.Appendf(nil, `{"pid":%d,"sessionId":"%s","procStart":"%s"}`, running.Process.Pid, claudeID, start), 0o600)
	}
	ps := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(running.Process.Pid))
	ps.Env = append(os.Environ(), "LC_ALL=C", "TZ=UTC")
	began, _ := ps.Output()
	for start, want := range map[string]bool{
		"":                               true, // an older record
		strings.TrimSpace(string(began)): true,
		"Thu Dec 31 18:38:05 2020":       false, // the number belongs to another process now
	} {
		if setRecord(start); refused("Sums") != want {
			t.Errorf("Claude, started %q: refused is %v", start, !want)
		}
	}
	os.WriteFile(record, []byte("{"), 0o600)
	if !fails("Sums") {
		t.Error("Claude: went on without being able to check")
	}
	setRecord("")
	running.Process.Kill()
	running.Wait()
	if refused("Sums") {
		t.Error("Claude: refused although it has exited")
	}
}
