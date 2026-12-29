package main

// How Claude and Codex check each other's work, once the user turns that on.
//
// When both are done and one of them has changed files, duo asks the other one
// to review them. The review and the fixes that follow are not reviewed again,
// so it ends after one round.
//
// To find the changed files, duo compares the directory before and after an app
// works, so what the user changes in between is left out.

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// settle is how long both apps must be idle to count as done. It covers the
// moment between getting a message and starting to work on it.
const settle = 1500 * time.Millisecond

type checker struct {
	panes    [2]*pane // Claude and Codex
	dir, tmp string

	repo  atomic.Pointer[snapshots] // nil while checking is off
	spoke atomic.Bool               // the user has sent something since the last review began

	mu     sync.Mutex
	edited map[string]bool // files that Claude says it changed since the last snapshot

	// The rest is only used by step.
	using   *snapshots
	tree    string             // the last snapshot
	working [2]bool            // which apps were working since then
	changed [2]map[string]bool // files that each app has changed, not reviewed yet
	retry   [2][]string        // files whose review didn't fit in the other inbox
	round   bool               // a review and its fixes are going on
	idle    time.Time          // when both apps became idle
}

// toggle turns checking on or off. It can take a moment in a large directory.
func (c *checker) toggle() error {
	if c.on() {
		c.repo.Store(nil)
		return nil
	}
	repo, err := newSnapshots(c.dir, c.tmp)
	if err == nil {
		c.repo.Store(repo)
	}
	return err
}

func (c *checker) on() bool { return c.repo.Load() != nil }

func (c *checker) run() {
	for now := range time.Tick(200 * time.Millisecond) {
		c.step(now)
	}
}

func (c *checker) step(now time.Time) {
	repo := c.repo.Load()
	if repo == nil {
		c.using = nil
		return
	}
	claude, codex := c.panes[0], c.panes[1]
	working := [2]bool{claude.working.Load(), codex.working.Load()}
	if repo != c.using { // just turned on
		c.using, c.tree, c.working, c.round, c.idle = repo, repo.first, working, false, now
		c.changed = [2]map[string]bool{{}, {}}
		c.retry = [2][]string{}
	}
	if working != c.working {
		c.compare(repo)
		c.working = working
	}
	if working[0] || working[1] || claude.asking() || codex.asking() || claude.unread.Load()+codex.unread.Load() > 0 {
		c.idle = now
	}
	if now.Sub(c.idle) < settle {
		return
	}
	if c.round {
		c.round = false
		if !c.spoke.Load() { // so these are only the fixes
			clear(c.changed[0])
			clear(c.changed[1])
		}
	}
	// One review may have gone through while the other queue was full.
	// Put the unsent files back after discarding any fixes from that round.
	for i, files := range c.retry {
		for _, file := range files {
			c.changed[i][file] = true
		}
		c.retry[i] = nil
	}
	for i, p := range c.panes {
		if len(c.changed[i]) > 0 && !p.finished.Load() {
			return // interrupted, so the user will say how to go on
		}
	}
	for i, p := range c.panes {
		if files := slices.Sorted(maps.Keys(c.changed[i])); len(files) > 0 {
			other := c.panes[1-i]
			if !other.post(reviewRequest(p.name, files)) {
				c.retry[i] = files
				continue
			}
			clear(c.changed[i])
			c.round = true
			c.spoke.Store(false)
		}
	}
}

// compare finds out what has changed since the last snapshot, and who did it.
// If both were working then Claude's own account decides.
func (c *checker) compare(repo *snapshots) {
	tree, err := repo.take()
	if err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, file := range repo.changed(c.tree, tree) {
		switch {
		case c.working[0] && (!c.working[1] || c.edited[file]):
			c.changed[0][file] = true
		case c.working[1]:
			c.changed[1][file] = true
		}
	}
	c.tree, c.edited = tree, nil
}

// claudeEdited takes the files that Claude Code reports, see alert.go.
func (c *checker) claudeEdited(paths []string) {
	repo := c.repo.Load()
	if repo == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.edited == nil {
		c.edited = map[string]bool{}
	}
	for _, path := range paths {
		if dir, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
			path = filepath.Join(dir, filepath.Base(path))
		}
		if file, err := filepath.Rel(repo.root, path); err == nil {
			c.edited[filepath.ToSlash(file)] = true
		}
	}
}

func reviewRequest(author string, files []string) string {
	list := files[:min(len(files), 50)]
	more := ""
	if len(files) > len(list) {
		more = fmt.Sprintf("\n- and %d more", len(files)-len(list))
	}
	return clean(fmt.Sprintf("[From duo] The user wants you and %[1]s to check each other's work. "+
		"%[1]s has finished, and these files changed while it worked:\n\n- %[2]s%[3]s\n\n"+
		"Review these changes, but don't edit anything yourself. If you find a real problem, tell %[1]s with message_%[4]s. "+
		"If not, just say so here.", author, strings.Join(list, "\n- "), more, strings.ToLower(author)))
}

// snapshots records the files of a git repository, except ignored ones. The
// repository itself is not touched: what git writes for this goes to tmp.
type snapshots struct {
	root, first string
	env         []string
}

func newSnapshots(dir, tmp string) (*snapshots, error) {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--path-format=absolute",
		"--show-toplevel", "--git-path", "index", "--git-path", "objects").Output()
	paths := strings.Split(strings.TrimSpace(string(out)), "\n")
	if err != nil || len(paths) != 3 {
		return nil, errors.New("needs a git repository")
	}
	index, objects := filepath.Join(tmp, "index"), filepath.Join(tmp, "objects")
	if err := os.MkdirAll(objects, 0o700); err != nil {
		return nil, err
	}
	// Starting from the real index, git only has to read files that changed.
	if data, err := os.ReadFile(paths[1]); err == nil {
		if err := os.WriteFile(index, data, 0o600); err != nil {
			return nil, err
		}
	}
	s := &snapshots{root: paths[0], env: append(os.Environ(),
		"GIT_INDEX_FILE="+index, "GIT_OBJECT_DIRECTORY="+objects, "GIT_ALTERNATE_OBJECT_DIRECTORIES="+paths[2])}
	s.first, err = s.take()
	return s, err
}

func (s *snapshots) git(args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", s.root}, args...)...)
	cmd.Env = s.env
	out, err := cmd.Output()
	return string(out), err
}

// take returns the ID of a git tree with all files as they are now.
func (s *snapshots) take() (string, error) {
	s.git("add", "--all", "--ignore-errors") // fails if a file can't be read, which is fine
	out, err := s.git("write-tree")
	if err != nil {
		return "", errors.New("git could not read this folder")
	}
	return strings.TrimSpace(out), nil
}

func (s *snapshots) changed(from, to string) []string {
	out, _ := s.git("diff-tree", "-r", "-z", "--name-only", "--no-renames", from, to)
	return strings.FieldsFunc(out, func(r rune) bool { return r == 0 })
}
