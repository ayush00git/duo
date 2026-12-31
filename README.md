# duo

Claude Code and Codex, side by side in one terminal. Both are the real apps, with their own input boxes and commands, and they can message each other.

![duo running Claude Code on the left and Codex on the right](docs/screenshot.png)

## Install

You need [Claude Code](https://code.claude.com/docs) and [Codex](https://github.com/openai/codex) installed and logged in.

```sh
brew install ayush00git/tap/duo
```

Or with [Go](https://go.dev/dl/):

```sh
go install github.com/ayush00git/duo@latest
```

If `duo` is not found after that, add `$(go env GOPATH)/bin` to your `PATH`.

There are also downloads for macOS and Linux on the [releases page](https://github.com/ayush00git/duo/releases).

## Use

Go to your project and start duo:

| Command | Action |
| --- | --- |
| `duo` | start a new session |
| `duo --continue` | open the last session in this folder |
| `duo --resume` | choose a session from a list |
| `duo --join="name"` | open a Claude Code or Codex chat that you started without duo |

A new folder asks once whether you trust it. Your answer covers both apps.

An earlier session brings back the two chats that were side by side, even if you switched chats with `/clear`, `/new` or `/resume`. Your chats also stay in `claude --resume` and `codex resume`.

To bring Codex into a chat with Claude Code, or the other way round, exit the app and join the chat by its name or ID. The other app starts next to it and can read what was said before. `duo --join` without a name lists the chats in this folder.

| Key | Action |
| --- | --- |
| click or `ctrl+]` | switch side |
| drag the line | make one side wider |
| `ctrl+\` | zoom: one side in full width, or back to both |
| `ctrl+6` | type to both, or back to one |
| `ctrl+2` | check each other's work, on or off |
| `ctrl+q` | quit both |

## Features

### They talk to each other

Just say so, for example "ask Codex to review this". The message shows up in the other app's chat, and the answer comes back the same way.

A message waits until the other app's input box is open and empty, so it never mixes with your own text or answers a question for you.

The bottom line tells you when a message is waiting. Click it to see the queue, and click the arrow next to a message to send it right away. What you have typed stays in the input box.

### They check each other's work

Press `ctrl+2`, and nothing leaves unchecked: when Claude has changed files, Codex reviews the changes and tells Claude what to fix. It works the other way round too.

- Only changes are reviewed, not answers.
- There is one review and one round of fixes, then it is your turn again.
- A review waits until both are done, so it never interrupts their work.

It is off when duo starts, and needs a git repository.

### They read each other's chat

Ask Claude "do you agree with what Codex just said?" and it reads Codex's chat before it answers, without interrupting it. It works the other way round too.

They get the latest messages in full and what is on the screen right now, and can go back to earlier messages when they need to.

### They share the credit

duo asks both apps to name Claude and Codex as co-authors on each commit.

### Type to both at once

Press `ctrl+6` and what you type goes into both input boxes as you type it. Claude and Codex get the same question at the same time, so you can compare two independent answers.

While one of them is asking you something, only the side you are on gets your keys, so you can't approve anything by accident.

### Notifications

When you are in another window or tab, duo tells you when Claude or Codex finishes or needs an answer, with a short summary:

> **>_ Codex needs you**
>
> Approval requested: touch made.txt

While you are in duo, the bottom line shows if the other side is waiting for you.

This needs a terminal that can show notifications, such as Ghostty, iTerm2, kitty or WezTerm.

## License

[Apache 2.0](LICENSE)
