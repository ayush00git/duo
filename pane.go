package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/cvt"
	"github.com/creack/pty"
)

type (
	outputMsg struct{}          // an app drew something
	closedMsg struct{ p *pane } // an app exited
	copyMsg   string            // an app copied text to the clipboard
)

// pane is one app, running in its own terminal.
type pane struct {
	name   string
	term   *cvt.SafeEmulator
	notify func(tea.Msg)
	title  func(string)   // called with the app's window title
	inbox  chan string    // messages from the other app
	needy  bool           // asks the user something; only used by the screen
	edited func([]string) // called with files the app says it changed

	unread   atomic.Int32 // messages in the inbox, or being typed in
	held     atomic.Bool  // delivering a message takes longer than it should
	working  atomic.Bool
	finished atomic.Bool // has ended its last turn, and was not interrupted

	mu      sync.Mutex
	queue   []*letter // the messages that unread counts, for the user to read
	urgent  *letter   // the user wants this one sent without waiting for the box
	sending bool      // the first message is in the input box, or about to be
	typed   bool      // the user has typed or pasted since duo's last paste
	typedAt time.Time
	typedIn string // what the input box looked like then
	cmd     *exec.Cmd
	pty     *os.File
	done    chan struct{} // closed when the app has exited
}

func newPane(name string, cmd *exec.Cmd) *pane {
	p := &pane{
		name:   name,
		notify: func(tea.Msg) {},
		term:   cvt.NewSafeEmulator(80, 24),
		inbox:  make(chan string, 100),
		cmd:    cmd,
		done:   make(chan struct{}),
	}
	p.term.SetCallbacks(cvt.Callbacks{
		WriteClipboard: func(_ byte, data []byte) {
			go p.notify(copyMsg(data)) // the terminal is locked here, so don't wait
		},
		Title: func(title string) {
			if p.title != nil {
				p.title(title)
			}
		},
		Notify: func(title, body string) {
			if name == "Codex" { // for Claude, see claudeHooks
				go p.codexAlert(strings.TrimSpace(title + " " + body))
			}
		},
	})
	return p
}

// start runs the app. It does nothing if the app was started before.
func (p *pane) start() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pty != nil {
		return nil
	}
	p.cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")
	f, err := pty.StartWithSize(p.cmd, p.size())
	if err != nil {
		return err
	}
	p.pty = f

	go func() {
		io.Copy(f, p.term)          // keys, and answers to the app's queries
		io.Copy(io.Discard, p.term) // keep reading, or the terminal blocks
	}()
	go func() {
		// An app can leave a half-drawn frame behind; draw again when the
		// terminal stops holding it back.
		late := time.AfterFunc(cvt.SyncTimeout, func() { p.notify(outputMsg{}) })
		buf := make([]byte, 32*1024)
		for {
			n, err := f.Read(buf)
			if n > 0 {
				p.term.Write(buf[:n])
				p.notify(outputMsg{})
				late.Reset(cvt.SyncTimeout)
			}
			if err != nil {
				break
			}
		}
		p.cmd.Wait()
		close(p.done)
		p.notify(closedMsg{p})
	}()
	go p.deliver()
	return nil
}

// setWorking takes what the app's window title says.
func (p *pane) setWorking(working bool) {
	if !p.working.Swap(working) && working {
		p.finished.Store(false)
	}
}

func (p *pane) started() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pty != nil
}

func (p *pane) running() bool {
	select {
	case <-p.done:
		return false
	default:
		return p.started()
	}
}

func (p *pane) size() *pty.Winsize {
	return &pty.Winsize{Cols: uint16(p.term.Width()), Rows: uint16(p.term.Height())}
}

func (p *pane) resize(w, h int) {
	p.term.Resize(w, h)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pty != nil {
		pty.Setsize(p.pty, p.size())
	}
}

// stopAll asks the apps to exit, and kills what is left after a few seconds.
// That includes commands they were running: Codex leaves those behind.
func stopAll(panes ...*pane) {
	var children []int
	for _, p := range panes {
		if p.running() {
			children = append(children, descendants(p.cmd.Process.Pid)...)
			p.cmd.Process.Signal(syscall.SIGTERM)
		}
	}
	timeout := time.After(4 * time.Second)
	for _, p := range panes {
		if !p.started() {
			continue
		}
		select {
		case <-p.done:
		case <-timeout:
			p.cmd.Process.Kill()
		}
		p.pty.Close()
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		alive := false
		for _, pid := range children {
			alive = syscall.Kill(pid, sig) == nil || alive
		}
		if !alive {
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// descendants returns every process started by pid, directly or not.
func descendants(pid int) []int {
	out, _ := exec.Command("ps", "-axo", "pid=,ppid=").Output()
	children := map[int][]int{}
	for line := range strings.Lines(string(out)) {
		var child, parent int
		if n, _ := fmt.Sscan(line, &child, &parent); n == 2 {
			children[parent] = append(children[parent], child)
		}
	}
	all := children[pid]
	for i := 0; i < len(all); i++ {
		all = append(all, children[all[i]]...)
	}
	return all
}
