// duo runs the real Claude Code and the real Codex side by side in one
// terminal, in the same directory, and lets them send each other messages.
package main

import (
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
	default:
		err = run()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "duo:", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) > 1 {
		return fmt.Errorf("just type duo, it takes no arguments")
	}
	if !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd()) {
		return fmt.Errorf("needs a terminal")
	}
	for _, name := range []string{"claude", "codex"} {
		if _, err := exec.LookPath(name); err != nil {
			return fmt.Errorf("%s is not installed, or not in your PATH", name)
		}
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return err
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

	claude := newPane("Claude", claudeCommand(self, socket))
	codex := newPane("Codex", codexCommand(self, socket, dir))
	screen := newScreen(claude, codex)
	program := tea.NewProgram(screen)
	claude.notify = program.Send
	codex.notify = program.Send
	if err := listen(socket, claude, codex); err != nil {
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
