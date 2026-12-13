# qubike

A local AI assistant for quantum computing research. It runs on **any model served by your local [Ollama](https://ollama.com)**, on your own PC, next to the quantum simulators.
It is written in Go with no dependencies outside the standard library.

Today it is a terminal coding agent in the spirit of Claude Code. The research tools (experiments, plots, a run log, papers) are being built: see the [plan](docs/PLAN.md) and the [phase 1 specification](docs/specs/phase1.md).

The name: qubit + bike. Research as a ride for two, you and the AI.

```
✻ qubike v0.1.0 — local AI for quantum research
  model: qwen2.5-coder:7b (native tools)  ·  ollama: http://localhost:11434

> make hello.py that prints hi and run it

● write(hello.py (2 lines))
    + print('hi')
  Allow write? [y]es / [a]lways (this session) / [n]o: y
  ⎿ Created hello.py (12 bytes)

● bash(python3 hello.py)
  Allow bash? [y]es / [a]lways (this session) / [n]o: a
  ⎿ hi

Created `hello.py` and ran it: it prints **hi**.
```

## Setup

You need Go (1.22+), git, and [Ollama](https://ollama.com) with at least one model.

**[docs/SETUP.md](docs/SETUP.md)** has a guide for each system (Windows, WSL, macOS, Linux, phone). On Windows, one script, `scripts\pc-start.ps1`, installs whatever is missing and starts everything: Ollama with the model, qubike, the quantum computing environment, Tailscale and WSL for phone access.

### Linux / macOS

On macOS, get Go and Ollama from their websites or with Homebrew (`brew install go ollama`).

```sh
# 1. Get and build qubike
git clone https://github.com/stoilov/qubike
cd qubike
go build -o qubike ./cmd/qubike        # or: go install github.com/stoilov/qubike/cmd/qubike@latest

# 2. Start Ollama, with its logs in a file so they don't mix with qubike's output
ollama serve > ~/ollama.log 2>&1 &   # skip if Ollama already runs as a service / desktop app
ollama pull qwen2.5-coder:7b         # any model works; this one is a good start

# 3. Run qubike inside the project you want to work on
cd ~/my-project
~/qubike/qubike -m qwen2.5-coder:7b
```

### Windows

The quickest way is the setup script, which installs what is missing (Ollama, Git for Windows, Go, Python, Tailscale) and builds qubike. In PowerShell or Windows Terminal:

```powershell
git clone https://github.com/stoilov/qubike
cd qubike
powershell -ExecutionPolicy Bypass -File scripts\pc-start.ps1 -Model qwen2.5-coder:7b -SkipWSL

cd ~\my-project
qubike          # in a new terminal
```

Or by hand: install [Go](https://go.dev/dl/), [Git for Windows](https://git-scm.com) (qubike runs commands in its Git Bash) and [Ollama for Windows](https://ollama.com/download), then `go build -o qubike.exe ./cmd/qubike`.

- Run qubike in **Windows Terminal or PowerShell**, not in the Git Bash window (mintty): mintty does not give programs a real console, so qubike would not see your keyboard as a terminal.
- qubike uses Git Bash even if WSL is installed, so commands run on Windows, not inside Linux. The model is told to use `python` (not `python3`).
- Conversations are saved under `%LOCALAPPDATA%\qubike`.

### Android phone

The phone is only a screen: qubike, the model and all code run on the PC. Install [Termux from F-Droid](https://f-droid.org/packages/com.termux/) (the Play Store version is outdated), then connect to a qubike session on the PC with `mosh` and `tmux`. The session keeps running when the phone sleeps or loses the connection. Step-by-step instructions are in [docs/SETUP.md](docs/SETUP.md#using-the-phone-android-termux).

### Ollama logs

Ollama prints a log line for every request (`slot …`, `[GIN] … POST "/api/chat"`). If it runs in the same terminal as qubike, these lines get mixed into qubike's output. Either send them to a file as above (`tail -f ~/ollama.log` to watch it), or run `ollama serve` in a separate terminal or Termux session. qubike shows the useful numbers itself in the line after each answer: tokens, speed, time and context use.

### Stopping and unloading

```sh
/exit                              # in qubike (or Ctrl+D, or Ctrl+C twice)
ollama ps                          # which models are loaded
ollama stop qwen2.5-coder:1.5b     # unload a model from memory now
pkill ollama                       # stop the Ollama server
```

- Ollama keeps a model loaded for 5 minutes after the last request. Start the server with `OLLAMA_KEEP_ALIVE=1m ollama serve …` for a shorter time, or `OLLAMA_KEEP_ALIVE=0` to unload right after every answer (each message then reloads it, which takes a few seconds).
- `ollama rm <model>` deletes a model you no longer need and frees its disk space.
- On a phone: generating answers keeps the CPU busy and drains the battery fast. When you're done, stop Ollama, `exit` Termux, and tap **Exit** on the Termux notification so nothing keeps running.

### Ollama on another machine

Ollama can also run on another machine (e.g. a PC with a GPU): point qubike at it with `--host 192.168.1.50:11434` or `OLLAMA_HOST`. The tools still act on the machine where qubike runs.

## Usage

```sh
qubike                         # interactive session in the current directory
qubike -m llama3.1:8b          # pick a model (remembered for next time)
qubike "explain this repo"     # interactive, starting with a prompt
qubike -c                      # continue the last conversation in this folder
qubike -r                      # pick an earlier conversation to resume
qubike -p "fix the failing test" --yes      # one-shot, non-interactive
cat err.log | qubike -p "why does this fail?"
```

| Flag | Meaning |
|------|---------|
| `-m`, `-model` | Ollama model to use (default: last used, or pick from a list) |
| `-host` | Ollama URL (default `$OLLAMA_HOST` or `http://localhost:11434`) |
| `-ctx` | context window (`num_ctx`) sent to Ollama, default 16384 (capped at the model's maximum) |
| `-p` | run one prompt and exit |
| `-yes` | approve all tool calls without asking |
| `-text-tools` | force text-based tool calling |
| `-small auto\|on\|off` | small-model mode (default: on for models under 5B) |
| `-max-steps` | max model calls per prompt (default 60) |
| `-c`, `-continue` | resume the most recent conversation in this folder |
| `-r`, `-resume` | choose an earlier conversation in this folder to resume |
| `-no-save` | don't save the conversation |
| `-no-stats` | don't print the stats line after answers |

### Slash commands

| Command | |
|---|---|
| `/model [name]` | switch model; with no name, pick from the installed models |
| `/models` | list installed models |
| `/clear` | start a new conversation (the current one stays saved) |
| `/remember <note>` | save a note to this project's memory |
| `/memory` | show this project's memory and where the file is |
| `/resume [n]` | list this folder's saved conversations and resume one |
| `/compact [focus]` | summarize the conversation to free context (also done automatically at 80% full) |
| `/status` | model, context usage and settings |
| `/ctx [tokens]` | show or set `num_ctx` (e.g. `/ctx 32k`) |
| `/init` | have the agent write an `AGENTS.md` describing the project |
| `/tools` | list tools |
| `/yolo` | toggle auto-approve |
| `/stats` | toggle the stats line after answers |
| `/think` | toggle showing model reasoning |
| `/textmode` | toggle text-based tool calling |
| `/smallmode` | toggle small-model mode |
| `/help`, `/exit` | |

Other input:
- `!cmd` runs a shell command yourself; its output is added to the conversation.
- End a line with `\` to continue typing on the next line.
- Ctrl+C interrupts the model. Press it twice at the prompt, or Ctrl+D, to quit.

### Tools

| Tool | Permission | |
|---|---|---|
| `read` | auto | read a file with line numbers (offset/limit) |
| `ls`, `glob`, `grep` | auto | explore the project (skips `.git`, `node_modules`, …) |
| `edit` | ask | exact string replacement, shown as a diff |
| `write` | ask | create or overwrite a file, shown as a diff |
| `bash` | ask | run a shell command; timeout 120s by default |
| `web_fetch` | ask | read a web page as plain text (HTML stripped, capped at 20,000 characters) |
| `web_search` | ask | search Wikipedia (articles with their opening paragraphs), GitHub repositories, or the whole web through the Brave Search API |

`web_search` needs no setup for Wikipedia and GitHub. For general web search, get a Brave Search API key (https://brave.com/search/api/) and set `BRAVE_API_KEY`; the model then searches the web by default. Setting `GITHUB_TOKEN` is optional and raises GitHub's rate limit.

### Project folder

The folder you start qubike in is the *project folder*:
- Approval prompts show the full path of the file being changed.
- Writing or editing a file **outside** the project folder is flagged with a warning and always asks for approval, even with `--yes`, `/yolo` or an earlier "always". In non-interactive runs it is refused.
- A `cd` in the bash tool persists only within the project folder. A `cd` that leaves the folder applies to that one command only, so later relative paths can't end up somewhere else.

### Saved conversations

Every conversation is saved after each answer to `~/.local/share/qubike/sessions/<folder>/` (or under `$XDG_DATA_HOME`), one JSON file per conversation, grouped by project folder.

- `qubike -c` continues where you left off; `qubike -r` or `/resume` lets you choose. Works with `-p` too: `qubike -c -p "now run the tests"`.
- The conversation is restored exactly (including tool results), while the system prompt and the project's `AGENTS.md` are rebuilt from the current state. The current model is used, even if the conversation started with a different one.
- Approvals given with "always" and `/yolo` are not restored. Each run asks again.

### Project instructions

If the project folder has `AGENTS.md` (or else `CLAUDE.md`), it is added to the system prompt. This file is in the repository and shared with everyone; `/init` writes one for you.

### Memory

Each project folder also has a personal `MEMORY.md`, loaded into every session alongside `AGENTS.md`. It is stored in `~/.local/share/qubike/memory/<folder>/MEMORY.md`, outside the repository, so it's never committed.

- Add notes with `/remember <note>`, e.g. how to run the tests, conventions, or corrections you'd otherwise repeat.
- `/memory` shows the notes and the file's path. Edit or prune it with any editor.
- Up to about 6,000 characters are loaded. If the file is larger, the oldest notes are left out.

## Works with any model

- Models that support Ollama's native tool calling (qwen2.5/3, llama3.1+, mistral, …) use it.
- Other models are detected from `/api/show` capabilities, or from the "does not support tools" error, and switch to **text-based tool calling**.
  In that mode the tools are described in the prompt and the model writes `<tool_call>{…}</tool_call>` blocks, which qubike parses.
  Calls that models write as plain JSON or in fenced code blocks are also parsed, even in native mode.
- **Small-model mode** is on automatically for models under 5B parameters. Ollama constrains each reply to one JSON object: a tool call whose arguments match the tool's schema, or the final answer. The first step of each turn must use a tool, because small models otherwise answer from guesses. This avoids broken JSON, invented tool names and dropped calls. Turn it on or off with `-small on|off` or `/smallmode`.
- `<think>` reasoning is displayed dimmed and is not kept in the history.
- Tool calls written in slightly broken JSON are repaired: Python `"""` strings, raw newlines inside strings, trailing commas. Calls that still can't be read are reported back to the model ("nothing was executed"), so it retries instead of claiming it made a change. Code blocks only count as calls when they name one of qubike's tools, so example JSON in an answer is never executed.
- A loop guard stops the turn if the model repeats an identical tool call.
- After each answer a dimmed line shows output tokens, generation speed, time and context use, e.g. `169 tokens · 25.6 tok/s · 7.1s · context ~2.4K / 16K (14%)`.
- Ollama's default context (2–4K) is too small for agent work, so qubike requests 16K by default. Raise it with `/ctx` if your hardware allows.

Config is stored in `~/.config/qubike/config.json`.

## Development

```sh
go test ./...
```

### Measuring tool use with real models

`qubike-eval` runs the agent against an Ollama model on a few fixed tasks (create a file, run a command, read a file, edit a file, a two-step task). Every run gets a fresh temporary folder and auto-approved tools. It checks the result on disk and in the answer, and prints success counts per model:

```sh
go run ./cmd/qubike-eval -models qwen2.5-coder:1.5b,qwen3:1.7b -runs 3 -v
```

Use it to check whether a change to prompts or tool calling actually helps.

Layout:
- `cmd/qubike`: entry point and flags
- `internal/ollama`: streaming HTTP client for `/api/chat`, `/api/tags` and `/api/show`
- `internal/agent`: the model ↔ tool loop, system prompt, text tool-call parser, compaction
- `internal/tools`: the bash/read/write/edit/glob/grep/ls tools
- `internal/ui`: terminal rendering, permission prompts, REPL and slash commands
