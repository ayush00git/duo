package main

// How one app reads the other's chat, further back than its screen shows.
//
// Both apps save every message as a line of JSON. The format is their own and
// can change, so when nothing can be read there the screen has to do.

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
)

type message struct {
	user bool // written by the user, not by the app
	text string
}

const (
	pageSize    = 10_000 // characters that one read returns, but always a whole message
	messageSize = 30_000 // more than this is no answer but pasted data, which gets cut
)

// read is what the other app gets to see: the end of the chat and the screen, or
// only the messages before the one with the given number.
func (p *pane) read(chat []message, before int) string {
	screen := p.name + "'s screen right now. Text in its input box has not been sent.\n\n" + p.text()
	if len(chat) == 0 {
		return screen
	}
	end := len(chat)
	if before > 0 {
		end = min(end, before-1)
	}
	var list []string
	start := end
	for size := 0; start > 0; start-- {
		m := chat[start-1]
		if size += len(m.text); size > pageSize && start < end {
			break
		}
		from := p.name
		if m.user {
			from = "User"
		}
		text := []rune(m.text)
		if len(text) > messageSize {
			text = append(text[:messageSize], []rune("\n[the rest is too long to show]")...)
		}
		list = append(list, fmt.Sprintf("[%d] %s: %s", start, from, string(text)))
	}
	slices.Reverse(list)
	head := fmt.Sprintf("Messages in %s's chat with the user: %d.", p.name, len(chat))
	if start > 0 {
		head += fmt.Sprintf(" For the ones before number %d, call read_%s with before=%d.", start+1, strings.ToLower(p.name), start+1)
	}
	text := strings.Join(append([]string{head}, list...), "\n\n")
	if before > 0 {
		return text
	}
	return text + "\n\n---\n\n" + screen
}

// claudeMessages reads a chat of Claude Code. Each line names the one before it.
// Messages that the user has undone are still in the file, but nothing leads
// back to them from the last line.
func claudeMessages(file string) []message {
	type entry struct {
		Type, UUID       string
		Parent           string `json:"parentUuid"`
		Before           string `json:"logicalParentUuid"` // instead of Parent, after Claude has shortened its memory
		IsSidechain      bool   // a subagent's
		IsMeta           bool   // not shown to the user, like the next one
		IsCompactSummary bool
		Message          struct{ Content json.RawMessage }
	}
	data, _ := os.ReadFile(file)
	entries := map[string]*entry{}
	var last *entry
	for line := range bytes.Lines(data) {
		e := &entry{}
		json.Unmarshal(line, e)
		if e.UUID == "" || e.IsSidechain {
			continue
		}
		entries[e.UUID] = e
		if e.Type == "user" || e.Type == "assistant" {
			last = e
		}
	}
	var chat []message
	for e := last; e != nil; e = entries[cmp.Or(e.Parent, e.Before)] {
		delete(entries, e.UUID) // so that this always ends
		if text := messageText(e.Message.Content); text != "" && !e.IsMeta && !e.IsCompactSummary {
			chat = append(chat, message{user: e.Type == "user", text: text})
		}
	}
	slices.Reverse(chat)
	return chat
}

// codexMessages reads a chat of Codex. When the user undoes messages or makes a
// fork, the chat goes on in a new file, which names the file before it and up to
// where that one still counts.
func codexMessages(id string) []message {
	files := codexFiles("*-" + id + "*")
	var chat []message
	end := math.MaxInt
	for len(files) > 0 {
		data, _ := os.ReadFile(files[len(files)-1])
		files = nil
		next := end
		var part []message
		for line := range bytes.Lines(data) {
			var e struct {
				Ordinal int
				Payload struct {
					Type string
					Base struct {
						File string `json:"thread_id"` // its name ends with this
						End  int    `json:"end_ordinal_exclusive"`
					} `json:"history_base"`
					Item struct {
						Type    string
						Content json.RawMessage
					}
				}
			}
			json.Unmarshal(line, &e)
			if base := e.Payload.Base; base.File != "" {
				files, next = codexFiles("*"+base.File), min(end, base.End)
			}
			user := e.Payload.Item.Type == "UserMessage"
			if e.Payload.Type != "item_completed" || !user && e.Payload.Item.Type != "AgentMessage" {
				continue
			}
			if text := messageText(e.Payload.Item.Content); text != "" && e.Ordinal < end {
				part = append(part, message{user, text})
			}
		}
		chat, end = append(part, chat...), next
	}
	return chat
}

// messageText returns the text of a message, which is either a string or a list
// of parts. Parts that are not text, like pictures and commands, are left out.
func messageText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) != nil {
		var parts []struct{ Text string }
		json.Unmarshal(content, &parts)
		for _, part := range parts {
			text += part.Text + "\n"
		}
	}
	return strings.TrimSpace(text)
}
