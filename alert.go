package main

// How duo learns that an app has finished or needs the user.
//
// Codex sends terminal notifications for both. Claude Code's own ones say
// little and come late, so duo uses its hooks instead: they run
// "duo hook <socket>", which passes the news on to the running duo.

import (
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"time"
)

// alertMsg says that an app has finished its turn, or that it asks the user
// something.
type alertMsg struct {
	p    *pane
	text string
	asks bool
}

// claudeHooks is the part of Claude Code's settings that calls serveHook.
func claudeHooks(self, socket string) map[string]any {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	run := func(matcher string) any {
		return []any{map[string]any{"matcher": matcher, "hooks": []any{map[string]any{
			"type":    "command",
			"command": quote(self) + " hook " + quote(socket),
			"async":   true, // never slow Claude down
		}}}}
	}
	return map[string]any{
		"Stop": run(""), "PermissionRequest": run(""), // see alertMsg
		"SessionStart": run("resume|fork|clear"), "UserPromptSubmit": run(""), // see session.go
		"PostToolUse": run("Edit|Write|NotebookEdit|Bash"), // see check.go
	}
}

// serveHook reads what happened from Claude Code and tells the running duo.
func serveHook(in io.Reader, socket string) error {
	n, err := readHook(in)
	if err == nil {
		_, err = send(socket, n)
	}
	return err
}

func readHook(in io.Reader) (note, error) {
	var h struct {
		Event  string `json:"hook_event_name"`
		Source string
		Chat   string `json:"session_id"`
		File   string `json:"transcript_path"`
		Prompt string
		Last   string `json:"last_assistant_message"`
		Tool   string `json:"tool_name"`
		Input  struct {
			Command   string
			FilePath  string `json:"file_path"`
			Notebook  string `json:"notebook_path"`
			URL       string
			Questions []struct{ Question string }
		} `json:"tool_input"`
		Response struct {
			Diff struct {
				Files []string `json:"changedFiles"` // what a shell command changed, only known in some modes
			} `json:"bashEditDiff"`
		} `json:"tool_response"`
	}
	if err := json.NewDecoder(in).Decode(&h); err != nil {
		return note{}, err
	}
	if h.Event == "SessionStart" && h.Source == "clear" {
		return note{From: "claude", Chat: chat{File: h.File}}, nil // an empty chat, so without its ID
	}
	if h.Event == "SessionStart" || h.Event == "UserPromptSubmit" {
		return note{From: "claude", Chat: chat{ID: h.Chat, Title: summary(h.Prompt), File: h.File}}, nil
	}
	if h.Event == "PostToolUse" {
		files := append([]string{}, h.Response.Diff.Files...)
		if file := h.Input.FilePath + h.Input.Notebook; file != "" {
			files = append(files, file)
		}
		return note{From: "claude", Edited: files}, nil
	}
	n := note{From: "claude", Alert: h.Last, Asks: h.Event == "PermissionRequest"}
	if n.Asks {
		n.Alert = "Wants to use " + h.Tool
		switch i := h.Input; {
		case len(i.Questions) > 0:
			n.Alert = i.Questions[0].Question
		case h.Tool == "ExitPlanMode":
			n.Alert = "The plan is ready for you to review"
		case i.Command+i.FilePath+i.URL != "":
			n.Alert += ": " + i.Command + i.FilePath + i.URL
		}
	}
	if n.Alert == "" {
		n.Alert = "Done"
	}
	return n, nil
}

// asking reports whether the app shows a question. Both apps hide the cursor
// for that, and show it in the input box at all other times.
func (p *pane) asking() bool { return p.running() && p.term.CursorHidden() }

// claudeAlert passes on news from Claude's hooks. A permission request can also
// be settled without the user, so wait for the question to really show up.
func (p *pane) claudeAlert(text string, asks bool) {
	if !asks || p.wait(p.asking, 3*time.Second) {
		p.notify(alertMsg{p, text, asks})
	}
}

// codexAlert passes on a notification from Codex, which doesn't say what kind
// it is: it is a question if one shows up on the screen.
func (p *pane) codexAlert(text string) {
	p.notify(alertMsg{p, text, p.wait(p.asking, time.Second)})
}

var (
	markdown   = regexp.MustCompile("(?m)^\\s*(#+|[-*>]|```.*)\\s*|[*`]+")
	paragraphs = regexp.MustCompile(`\n\s*\n`)
)

// summary shortens an app's message for a notification. If the message ends
// with a question then that is what the app needs, otherwise the first
// paragraph says it best.
func summary(text string) string {
	all := paragraphs.Split(strings.TrimSpace(text), -1)
	pick := all[0]
	if last := all[len(all)-1]; strings.HasSuffix(last, "?") {
		pick = last
	}
	short := []rune(strings.Join(strings.Fields(markdown.ReplaceAllString(pick, "")), " "))
	if len(short) > 160 {
		return strings.TrimSpace(string(short[:159])) + "…"
	}
	return string(short)
}
