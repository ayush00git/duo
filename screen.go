package main

import (
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

// minWidth is how narrow a side can get, unless half of the terminal is less.
const minWidth = 30

type (
	colorTimeoutMsg struct{}
	noticeMsg       string              // something the user should know
	checkMsg        struct{ err error } // checking was turned on or off, or could not be
)

// screen shows the two apps with a line between them.
type screen struct {
	panes         [2]*pane
	focus         int
	zoom          bool // only show the side in focus
	both          bool // what the user types goes to both sides
	width, height int
	share         float64 // how much of the width the left side gets
	queue         bool    // shows the waiting messages, see queue.go
	queued        []queueLine
	queueHeight   int  // how many rows they take
	queueTop      int  // the first line of them that is visible
	queueClick    bool // the button is still down after a click on them or the bottom line
	queueDrawn    bool // they were there when the screen was last drawn
	hoverY        int  // the row under the mouse, or -1
	dragging      bool // the user holds the line between the sides
	colors        int  // how many of the terminal's two colors are known
	away          bool // the user is in another window or tab
	check         *checker
	notice        string // shown until the next key
	err           error
}

func newScreen(left, right *pane) *screen {
	panes := [2]*pane{left, right}
	return &screen{panes: panes, share: 0.5, check: &checker{panes: panes}}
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
	defer s.updateQueue()
	p := s.panes[s.focus]
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		s.width, s.height, s.hoverY = msg.Width, msg.Height, -1
		s.layout()
		return s, s.begin()

	case tea.BackgroundColorMsg:
		for _, p := range s.panes {
			p.term.SetDefaultBackgroundColor(msg.Color)
		}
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
		s.notice = ""
		if s.queueDrawn && msg.String() == "esc" {
			s.queue = false
			return s, nil
		}
		switch msg.String() {
		case "ctrl+q":
			return s, tea.Quit
		case "ctrl+]":
			s.both = false
			s.switchTo(1 - s.focus)
		case `ctrl+\`:
			s.zoom = !s.zoom
			s.layout()
		case "ctrl+6", "ctrl+^": // the same key, as newer and older terminals send it
			s.both = !s.both && s.panes[0].running() && s.panes[1].running()
		case "ctrl+2", "ctrl+@", "ctrl+space": // the same key again, see above
			if s.check.on() || s.panes[0].running() && s.panes[1].running() {
				return s, func() tea.Msg { return checkMsg{s.check.toggle()} }
			}
		case "ctrl+z":
			// Would suspend the app with no shell around to bring it back.
		default:
			for _, p := range s.typingTo() {
				if msg.Code == tea.KeyEnter && p.boxFilled() {
					s.check.spoke.Store(true)
				}
				p.userInput()
				p.term.SendKey(cvt.KeyPressEvent(msg))
			}
		}
	case tea.PasteMsg:
		for _, p := range s.typingTo() {
			p.userInput()
			p.term.Paste(msg.Content)
		}
	case tea.MouseMsg:
		s.mouse(msg)

	case outputMsg:
		for _, p := range s.panes {
			p.needy = p.needy && p.asking()
		}
	case tea.BlurMsg:
		s.away, s.hoverY = true, -1
	case tea.FocusMsg:
		s.away = false
	case alertMsg:
		msg.p.needy = msg.asks
		msg.p.finished.Store(!msg.asks)
		if s.away {
			return s, tea.Notify(alertTitle(msg), summary(msg.text))
		}

	case noticeMsg:
		s.notice = string(msg)
	case checkMsg:
		if msg.err != nil {
			s.notice = "cross-check " + msg.err.Error()
		}
	case copyMsg:
		return s, tea.SetClipboard(string(msg))
	case closedMsg:
		s.both = false
		s.check.repo.Store(nil)
		if !s.panes[0].running() && !s.panes[1].running() {
			return s, tea.Quit
		}
		if msg.p == p {
			s.switchTo(1 - s.focus)
		}
	}
	return s, nil
}

// typingTo returns the sides that get what the user types. While an app asks a
// question that is only the side in focus, so that text meant for both can't
// answer it.
func (s *screen) typingTo() []*pane {
	if s.both && !s.panes[0].needy && !s.panes[1].needy {
		return s.panes[:]
	}
	if p := s.panes[s.focus]; p.running() {
		return []*pane{p}
	}
	return nil
}

// layout gives each side its share, or all of the width when zoomed. That goes
// for the hidden side too, so that switching to it is instant.
func (s *screen) layout() {
	left := s.allowed(int(math.Round(s.share * float64(s.width-1))))
	right := s.width - 1 - left
	if s.zoom {
		left, right = s.width, s.width
	}
	s.panes[0].resize(max(1, left), s.paneHeight())
	s.panes[1].resize(max(1, right), s.paneHeight())
}

// paneHeight leaves room for the bottom line, and the queue above it.
func (s *screen) paneHeight() int { return max(1, s.height-1-s.queueHeight) }

// allowed returns the width for the left side that is closest to the given one
// and leaves both sides wide enough.
func (s *screen) allowed(left int) int {
	least := min(minWidth, (s.width-1)/2)
	return min(max(left, least), s.width-1-least)
}

// drag moves the line between the sides to column x.
func (s *screen) drag(x int) {
	if x = s.allowed(x); x != s.panes[0].term.Width() {
		s.share = float64(x) / float64(s.width-1)
		s.layout()
	}
}

func (s *screen) switchTo(side int) {
	if s.panes[side].running() {
		s.focus = side
	}
}

// mouse passes a mouse event to the app under the pointer. A click also
// switches to that side, and a drag stays with the side it began on. Dragging
// the line between the sides moves it.
func (s *screen) mouse(msg tea.MouseMsg) {
	if s.queueMouse(msg) {
		return
	}
	m := msg.Mouse()
	if s.dragging {
		switch msg.(type) {
		case tea.MouseMotionMsg:
			s.drag(m.X)
			return
		case tea.MouseReleaseMsg:
			s.dragging = false
			return
		}
	}
	side, split := 0, s.panes[0].term.Width()
	if s.zoom {
		side, split = s.focus, -1
	} else if m.X > split {
		side = 1
	}
	switch msg.(type) {
	case tea.MouseClickMsg:
		s.dragging = m.X == split && m.Button == tea.MouseLeft
		if m.X == split {
			return
		}
		s.both = false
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
	if s.canOpenQueue() || s.queue {
		v.MouseMode = tea.MouseModeAllMotion // also without a button, for hover
	} else {
		s.hoverY = -1
	}
	s.queueDrawn = s.queue
	v.ReportFocus = true
	v.WindowTitle = "duo"
	if s.width == 0 {
		return v
	}

	p, other := s.panes[s.focus], s.panes[1-s.focus]
	rows := s.rows()
	if p.running() && !p.term.CursorHidden() {
		pos := p.term.CursorPosition()
		if s.focus == 1 && !s.zoom {
			pos.X += s.panes[0].term.Width() + 1
		}
		v.Cursor = tea.NewCursor(pos.X, pos.Y)
	}
	rows = append(append(rows, s.queueRows()...), s.footer(other))
	v.SetContent(strings.Join(rows, "\n"))
	return v
}

// footer shows the keys, and first of all what the user should know.
func (s *screen) footer(other *pane) string {
	keys := dim(` ctrl+] switch · ctrl+\ zoom · ctrl+6 type to both · ctrl+2 cross-check`)
	if s.both {
		to := " typing to both"
		if sides := s.typingTo(); len(sides) == 1 { // see there
			to = " typing to " + sides[0].name + " only, until the question is answered"
		}
		keys = to + dim(" · ctrl+6 back to one · ctrl+2 cross-check")
	}
	if s.check.on() {
		keys += " on"
	}
	keys += dim(" · ctrl+q quit")

	news := s.notice
	if news == "" {
		news = s.waiting()
	}
	if other.needy {
		news = other.name + " needs you"
	}
	if news != "" {
		style := "\x1b[33m"
		if s.hoverY >= s.height-1 && s.canOpenQueue() {
			style = "\x1b[33;4m" // underlined, like a link
		}
		news = dim(" · ") + style + news + "\x1b[m"
	}
	return ansi.Truncate(ansi.Truncate(keys, max(0, s.width-ansi.StringWidth(news)), "")+news, s.width, "")
}

// waiting tells which input box holds up a message, if any.
func (s *screen) waiting() string {
	claude, codex := s.panes[0], s.panes[1]
	switch {
	case claude.held.Load() && codex.held.Load():
		return "messages are waiting for both input boxes"
	case claude.held.Load():
		return "a message is waiting for Claude's input box"
	case codex.held.Load():
		return "a message is waiting for Codex's input box"
	}
	return ""
}

// rows draws the two sides, or just the one in focus when zoomed.
func (s *screen) rows() []string {
	left, right := s.panes[0], s.panes[1]
	l := strings.Split(left.term.Render(), "\n")
	r := strings.Split(right.term.Render(), "\n")
	if !right.started() {
		r = []string{"", dim(" Codex opens once you trust this folder.")}
	}
	line := dim("│")
	if s.dragging {
		line = "│"
	}
	rows := make([]string, max(0, s.height-1-s.queueHeight))
	for y := range rows {
		switch {
		case !s.zoom:
			rows[y] = fit(l, y, left.term.Width()) + line + fit(r, y, right.term.Width())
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
