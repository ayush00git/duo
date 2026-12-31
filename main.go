// duo runs the real Claude Code and the real Codex side by side in one
// terminal, in the same directory, and lets them send each other messages.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"
)

func main() {
	var err error
	switch {
	// These two are started by Claude Code and Codex, not by the user.
	case len(os.Args) == 4 && os.Args[1] == "mcp": // see talk.go
		err = serveMCP(os.Args[2], os.Args[3])
	case len(os.Args) == 3 && os.Args[1] == "hook": // see alert.go
		err = serveHook(os.Stdin, os.Args[2])
	case len(os.Args) == 1:
		err = run("", "")
	case len(os.Args) == 2 && os.Args[1] == "--join":
		err = printChats()
	case len(os.Args) == 2 && strings.HasPrefix(os.Args[1], "--join="):
		err = join(strings.TrimPrefix(os.Args[1], "--join="))
	case len(os.Args) == 3 && os.Args[1] == "--join":
		err = join(os.Args[2])
	case len(os.Args) == 2 && (os.Args[1] == "--continue" || os.Args[1] == "--resume"):
		err = run(os.Args[1], "")
	default:
		err = errors.New("usage: duo [--continue | --resume | --join=<name of a chat>]")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "duo:", err)
		os.Exit(1)
	}
}

func workingDir() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(dir)
}

// join opens the chat of that name, or shows which there are if it is empty.
func join(name string) error {
	if title(name) == "" {
		return printChats()
	}
	return run("--join", name)
}

// printChats shows what can be joined.
func printChats() error {
	dir, err := workingDir()
	if err != nil {
		return err
	}
	chats, err := savedChats(dir)
	if err == nil {
		fmt.Println(listChats(chats))
	}
	return err
}

// run opens a new session, or an earlier one: "--continue" takes the last one in
// this directory, "--resume" lets the user choose. "--join" opens a new
// one with a chat that was started outside duo.
func run(which, name string) error {
	if !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd()) {
		return fmt.Errorf("needs a terminal")
	}
	for _, name := range []string{"claude", "codex"} {
		if _, err := exec.LookPath(name); err != nil {
			return fmt.Errorf("%s is not installed, or not in your PATH", name)
		}
	}
	dir, err := workingDir()
	if err != nil {
		return err
	}
	store, err := sessionsDir()
	if err != nil {
		return err
	}
	s := newSession(store, dir)
	if which == "--join" {
		if s, err = joinSession(store, dir, name); err != nil {
			return err
		}
	} else if which != "" {
		earlier, err := loadSessions(store, dir)
		if err != nil {
			return err
		}
		if len(earlier) == 0 {
			return errors.New("no earlier duo session in this folder")
		}
		s = earlier[0]
		if which == "--resume" {
			if s, err = pickSession(earlier); s == nil {
				return err
			}
		}
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "duo") // readable by this user only
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	socket := filepath.Join(tmp, "s")

	claude := newPane("Claude", claudeCommand(self, socket, s.Claude.ID))
	codex := newPane("Codex", codexCommand(self, socket, dir, s.Codex.ID))
	claude.title = func(title string) { s.claudeTitle(title); claude.setWorking(claudeWorking(title)) }
	codex.title = func(title string) { s.codexTitle(title); codex.setWorking(codexWorking(title)) }
	screen := newScreen(claude, codex)
	screen.check.dir, screen.check.tmp = dir, tmp
	claude.edited = screen.check.claudeEdited
	go screen.check.run()
	program := tea.NewProgram(screen)
	notify := func(msg tea.Msg) {
		if _, ok := msg.(alertMsg); ok {
			s.touch()
		}
		program.Send(msg)
	}
	claude.notify, codex.notify = notify, notify
	if err := listen(socket, claude, codex, s); err != nil {
		return err
	}
	hangup := make(chan os.Signal, 1)
	signal.Notify(hangup, syscall.SIGHUP)
	go func() { <-hangup; program.Quit() }()

	_, err = program.Run()
	stopAll(claude, codex)
	if !codex.started() {
		// Claude closed before Codex could open, so show what it said.
		if said := strings.TrimSpace(claude.term.String()); said != "" {
			fmt.Println(said)
		}
	}
	if err == nil {
		err = screen.err
	}
	return err
}
