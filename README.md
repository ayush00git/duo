# duo

Claude Code and Codex, side by side in one terminal. Both are the real apps, with their own input boxes and commands, and they can message each other.

![duo running Claude Code on the left and Codex on the right](docs/screenshot.png)

## Install

You need [Go](https://go.dev/dl/), and [Claude Code](https://code.claude.com/docs) and [Codex](https://github.com/openai/codex) installed and logged in.

```sh
go install github.com/ayush00git/duo@latest
```

If `duo` is not found afterwards, add `$(go env GOPATH)/bin` to your `PATH`.

## Use

Go to your project and start duo:

| Command | Action |
| --- | --- |
| `duo` | start a new session |
| `duo --continue` | open the last session in this folder |
| `duo --resume` | choose a session from a list |

A new folder asks once whether you trust it. Your answer covers both apps.

An earlier session brings back the two chats that were side by side, even if you switched chats with `/clear`, `/new` or `/resume`. Your chats also stay in `claude --resume` and `codex resume`.

| Key | Action |
| --- | --- |
| click or `ctrl+]` | switch side |
| `ctrl+\` | zoom: one side in full width, or back to both |
| `ctrl+6` | ask both |
| `ctrl+q` | quit both |

## Features

### They talk to each other

Just say so, for example "ask Codex to review this". The message shows up in the other app's chat, and the answer comes back the same way.

### They see each other's screen

Ask Claude "do you agree with what Codex just said?" and it looks at Codex's side before it answers, without interrupting it. It works the other way round too.

They see what is visible at that moment, so scroll to the part you mean first.

### Ask both at once

Press `ctrl+6` and type once. Claude and Codex get the same question at the same time, so you can compare two independent answers.

A message never mixes with your own text and never answers a question for you: it waits until the app's input box is open and empty.

### Notifications

When you are in another window or tab, duo tells you when Claude or Codex finishes or needs an answer, with a short summary:

> **>_ Codex needs you**
>
> Approval requested: touch made.txt

While you are in duo, the bottom line shows if the other side is waiting for you.

This needs a terminal that can show notifications, such as Ghostty, iTerm2, kitty or WezTerm.
