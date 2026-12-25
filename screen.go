package main

import (
	"strings"
	"time"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

const (
	help    = ` ctrl+] switch · ctrl+\ zoom · ctrl+6 ask both · ctrl+q quit`
	askHelp = " enter ask both · shift+enter new line · esc cancel"
)

type colorTimeoutMsg struct{}

// screen shows the two apps with a line between them.
type screen struct {
	panes         [2]*pane
	focus         int
	zoom          bool           // only show the side in focus
	asking        bool           // the box for asking both is open
	ask           textarea.Model // the text in that box
	width, height int
	colors        int  // how many of the terminal's two colors are known
	away          bool // the user is in another window or tab
	err           error
}

func newScreen(left, right *pane) *screen {
	return &screen{panes: [2]*pane{left, right}, ask: newAskBox()}
}

func (s *screen) Init() tea.Cmd {
	// The apps pick a light or dark theme from these colors, so ask for them
	// before starting. Some terminals never answer.
	return tea.Batch(tea.RequestBackgroundColor, tea.RequestForegroundColor,
		tea.Tick(300*time.Millisecond, func(time.Time) tea.Msg { return colorTimeoutMsg{} }))
}

// begin starts Claude. Codex is started by listen, once the user has trusted
// the folder in Claude.
func (s *screen) begin() tea.Cmd {
	if s.width == 0 || s.colors < 2 {
		return nil
	}
	if s.err = s.panes[0].start(); s.err != nil {
		return tea.Quit
	}
	return nil
}

func (s *screen) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	p := s.panes[s.focus]
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		s.width, s.height = msg.Width, msg.Height
		s.layout()
		return s, s.begin()

	case tea.BackgroundColorMsg:
		for _, p := range s.panes {
			p.term.SetDefaultBackgroundColor(msg.Color)
		}
		s.ask.SetStyles(textarea.DefaultStyles(msg.IsDark()))
		s.colors++
		return s, s.begin()
	case tea.ForegroundColorMsg:
		for _, p := range s.panes {
			p.term.SetDefaultForegroundColor(msg.Color)
		}
		s.colors++
		return s, s.begin()
	case colorTimeoutMsg:
		s.colors = 2
		return s, s.begin()

	case tea.KeyPressMsg:
		switch msg.String() {
		case "ctrl+q":
			return s, tea.Quit
		case "ctrl+]":
			s.asking = false
			s.switchTo(1 - s.focus)
		case `ctrl+\`:
			s.zoom = !s.zoom
			s.layout()
		case "ctrl+6", "ctrl+^": // the same key, as newer and older terminals send it
			s.asking = !s.asking && s.panes[0].running() && s.panes[1].running()
		case "ctrl+z":
			// Would suspend the app with no shell around to bring it back.
		default:
			if s.asking {
				return s, s.askKey(msg)
			}
			if p.running() {
				p.term.SendKey(cvt.KeyPressEvent(msg))
			}
		}
	case tea.PasteMsg:
		if s.asking {
			return s, s.askKey(msg)
		}
		if p.running() {
			p.term.Paste(msg.Content)
		}
	case tea.MouseMsg:
		s.mouse(msg)

	case outputMsg:
		for _, p := range s.panes {
			p.needy = p.needy && p.asking()
		}
	case tea.BlurMsg:
		s.away = true
	case tea.FocusMsg:
		s.away = false
	case alertMsg:
		msg.p.needy = msg.asks
		if s.away {
			return s, tea.Notify(alertTitle(msg), summary(msg.text))
		}

	case copyMsg:
		return s, tea.SetClipboard(string(msg))
	case closedMsg:
		if !s.panes[0].running() && !s.panes[1].running() {
			return s, tea.Quit
		}
		if msg.p == p {
			s.switchTo(1 - s.focus)
		}
	}
	return s, nil
}

// layout gives each side its half, or all of the width when zoomed. That goes
// for the hidden side too, so that switching to it is instant.
func (s *screen) layout() {
	left := (s.width - 1) / 2
	right := s.width - 1 - left
	if s.zoom {
		left, right = s.width, s.width
	}
	s.panes[0].resize(max(1, left), max(1, s.height-1))
	s.panes[1].resize(max(1, right), max(1, s.height-1))
	s.ask.SetWidth(max(1, s.width-1))
}

func (s *screen) switchTo(side int) {
	if s.panes[side].running() {
		s.focus = side
	}
}

// mouse passes a mouse event to the app under the pointer. A click also
// switches to that side, and a drag stays with the side it began on.
func (s *screen) mouse(msg tea.MouseMsg) {
	m := msg.Mouse()
	side, split := 0, s.panes[0].term.Width()
	if s.zoom {
		side, split = s.focus, -1
	} else if m.X > split {
		side = 1
	}
	switch msg.(type) {
	case tea.MouseClickMsg:
		if m.X == split || m.Y >= s.height-1 {
			return
		}
		s.asking = false
		s.switchTo(side)
	case tea.MouseMotionMsg, tea.MouseReleaseMsg:
		side = s.focus
	}
	p := s.panes[side]
	if !p.running() {
		return
	}
	if side == 1 {
		m.X -= split + 1
	}
	m.X = min(max(m.X, 0), p.term.Width()-1)
	m.Y = min(max(m.Y, 0), p.term.Height()-1)
	switch msg.(type) {
	case tea.MouseClickMsg:
		p.term.SendMouse(cvt.MouseClick(m))
	case tea.MouseReleaseMsg:
		p.term.SendMouse(cvt.MouseRelease(m))
	case tea.MouseWheelMsg:
		p.term.SendMouse(cvt.MouseWheel(m))
	case tea.MouseMotionMsg:
		p.term.SendMouse(cvt.MouseMotion(m))
	}
}

func (s *screen) View() tea.View {
	v := tea.NewView("")
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.ReportFocus = true
	v.WindowTitle = "duo"
	if s.width == 0 {
		return v
	}

	p, other := s.panes[s.focus], s.panes[1-s.focus]
	rows := s.rows()
	footer := dim(help)
	if other.needy {
		footer += dim(" · ") + "\x1b[33m" + other.name + " needs you\x1b[m"
	}
	if s.asking {
		// The box covers the bottom of both sides.
		box := append([]string{dim(strings.Repeat("─", s.width))}, strings.Split(s.ask.View(), "\n")...)
		top := max(0, len(rows)-len(box))
		rows = append(rows[:top], box...)
		footer = dim(askHelp)
		if v.Cursor = s.ask.Cursor(); v.Cursor != nil {
			v.Cursor.Y += top + 1
		}
	} else if p.running() && !p.term.CursorHidden() {
		pos := p.term.CursorPosition()
		if s.focus == 1 && !s.zoom {
			pos.X += s.panes[0].term.Width() + 1
		}
		v.Cursor = tea.NewCursor(pos.X, pos.Y)
	}
	rows = append(rows, ansi.Truncate(footer, s.width, ""))
	v.SetContent(strings.Join(rows, "\n"))
	return v
}

// rows draws the two sides, or just the one in focus when zoomed.
func (s *screen) rows() []string {
	left, right := s.panes[0], s.panes[1]
	l := strings.Split(left.term.Render(), "\n")
	r := strings.Split(right.term.Render(), "\n")
	if !right.started() {
		r = []string{"", dim(" Codex opens once you trust this folder.")}
	}
	rows := make([]string, max(0, s.height-1))
	for y := range rows {
		switch {
		case !s.zoom:
			rows[y] = fit(l, y, left.term.Width()) + dim("│") + fit(r, y, right.term.Width())
		case s.focus == 0:
			rows[y] = fit(l, y, s.width)
		default:
			rows[y] = fit(r, y, s.width)
		}
	}
	return rows
}

// alertTitle starts with the app's own sign, because most terminals can't show
// a picture in a notification.
func alertTitle(a alertMsg) string {
	title := "✻ Claude"
	if a.p.name == "Codex" {
		title = ">_ Codex"
	}
	if a.asks {
		return title + " needs you"
	}
	return title + " finished"
}

func dim(s string) string { return "\x1b[2m" + s + "\x1b[m" }

// fit returns line y, cut or padded to exactly w cells.
func fit(lines []string, y, w int) string {
	if y >= len(lines) {
		return strings.Repeat(" ", w)
	}
	line := ansi.Truncate(lines[y], w, "") + "\x1b[m"
	return line + strings.Repeat(" ", max(0, w-ansi.StringWidth(line)))
}
