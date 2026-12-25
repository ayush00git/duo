# duo

Claude Code and Codex, side by side in one terminal. Both are the real apps, with their own input boxes and commands, and they can message each other.

![duo running Claude Code on the left and Codex on the right](docs/screenshot.png)

## Install

You need [Go](https://go.dev/dl/), and [Claude Code](https://code.claude.com/docs) and [Codex](https://github.com/openai/codex) installed and logged in.

```sh
git clone https://github.com/ayush00git/duo.git
cd duo
go install .
```

If `duo` is not found afterwards, add `$(go env GOPATH)/bin` to your `PATH`.

## Use

```sh
cd your-project
duo
```

A new folder asks once whether you trust it. Your answer covers both apps.

| Key | Action |
| --- | --- |
| click or `ctrl+]` | switch side |
| `ctrl+q` | quit both |

Type to either one. To make them work together, just say so, for example "ask Codex to review this". The message shows up in the other app's chat, and the answer comes back the same way.

A message waits while you have unsent text in the other app's input box, or while that app is asking you for permission.

### Picking up where you left off

```sh
duo --continue   # open the last session in this folder
duo --resume     # choose one from a list
```

Both open Claude and Codex with the two chats that were side by side, also if you changed chats on the way with `/clear`, `/new` or `/resume`. A side you didn't use starts with a new chat.

Your chats stay in `claude --resume` and `codex resume` as well.

### Reading each other's screen

Claude and Codex can also look at each other's side, without interrupting it. Ask Claude "do you agree with what Codex just said?" and it reads Codex's screen before it answers. It works the other way round too.

They see what is visible at that moment, so if you mean something further up, scroll to it first.

### Knowing who needs you

When you are in another window or tab, duo sends you a notification as soon as Claude or Codex finishes or needs an answer, with a short summary:

> **>_ Codex needs you**
> Approval requested: touch made.txt

While you are in duo there are no notifications. If the side you are not on is waiting for you, the bottom line says so.

This works in terminals that can show notifications, such as Ghostty, iTerm2, kitty and WezTerm.
