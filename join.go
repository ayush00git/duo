package main

// How "duo --join" finds a chat that was started outside duo.
//
// Claude Code keeps a file for each chat in a folder named after the directory.
// Codex lists its chats itself, through "codex app-server".

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// savedChat is a chat that one of the apps has saved.
type savedChat struct {
	chat
	app  string // Claude or Codex
	used time.Time
}

// savedChats returns the chats of both apps in a directory, last used first. It
// fails if any can't be read, or duo could not tell if a name is the only one.
func savedChats(dir string) ([]savedChat, error) {
	claude, err := claudeChats(dir)
	if err != nil {
		return nil, fmt.Errorf("could not read the chats of Claude: %w", err)
	}
	codex, err := codexChats(dir)
	if err != nil {
		return nil, fmt.Errorf("could not get the chats from Codex: %w", err)
	}
	chats := append(claude, codex...)
	if len(chats) == 0 {
		return nil, errors.New("no chat to join in this folder")
	}
	slices.SortStableFunc(chats, func(a, b savedChat) int { return b.used.Compare(a.used) })
	return chats, nil
}

// joinSession returns a new session with the chat of that name on its side.
func joinSession(store, dir, name string) (*session, error) {
	chats, err := savedChats(dir)
	if err != nil {
		return nil, err
	}
	c, err := chooseChat(chats, name)
	if err != nil {
		return nil, err
	}
	open, err := c.open()
	if err != nil {
		return nil, fmt.Errorf("could not check if the chat is still open in %s: %w", c.app, err)
	}
	if open {
		return nil, fmt.Errorf("%q is still open in %s. Close it there first, then join it", title(c.Title), c.app)
	}
	s := newSession(store, dir)
	if c.app == "Claude" {
		s.Claude, s.open = c.chat, c.File
	} else {
		s.Codex = c.chat
	}
	return s, nil
}

// chooseChat finds the chat with that ID or name. It never guesses: the error
// lists the chats to choose from.
func chooseChat(chats []savedChat, name string) (savedChat, error) {
	name = title(name)
	var found, similar []savedChat
	for _, c := range chats {
		if c.ID == name {
			return c, nil
		}
		if name != "" && strings.EqualFold(title(c.Title), name) {
			found = append(found, c)
		}
		if bare := noBrackets(name); bare != "" && strings.EqualFold(noBrackets(title(c.Title)), bare) {
			similar = append(similar, c)
		}
	}
	if len(found) == 0 {
		found = similar
	}
	switch len(found) {
	case 0:
		const most = 10
		text := fmt.Sprintf("no chat in this folder is named %q. There are:\n\n%s", name, listChats(chats[:min(len(chats), most)]))
		if len(chats) > most {
			text += fmt.Sprintf("\n\nand %d older ones, see duo --join", len(chats)-most)
		}
		return savedChat{}, errors.New(text)
	case 1:
		return found[0], nil
	}
	return savedChat{}, fmt.Errorf("more than one chat is named %q. Join one by its ID:\n\n%s", name, listChats(found))
}

// noBrackets makes "[name]" the same as "name".
func noBrackets(s string) string {
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		return strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

func listChats(chats []savedChat) string {
	var list []string
	for _, c := range chats {
		list = append(list, fmt.Sprintf("  %s\n  %s, %s, %s", cmp.Or(title(c.Title), "(no name)"), c.app, ago(time.Since(c.used)), c.ID))
	}
	return strings.Join(list, "\n\n")
}

// title puts a chat's name on one line, without control characters.
func title(s string) string { return strings.Join(strings.Fields(clean(s)), " ") }

func claudeHome() string {
	if home := os.Getenv("CLAUDE_CONFIG_DIR"); home != "" {
		return home
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude")
}

// claudeChats returns the chats of Claude Code in a directory.
func claudeChats(dir string) ([]savedChat, error) {
	name := strings.Map(func(r rune) rune {
		if r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsNumber(r)) {
			return r
		}
		return '-'
	}, dir)
	projects := filepath.Join(claudeHome(), "projects")
	folders := []string{name}
	if len(name) > 200 { // Claude Code cuts long names and adds a hash
		all, err := readDir(projects)
		if err != nil {
			return nil, err
		}
		folders = nil
		for _, f := range all {
			if strings.HasPrefix(f.Name(), name[:200]+"-") {
				folders = append(folders, f.Name())
			}
		}
	}
	var chats []savedChat
	for _, folder := range folders {
		files, err := readDir(filepath.Join(projects, folder))
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if f.IsDir() || filepath.Ext(f.Name()) != ".jsonl" {
				continue
			}
			c, ok, err := claudeChat(filepath.Join(projects, folder, f.Name()), dir)
			if err != nil && !errors.Is(err, os.ErrNotExist) { // it can be deleted meanwhile
				return nil, err
			}
			if ok {
				chats = append(chats, c)
			}
		}
	}
	return chats, nil
}

// readDir counts a directory that does not exist as empty.
func readDir(dir string) ([]os.DirEntry, error) {
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return files, err
}

// claudeChat reads what a chat is called: the name that the user gave it, else
// the one from Claude Code, else how it begins. It is not ok without messages,
// or if it belongs to another directory, since "/a-b" and "/a/b" share a folder.
func claudeChat(file, dir string) (c savedChat, ok bool, err error) {
	info, err := os.Stat(file)
	if err != nil {
		return c, false, err
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return c, false, err
	}
	given, made, cwd := "", "", ""
	for line := range bytes.Lines(data) {
		// The files can be large, so only read the few lines that matter.
		isTitle := len(line) < 10_000 && bytes.Contains(line, []byte(`-title"`))
		if !isTitle && (cwd != "" || !bytes.Contains(line, []byte(`"cwd"`))) {
			continue
		}
		var e struct{ Type, CustomTitle, AITitle, CWD string }
		json.Unmarshal(line, &e)
		switch e.Type {
		case "custom-title":
			given = e.CustomTitle
		case "ai-title":
			made = e.AITitle
		}
		cwd = cmp.Or(cwd, e.CWD)
	}
	if real, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = real
	}
	if cwd != dir {
		return c, false, nil
	}
	c = savedChat{app: "Claude", used: info.ModTime()}
	c.ID, c.File = strings.TrimSuffix(filepath.Base(file), ".jsonl"), file
	if c.Title = cmp.Or(given, made); c.Title == "" {
		messages := claudeMessages(file)
		if len(messages) == 0 {
			return c, false, nil
		}
		c.Title = summary(messages[0].text)
	}
	return c, true, nil
}

var codexTimeout = 15 * time.Second

// codexChats asks Codex for its chats in a directory. This only reads: it opens
// none of them.
func codexChats(dir string) ([]savedChat, error) {
	ctx, cancel := context.WithTimeout(context.Background(), codexTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "codex", "app-server", "--stdio")
	// Codex can be a script that starts the real one, so stop them both.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stop := func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.Cancel = stop
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	defer context.AfterFunc(ctx, func() { out.Close() })()
	defer func() {
		in.Close() // asks it to exit
		late := time.AfterFunc(2*time.Second, cancel)
		defer late.Stop()
		cmd.Wait()
		stop() // what it has left behind
	}()

	type object = map[string]any
	send, lines := json.NewEncoder(in), bufio.NewReader(out)
	id := 0
	ask := func(method string, params object, result any) error {
		id++
		if err := send.Encode(object{"id": id, "method": method, "params": params}); err != nil {
			return err
		}
		for {
			line, err := lines.ReadBytes('\n')
			if err != nil {
				return cmp.Or(ctx.Err(), errors.New("it stopped without an answer"))
			}
			var answer struct {
				ID     int
				Result json.RawMessage
				Error  *struct{ Message string }
			}
			if json.Unmarshal(line, &answer) != nil || answer.ID != id || answer.Result == nil && answer.Error == nil {
				continue // news that nobody asked for
			}
			if answer.Error != nil {
				return errors.New(answer.Error.Message)
			}
			return json.Unmarshal(answer.Result, result)
		}
	}

	if err := ask("initialize", object{"clientInfo": object{"name": "duo", "title": "duo", "version": "1"}}, &struct{}{}); err != nil {
		return nil, err
	}
	if err := send.Encode(object{"method": "initialized"}); err != nil {
		return nil, err
	}
	var chats []savedChat
	seen := map[string]bool{}
	params := object{"cwd": dir, "archived": false, "currentAccountOnly": true, "limit": 100}
	for {
		var page struct {
			Data *[]struct {
				ID, Name, Preview string
				UpdatedAt         int64
			}
			NextCursor string
		}
		if err := ask("thread/list", params, &page); err != nil {
			return nil, err
		}
		if page.Data == nil || seen[page.NextCursor] {
			return nil, errors.New("its list of chats makes no sense")
		}
		for _, t := range *page.Data {
			chats = append(chats, savedChat{chat{ID: t.ID, Title: cmp.Or(t.Name, summary(t.Preview))}, "Codex", time.Unix(t.UpdatedAt, 0)})
		}
		if page.NextCursor == "" {
			return chats, nil
		}
		seen[page.NextCursor] = true
		params["cursor"] = page.NextCursor
	}
}

// open reports whether the chat is open in an app that is still running. It
// fails if that can't be found out.
func (c savedChat) open() (bool, error) {
	if c.app == "Codex" {
		// Codex holds a lock on this file as long as it can write to the chat.
		f, err := os.Open(filepath.Join(codexHome(), "thread-writer-locks", c.ID+".lock"))
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		} else if err != nil {
			return false, err
		}
		defer f.Close() // also lets go of the lock
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return true, nil
		}
		return false, err
	}
	// Claude Code has a file for each one that is running, but leaves it behind
	// after a crash.
	sessions := filepath.Join(claudeHome(), "sessions")
	files, err := readDir(sessions)
	if err != nil {
		return false, err
	}
	for _, f := range files {
		if filepath.Ext(f.Name()) != ".json" {
			continue
		}
		var record struct {
			PID                  int
			SessionID, ProcStart string
		}
		data, err := os.ReadFile(filepath.Join(sessions, f.Name()))
		if errors.Is(err, os.ErrNotExist) {
			continue // has just exited
		}
		if err == nil {
			err = json.Unmarshal(data, &record)
		}
		if err != nil {
			if pid, _ := strconv.Atoi(strings.TrimSuffix(f.Name(), ".json")); gone(pid) {
				continue
			}
			return false, err
		}
		if record.SessionID != c.ID || gone(record.PID) {
			continue
		}
		if running, err := sameProcess(record.PID, record.ProcStart); running || err != nil {
			return running, err
		}
	}
	return false, nil
}

func gone(pid int) bool { return pid <= 0 || errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }

// sameProcess reports whether the process is still the Claude Code that started
// then, and not another one that got its number later.
func sameProcess(pid int, start string) (bool, error) {
	column := "lstart="
	want, err := time.Parse(time.ANSIC, start)
	if err != nil {
		column = "command=" // an older record, so its name has to do
	}
	cmd := exec.Command("ps", "-o", column, "-p", strconv.Itoa(pid))
	cmd.Env = append(os.Environ(), "LC_ALL=C", "TZ=UTC") // as Claude Code writes it
	out, err := cmd.Output()
	if gone(pid) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("ps: %w", err)
	}
	if column == "command=" {
		return strings.Contains(string(out), "claude"), nil
	}
	got, err := time.Parse(time.ANSIC, strings.TrimSpace(string(out)))
	return got.Equal(want), err
}
