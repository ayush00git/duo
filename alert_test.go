package main

import (
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

func TestReadHook(t *testing.T) {
	for in, want := range map[string]note{
		`{"hook_event_name":"Stop","last_assistant_message":"All good."}`: {Alert: "All good."},
		`{"hook_event_name":"Stop"}`:                                      {Alert: "Done"},
		`{"hook_event_name":"PermissionRequest","tool_name":"Bash","tool_input":{"command":"rm x","description":"Delete x"}}`:                             {Alert: "Wants to use Bash: rm x", Asks: true},
		`{"hook_event_name":"PermissionRequest","tool_name":"Edit","tool_input":{"file_path":"/a/b.go","old_string":"x"}}`:                                {Alert: "Wants to use Edit: /a/b.go", Asks: true},
		`{"hook_event_name":"PermissionRequest","tool_name":"mcp__x__y","tool_input":{"n":1}}`:                                                            {Alert: "Wants to use mcp__x__y", Asks: true},
		`{"hook_event_name":"PermissionRequest","tool_name":"ExitPlanMode","tool_input":{"plan":"..."}}`:                                                  {Alert: "The plan is ready for you to review", Asks: true},
		`{"hook_event_name":"PermissionRequest","tool_name":"AskUserQuestion","tool_input":{"questions":[{"question":"Tabs or spaces?"}]}}`:               {Alert: "Tabs or spaces?", Asks: true},
		`{"hook_event_name":"UserPromptSubmit","session_id":"1","transcript_path":"/c/1.jsonl","prompt":"fix it"}`:                                        {Chat: chat{"1", "fix it", "/c/1.jsonl"}},
		`{"hook_event_name":"SessionStart","source":"resume","session_id":"1","transcript_path":"/c/1.jsonl"}`:                                            {Chat: chat{"1", "", "/c/1.jsonl"}},
		`{"hook_event_name":"SessionStart","source":"clear","session_id":"2","transcript_path":"/c/2.jsonl"}`:                                             {Chat: chat{File: "/c/2.jsonl"}},
		`{"hook_event_name":"PostToolUse","tool_name":"Edit","tool_input":{"file_path":"/a/b.go"},"tool_response":{"filePath":"/a/b.go"}}`:                {Edited: []string{"/a/b.go"}},
		`{"hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{"command":"rm x"},"tool_response":{"bashEditDiff":{"changedFiles":["/a/x"]}}}`: {Edited: []string{"/a/x"}},
		`{"hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{"command":"ls"},"tool_response":{"stdout":"x"}}`:                               {Edited: []string{}},
	} {
		want.From = "claude"
		if got, err := readHook(strings.NewReader(in)); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got %+v, %v\nwant %+v", in, got, err, want)
		}
	}
}

func TestSummary(t *testing.T) {
	for in, want := range map[string]string{
		"Done": "Done",
		"I fixed **the bug** in `main.go`.\n\n- one\n- two":       "I fixed the bug in main.go.",
		"## Result\nAll tests pass.\n\nDetails here.":             "Result All tests pass.",
		"I changed three files.\n\nTests pass.\n\nShould I push?": "Should I push?",
		strings.Repeat("a", 200):                                  strings.Repeat("a", 159) + "…",
		"":                                                        "",
	} {
		if got := summary(in); got != want {
			t.Errorf("summary(%q) = %q, want %q", in, got, want)
		}
	}
}

// The hook command goes through a shell, so odd paths must survive it.
func TestClaudeHooksQuoting(t *testing.T) {
	stop := claudeHooks("echo", `/it's "a" $HOME/s`)["Stop"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)
	out, err := exec.Command("sh", "-c", stop["command"].(string)).Output()
	if want := "hook /it's \"a\" $HOME/s\n"; err != nil || string(out) != want {
		t.Errorf("got %q, %v, want %q", out, err, want)
	}
}
