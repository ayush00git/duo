package main

import (
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
)

// newAskBox returns the input box for asking both apps the same thing.
func newAskBox() textarea.Model {
	box := textarea.New()
	box.SetPromptFunc(3, func(line textarea.PromptInfo) string {
		if line.LineNumber == 0 {
			return " ❯ "
		}
		return "   "
	})
	box.Placeholder = "Ask Claude and Codex the same thing"
	box.ShowLineNumbers = false
	box.SetVirtualCursor(false)
	box.DynamicHeight = true
	box.MinHeight, box.MaxHeight = 1, 8 // rows on the screen
	box.MaxContentHeight = 10000        // rows in total, scrolling
	box.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("shift+enter", "alt+enter", "ctrl+j"))
	box.Focus()
	return box
}

// askKey handles a key or a paste while the box is open. The text is delivered
// like a message from the other app: only into an open and empty input box, so
// it can't answer a question or mix with a draft. See deliver.
func (s *screen) askKey(msg tea.Msg) tea.Cmd {
	if press, ok := msg.(tea.KeyPressMsg); ok {
		switch press.String() {
		case "esc":
			s.asking = false
			return nil
		case "enter":
			if text := clean(s.ask.Value()); text != "" {
				for _, p := range s.panes {
					select {
					case p.inbox <- text:
					default: // far too many messages are waiting already
					}
				}
				s.ask.Reset()
			}
			s.asking = false
			return nil
		}
	}
	var cmd tea.Cmd
	s.ask, cmd = s.ask.Update(msg)
	return cmd
}
