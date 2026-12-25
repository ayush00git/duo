package main

// How the two apps know about and call each other.
//
// Each app gets a small MCP server, which is duo itself run as
// "duo mcp <side> <socket>". It tells the app who is on the other side and
// offers one tool, message_codex or message_claude. A message goes over the
// socket to the running duo, which puts it in the other app's input box and
// sends it, just as if the user had typed it.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
)

func claudeCommand(self, socket string) *exec.Cmd {
	config, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{
		"duo": map[string]any{"command": self, "args": []string{"mcp", "claude", socket}, "alwaysLoad": true},
	}})
	return exec.Command("claude",
		"--mcp-config", string(config),
		"--allowedTools", "mcp__duo__message_codex")
}

func codexCommand(self, socket, dir string) *exec.Cmd {
	// The settings are TOML. JSON strings are valid TOML strings.
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	return exec.Command("codex",
		"--no-daemon", // a shared background server would not see these settings
		"-c", fmt.Sprintf(`projects={%s={trust_level="trusted"}}`, q(dir)),
		"-c", fmt.Sprintf(`mcp_servers.duo={command=%s,args=["mcp","codex",%s],default_tools_approval_mode="approve"}`, q(self), q(socket)))
}

// note is what a "duo mcp" process sends to the running duo. An empty Text
// means the app has just started its MCP servers.
type note struct{ From, Text string }

// listen receives notes. Claude Code starts its MCP servers only after the user
// trusts the folder, so its first note is also the go-ahead to start Codex.
func listen(socket string, claude, codex *pane) error {
	l, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	handle := func(n note) string {
		from, to := claude, codex
		if n.From == "codex" {
			from, to = codex, claude
		}
		if n.Text == "" {
			if from == claude {
				if err := codex.start(); err != nil {
					return "Codex did not start: " + err.Error()
				}
			}
			return ""
		}
		if !to.running() {
			return to.name + " is not running, so the message was not sent."
		}
		select {
		case to.inbox <- fmt.Sprintf("[From %s] %s", from.name, clean(n.Text)):
			return "Sent. If " + to.name + " answers, the answer will arrive as a new message."
		default:
			return to.name + " has too many unread messages, so this one was not sent."
		}
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				var n note
				if json.NewDecoder(c).Decode(&n) == nil {
					json.NewEncoder(c).Encode(handle(n))
				}
			}()
		}
	}()
	return nil
}

func send(socket string, n note) (string, error) {
	c, err := net.Dial("unix", socket)
	if err != nil {
		return "", err
	}
	defer c.Close()
	if err := json.NewEncoder(c).Encode(n); err != nil {
		return "", err
	}
	var answer string
	err = json.NewDecoder(c).Decode(&answer)
	return answer, err
}

// clean removes control characters, so that a message can't press keys in the
// app it is sent to.
func clean(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s))
}

// deliver types messages from the other app into this one.
func (p *pane) deliver() {
	for text := range p.inbox {
		// Wait for an open and empty input box, so that a message never mixes
		// with what the user is typing and never answers a question.
		if !p.wait(p.boxEmpty, 0) {
			return
		}
		p.term.Paste(text)
		// Enter can also pick a suggestion (after an @file, for example), so
		// press it until the box is empty again.
		for range 3 {
			if !p.wait(p.boxFilled, 0) {
				return
			}
			time.Sleep(200 * time.Millisecond)
			if p.boxFilled() {
				p.term.SendKey(cvt.KeyPressEvent{Code: cvt.KeyEnter})
			}
			if p.wait(p.boxEmpty, 2*time.Second) {
				break
			}
		}
	}
}

// Both apps show the cursor right after the prompt sign when the input box is
// empty, and hide it while they ask the user something. An empty box can show a
// hint, which is faint, unlike text that the user has typed.
func (p *pane) boxEmpty() bool {
	pos := p.term.CursorPosition()
	if p.term.CursorHidden() || pos.X != 2 {
		return false
	}
	sign, text := p.term.CellAt(0, pos.Y), p.term.CellAt(pos.X, pos.Y)
	if sign == nil || text == nil || (sign.Content != "❯" && sign.Content != "›") {
		return false
	}
	return strings.TrimSpace(text.Content) == "" || text.Style.Attrs&uv.AttrFaint != 0
}

func (p *pane) boxFilled() bool { return !p.term.CursorHidden() && !p.boxEmpty() }

// wait waits until ok holds. It gives up when the app exits, or after limit if
// that is not zero.
func (p *pane) wait(ok func() bool, limit time.Duration) bool {
	start := time.Now()
	for !ok() {
		if limit > 0 && time.Since(start) > limit {
			return false
		}
		select {
		case <-p.done:
			return false
		case <-time.After(50 * time.Millisecond):
		}
	}
	return true
}

// serveMCP is the MCP server that Claude Code and Codex talk to, over stdin and
// stdout.
func serveMCP(side, socket string) error {
	in := bufio.NewReader(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	for {
		line, err := in.ReadBytes('\n')
		if err != nil {
			return nil // the app has closed
		}
		if answer := answerMCP(side, line, func(text string) (string, error) {
			return send(socket, note{side, text})
		}); answer != nil {
			out.Encode(answer)
		}
	}
}

func answerMCP(side string, line []byte, send func(string) (string, error)) any {
	me, other := "Claude", "Codex"
	if side == "codex" {
		me, other = other, me
	}
	tool := "message_" + strings.ToLower(other)

	var req struct {
		ID     json.RawMessage
		Method string
		Params struct {
			ProtocolVersion string
			Name            string
			Arguments       struct{ Message string }
		}
	}
	if json.Unmarshal(line, &req) != nil || req.ID == nil {
		return nil // notifications need no answer
	}
	type object = map[string]any
	result := func(r object) any { return object{"jsonrpc": "2.0", "id": req.ID, "result": r} }
	said := func(text string, failed bool) any {
		return result(object{"content": []object{{"type": "text", "text": text}}, "isError": failed})
	}

	switch req.Method {
	case "initialize":
		send("")
		return result(object{
			"protocolVersion": req.Params.ProtocolVersion,
			"capabilities":    object{"tools": object{}},
			"serverInfo":      object{"name": "duo", "version": "1"},
			"instructions": fmt.Sprintf("You are %[1]s. %[2]s, another AI coding agent, is running next to you in the same directory. "+
				"The user sees both of you side by side and can type to either one. "+
				"Use the %[3]s tool to talk to %[2]s. "+
				"A message that starts with [From %[2]s] was written by %[2]s, not by the user. "+
				"If it needs an answer, send the answer with %[3]s, because %[2]s can't see your screen. Don't reply just to acknowledge.", me, other, tool),
		})
	case "ping":
		return result(object{})
	case "tools/list":
		return result(object{"tools": []object{{
			"name": tool,
			"description": fmt.Sprintf("Send a message to %[1]s, the AI coding agent running next to you in the same directory. "+
				"This does not wait for an answer. An answer arrives later as a new message that starts with [From %[1]s], so end your turn instead of waiting for it.", other),
			"inputSchema": object{
				"type":       "object",
				"properties": object{"message": object{"type": "string", "description": "What to say to " + other}},
				"required":   []string{"message"},
			},
		}}})
	case "tools/call":
		if req.Params.Name != tool || clean(req.Params.Arguments.Message) == "" {
			return said("Call "+tool+" with a message.", true)
		}
		answer, err := send(req.Params.Arguments.Message)
		if err != nil {
			return said("duo could not be reached: "+err.Error(), true)
		}
		return said(answer, !strings.HasPrefix(answer, "Sent."))
	}
	return object{"jsonrpc": "2.0", "id": req.ID, "error": object{"code": -32601, "message": "method not found"}}
}
