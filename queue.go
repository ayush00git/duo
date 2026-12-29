package main

// The messages that wait for an input box. A click on the bottom line opens
// them right above it while the line says that a message is waiting. The arrow
// next to a message sends it right away, see sendNow in talk.go.

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// queueLine is a line of the opened queue. The first line of a message has the
// arrow, and knows what a click on it sends.
type queueLine struct {
	text string
	to   *pane
	send *letter
}

// queued returns the messages that are not delivered yet, oldest first.
func (p *pane) queued() []*letter {
	if !p.running() {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.queue)
}

// canOpenQueue reports whether the bottom line says that a message is waiting.
func (s *screen) canOpenQueue() bool {
	return s.waiting() != "" && s.notice == "" && !s.panes[1-s.focus].needy
}

// updateQueue takes over what is waiting now, and makes room for it. Without
// messages the queue closes.
func (s *screen) updateQueue() {
	var lines []queueLine
	if s.queue && s.width > 0 && s.height >= 8 {
		lines = s.queueLines()
	}
	s.queue = len(lines) > 0
	s.queued = lines
	height := 0
	if s.queue {
		height = min(len(lines)+1, max(2, (s.height-1)/3)) // with the line above
	}
	s.queueTop = max(0, min(s.queueTop, len(lines)-height+1))
	if height != s.queueHeight {
		s.queueHeight = height
		s.layout()
	}
}

func (s *screen) queueLines() (lines []queueLine) {
	width := max(1, s.width-5)
	for _, p := range s.panes {
		messages := p.queued()
		if len(messages) == 0 {
			continue
		}
		lines = append(lines, queueLine{text: dim(" Waiting for " + p.name + "'s input box")})
		for _, message := range messages {
			text := ansi.Wrap(strings.ReplaceAll(message.text, "\t", "    "), width, "")
			for i, line := range strings.Split(text, "\n") {
				l := queueLine{text: "   " + line}
				if i == 0 {
					l = queueLine{text: line, to: p, send: message}
				}
				lines = append(lines, l)
			}
		}
	}
	return lines
}

// queueAt returns the line of the queue at row y, or nil.
func (s *screen) queueAt(y int) *queueLine {
	if i := y - s.paneHeight() - 1; s.queueHeight > 0 && i >= 0 && i < s.queueHeight-1 && s.queueTop+i < len(s.queued) {
		return &s.queued[s.queueTop+i]
	}
	return nil
}

// queueMouse handles the mouse over the queue and the bottom line. A button
// pressed there belongs to them until it is let go. It reports whether the event
// was for them.
func (s *screen) queueMouse(msg tea.MouseMsg) bool {
	m := msg.Mouse()
	s.hoverY = m.Y
	switch msg.(type) {
	case tea.MouseReleaseMsg, tea.MouseMotionMsg:
		if s.queueClick {
			_, released := msg.(tea.MouseReleaseMsg)
			s.queueClick = !released
			return true
		}
		// Motion without a button is only for the underline, see View.
		return m.Button == tea.MouseNone && !s.dragging
	}
	if s.queueClick {
		return true
	}
	if m.Y < s.paneHeight() || s.dragging {
		return false
	}
	switch msg.(type) {
	case tea.MouseWheelMsg:
		step := max(1, min(2, s.queueHeight-1))
		switch m.Button {
		case tea.MouseWheelUp:
			s.queueTop -= step
		case tea.MouseWheelDown:
			s.queueTop += step
		}
	case tea.MouseClickMsg:
		s.queueClick = true
		if m.Button != tea.MouseLeft {
			return true
		}
		if m.Y >= s.height-1 {
			s.queue, s.queueTop = !s.queue && s.canOpenQueue(), 0
		} else if l := s.queueAt(m.Y); l != nil && l.send != nil && m.X < 3 {
			s.notice = l.to.sendNow(l.send)
		}
	}
	return true
}

// queueRows draws the queue.
func (s *screen) queueRows() (rows []string) {
	if s.queueHeight == 0 {
		return nil
	}
	title := " ↑ sends a message now and keeps your text · esc to close "
	if len(s.queued) > s.queueHeight-1 {
		title = " scroll for more ·" + title
	}
	title = ansi.Truncate(title, max(0, s.width-2), "")
	rows = append(rows, dim("──"+title+strings.Repeat("─", max(0, s.width-2-ansi.StringWidth(title)))))
	for y := s.paneHeight() + 1; len(rows) < s.queueHeight; y++ {
		text := ""
		if l := s.queueAt(y); l != nil {
			text = l.text
			if l.send != nil {
				arrow := "\x1b[33m↑\x1b[m"
				if s.hoverY == y {
					arrow = "\x1b[33;1;7m↑\x1b[m"
				}
				text = " " + arrow + " " + text
			}
		}
		rows = append(rows, fit([]string{text}, 0, s.width))
	}
	return rows
}
