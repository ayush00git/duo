package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// folder is a git repository to try things in.
type folder struct {
	t   *testing.T
	dir string
}

func newFolder(t *testing.T, files ...string) folder {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	f := folder{t, dir}
	f.git("init", "-q")
	f.write(files...)
	f.commit()
	return f
}

func (f folder) git(args ...string) string {
	f.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", f.dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (f folder) commit() {
	f.git("add", "-A")
	f.git("commit", "-q", "-m", "x")
}

func (f folder) write(names ...string) {
	f.t.Helper()
	for _, name := range names {
		path := filepath.Join(f.dir, name)
		os.MkdirAll(filepath.Dir(path), 0o700)
		old, _ := os.ReadFile(path)
		if err := os.WriteFile(path, append(old, "line\n"...), 0o600); err != nil {
			f.t.Fatal(err)
		}
	}
}

func TestSnapshots(t *testing.T) {
	f := newFolder(t, "same", "edited", "deleted", "committed", "sub/x")
	os.WriteFile(filepath.Join(f.dir, ".gitignore"), []byte("*.log\n"), 0o600)
	f.write("staged")
	f.git("add", "staged")

	s, err := newSnapshots(filepath.Join(f.dir, "sub"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.write("edited", "new file\twith ümlaut", "debug.log", "sub/x")
	os.Remove(filepath.Join(f.dir, "deleted"))
	state := func() string {
		index, _ := os.ReadFile(filepath.Join(f.dir, ".git", "index"))
		return f.git("count-objects", "-v") + string(index)
	}
	before := state()
	tree, err := s.take()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"deleted", "edited", "new file\twith ümlaut", "sub/x"}
	if got := s.changed(s.first, tree); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if state() != before {
		t.Error("the snapshot changed the repository")
	}

	f.write("committed")
	f.commit()
	after, _ := s.take()
	if got := s.changed(tree, after); !slices.Equal(got, []string{"committed"}) {
		t.Errorf("after a commit: got %q", got)
	}

	if _, err := newSnapshots(t.TempDir(), t.TempDir()); err == nil {
		t.Error("made a snapshot without a git repository")
	}
}

// crossCheck plays the two apps' turns, with checking turned on.
type crossCheck struct {
	folder
	c   *checker
	now time.Time
}

func newCrossCheck(t *testing.T) *crossCheck {
	_, claude, codex := twoPanes()
	x := &crossCheck{newFolder(t, "a", "b"), &checker{panes: [2]*pane{claude, codex}, tmp: t.TempDir()}, time.Now()}
	x.c.dir = x.dir
	if err := x.c.toggle(); err != nil {
		t.Fatal(err)
	}
	x.c.step(x.now)
	return x
}

func (x *crossCheck) start(side int) {
	x.c.panes[side].setWorking(true)
	x.c.step(x.now)
}

func (x *crossCheck) stop(side int) {
	x.c.panes[side].setWorking(false)
	x.c.step(x.now)
}

func (x *crossCheck) finish(side int) {
	x.c.panes[side].finished.Store(true)
	x.stop(side)
}

// turn is a whole turn in which the app changes files. Claude reports them.
func (x *crossCheck) turn(side int, files ...string) {
	x.start(side)
	x.write(files...)
	if side == claudeSide {
		for _, file := range files {
			x.c.claudeEdited([]string{filepath.Join(x.dir, file)})
		}
	}
	x.finish(side)
}

// asked lets some time pass and returns the review requests that each side got,
// reduced to the files.
func (x *crossCheck) asked() [2]string {
	var got [2]string
	x.now = x.now.Add(settle)
	x.c.step(x.now)
	for i, p := range x.c.panes {
		for len(p.inbox) > 0 {
			text := <-p.inbox
			p.unread.Add(-1)
			if !strings.Contains(text, x.c.panes[1-i].name+" has finished") {
				x.t.Errorf("%s was asked: %s", p.name, text)
			}
			for line := range strings.Lines(text) {
				if file, ok := strings.CutPrefix(strings.TrimSpace(line), "- "); ok {
					got[i] += file + " "
				}
			}
		}
	}
	return got
}

func (x *crossCheck) expect(when, claude, codex string) {
	x.t.Helper()
	if got := x.asked(); got != [2]string{claude, codex} {
		x.t.Errorf("%s: Claude was asked to review %q and Codex %q, want %q and %q", when, got[0], got[1], claude, codex)
	}
}

const claudeSide, codexSide = 0, 1

func TestOneRound(t *testing.T) {
	x := newCrossCheck(t)
	for _, author := range []int{claudeSide, codexSide} {
		reviewer := 1 - author
		var want [2]string
		want[reviewer] = "a new "
		x.turn(author, "a", "new")
		x.expect("after a change", want[0], want[1])

		x.turn(reviewer)
		x.turn(author, "a", "b") // the fixes
		x.expect("after the fixes", "", "")
		x.turn(reviewer)
		x.expect("after a last word", "", "")

		x.turn(author, "b")
		want[reviewer] = "b "
		x.expect("next task", want[0], want[1])
		x.turn(reviewer)
		x.expect("nothing to fix", "", "")
	}
}

func TestNothingToReview(t *testing.T) {
	x := newCrossCheck(t)
	x.turn(claudeSide)
	x.expect("an answer without changes", "", "")
	x.write("a")
	x.expect("the user's own change", "", "")
	x.turn(codexSide)
	x.expect("an answer after the user's own change", "", "")

	x.c.toggle()
	x.turn(claudeSide, "a")
	x.expect("while off", "", "")
	x.c.toggle()
	x.c.step(x.now)
	x.expect("a change from before it was turned on", "", "")
}

// Checking must not disturb an app that is busy, or that has a message or a
// question open.
func TestWaitForBoth(t *testing.T) {
	x := newCrossCheck(t)
	claude, codex := x.c.panes[0], x.c.panes[1]
	x.start(codexSide)
	x.turn(claudeSide, "a")
	x.expect("Codex is busy", "", "")
	x.finish(codexSide)
	codex.term.Write([]byte("\x1b[?25l1. Yes  2. No"))
	x.expect("Codex asks the user", "", "")
	codex.term.Write([]byte("\x1b[?25h"))
	claude.unread.Add(1)
	x.expect("a message to Claude is on its way", "", "")
	claude.unread.Add(-1)
	x.c.step(x.now)
	x.expect("both are done", "", "a ")
}

// Both change files at the same time. Claude says which ones are its own.
func TestBothWork(t *testing.T) {
	x := newCrossCheck(t)
	x.start(claudeSide)
	x.start(codexSide)
	x.write("a", "b")
	x.c.claudeEdited([]string{filepath.Join(x.dir, "a"), "/somewhere/else"})
	x.finish(claudeSide)
	x.write("c")
	x.finish(codexSide)
	x.expect("both changed files", "b c ", "a ")
	x.turn(claudeSide, "b")
	x.turn(codexSide, "a")
	x.expect("after the fixes", "", "")

	// The user asks Claude something while Codex works.
	x.start(codexSide)
	x.turn(claudeSide)
	x.write("b")
	x.finish(codexSide)
	x.expect("only Codex changed files", "b ", "")
}

// A queue can fill between checking unread and posting the review. An
// unbuffered inbox with no reader makes post fail at exactly that point.
func TestReviewRetries(t *testing.T) {
	x := newCrossCheck(t)
	claude, codex := x.c.panes[0], x.c.panes[1]
	claude.inbox = make(chan string)
	codex.inbox = make(chan string)
	x.turn(claudeSide, "a")
	x.turn(codexSide, "b")
	x.expect("both queues full", "", "")
	if x.c.round {
		t.Error("started a round without queuing a review")
	}

	claude.inbox = make(chan string, 1)
	x.expect("Claude has room", "b ", "")
	x.turn(claudeSide)
	x.turn(codexSide, "fix")
	codex.inbox = make(chan string, 1)
	x.expect("Codex has room after the first review", "", "a ")
	x.expect("both reviews already sent", "", "")
}

func TestInterrupted(t *testing.T) {
	x := newCrossCheck(t)
	x.start(claudeSide)
	x.write("a")
	x.stop(claudeSide)
	x.expect("the user pressed esc", "", "")
	x.turn(claudeSide, "b")
	x.expect("after the next turn", "", "a b ")
}

// The user goes on with the next task while the last one is being reviewed.
func TestUserGoesOn(t *testing.T) {
	x := newCrossCheck(t)
	x.turn(claudeSide, "a")
	x.expect("after a change", "", "a ")
	x.start(codexSide)
	x.c.spoke.Store(true)
	x.turn(claudeSide, "b")
	x.finish(codexSide)
	x.expect("after the next task", "", "b ")
}

func TestReviewRequest(t *testing.T) {
	files := make([]string, 60)
	for i := range files {
		files[i] = "f" + itoa(i)
	}
	got := reviewRequest("Codex", files)
	if !strings.HasPrefix(got, "[From duo] ") || !strings.Contains(got, "message_codex") || !strings.Contains(got, "- f49\n- and 10 more\n") || strings.Contains(got, "f50") {
		t.Errorf("got %q", got)
	}
}

func TestCheckKey(t *testing.T) {
	s, claude, codex := twoPanes()
	press := func() {
		if _, cmd := s.Update(tea.KeyPressMsg{Code: '2', Mod: tea.ModCtrl}); cmd != nil {
			s.Update(cmd())
		}
	}
	footer := func() string {
		lines := strings.Split(ansi.Strip(s.View().Content), "\n")
		return lines[len(lines)-1]
	}
	s.check.dir, s.check.tmp = t.TempDir(), t.TempDir()
	press()
	if s.check.on() || !strings.HasSuffix(footer(), "cross-check needs a git repository") {
		t.Errorf("without a git repository: %q", footer())
	}
	s.check.dir = newFolder(t, "a").dir
	press()
	if !s.check.on() || !strings.Contains(footer(), "cross-check on") || strings.Contains(footer(), "needs") {
		t.Errorf("turned on: %q", footer())
	}
	press()
	if s.check.on() || strings.Contains(footer(), "cross-check on") {
		t.Errorf("turned off: %q", footer())
	}

	// Sending something is noticed, for TestUserGoesOn.
	go func() {
		buf := make([]byte, 100)
		for {
			claude.term.Read(buf)
		}
	}()
	claude.term.Write([]byte("\x1b[2J\x1b[H❯ "))
	s.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if s.check.spoke.Load() {
		t.Error("enter in an empty box counts as a message")
	}
	claude.term.Write([]byte("hello"))
	s.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !s.check.spoke.Load() {
		t.Error("the user's message was not noticed")
	}

	press()
	close(codex.done)
	s.Update(closedMsg{codex})
	if s.check.on() {
		t.Error("still on with only one app running")
	}
	if press(); s.check.on() {
		t.Error("turned on with only one app running")
	}
}
