package main

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// picker lets the user choose one of the earlier sessions.
type picker struct {
	sessions      []*session
	at            int
	chosen        *session
	width, height int
}

func pickSession(sessions []*session) (*session, error) {
	p := &picker{sessions: sessions}
	_, err := tea.NewProgram(p).Run()
	return p.chosen, err
}

func (p *picker) Init() tea.Cmd { return nil }

func (p *picker) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		p.width, p.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		switch msg.String() {
		case "up", "k":
			p.at = max(p.at-1, 0)
		case "down", "j":
			p.at = min(p.at+1, len(p.sessions)-1)
		case "enter":
			p.chosen = p.sessions[p.at]
			return p, tea.Quit
		case "esc", "ctrl+c", "ctrl+q", "q":
			return p, tea.Quit
		}
	}
	return p, nil
}

func (p *picker) View() tea.View {
	lines := []string{"", " \x1b[1mResume a duo session\x1b[m", ""}
	fits := max((p.height-5)/4, 1) // four lines each
	first := max(p.at-fits+1, 0)
	for i := first; i < min(first+fits, len(p.sessions)); i++ {
		s := p.sessions[i]
		row := "   " + ago(time.Since(s.Used))
		if i == p.at {
			row = " \x1b[36m❯ " + ago(time.Since(s.Used)) + "\x1b[m"
		}
		lines = append(lines, row, "     ✻  "+name(s.Claude), "     >_ "+name(s.Codex), "")
	}
	lines = append(lines, dim(" ↑/↓ choose · enter open · esc cancel"))
	for i := range lines {
		lines[i] = ansi.Truncate(lines[i], p.width, "…")
	}
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	return v
}

func name(c chat) string {
	if c.ID == "" {
		return dim("new chat")
	}
	return strings.Join(strings.Fields(clean(c.Title)), " ")
}

func ago(d time.Duration) string {
	for _, unit := range []struct {
		name string
		size time.Duration
	}{{"day", 24 * time.Hour}, {"hour", time.Hour}, {"minute", time.Minute}} {
		switch n := int(d / unit.size); {
		case n == 1:
			return "1 " + unit.name + " ago"
		case n > 1:
			return fmt.Sprintf("%d %ss ago", n, unit.name)
		}
	}
	return "just now"
}
