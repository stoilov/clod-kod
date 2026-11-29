# clod

A terminal coding agent in the spirit of Claude Code. It runs on **any model served by your local [Ollama](https://ollama.com)**.
It is written in Go with no dependencies outside the standard library.

```
✻ clod v0.1.0 — a terminal coding agent for local models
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

## Install

```sh
go install github.com/stoilov/clod-kod/cmd/clod@latest
# or from a checkout:
go build -o clod ./cmd/clod
```

You need Ollama running (`ollama serve`) and at least one model pulled, for example `ollama pull qwen2.5-coder:7b`.

## Usage

```sh
clod                         # interactive session in the current directory
clod -m llama3.1:8b          # pick a model (remembered for next time)
clod "explain this repo"     # interactive, starting with a prompt
clod -p "fix the failing test" --yes      # one-shot, non-interactive
cat err.log | clod -p "why does this fail?"
```

| Flag | Meaning |
|------|---------|
| `-m`, `-model` | Ollama model to use (default: last used, or pick from a list) |
| `-host` | Ollama URL (default `$OLLAMA_HOST` or `http://localhost:11434`) |
| `-ctx` | context window (`num_ctx`) sent to Ollama, default 16384 (capped at the model's maximum) |
| `-p` | run one prompt and exit |
| `-yes` | approve all tool calls without asking |
| `-text-tools` | force text-based tool calling |
| `-max-steps` | max model calls per prompt (default 60) |

### Slash commands

| Command | |
|---|---|
| `/model [name]` | switch model; with no name, pick from the installed models |
| `/models` | list installed models |
| `/clear` | start a fresh conversation |
| `/compact [focus]` | summarize the conversation to free context (also done automatically at 80% full) |
| `/status` | model, context usage and settings |
| `/ctx [tokens]` | show or set `num_ctx` (e.g. `/ctx 32k`) |
| `/init` | have the agent write a `CLOD.md` describing the project |
| `/tools` | list tools |
| `/yolo` | toggle auto-approve |
| `/think` | toggle showing model reasoning |
| `/textmode` | toggle text-based tool calling |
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
| `bash` | ask | run a shell command; `cd` persists between calls; timeout 120s by default |

### Project instructions

If the working directory has `CLOD.md` (or `CLAUDE.md` / `AGENTS.md`), it is added to the system prompt.

## Works with any model

- Models that support Ollama's native tool calling (qwen2.5/3, llama3.1+, mistral, …) use it.
- Other models are detected from `/api/show` capabilities, or from the "does not support tools" error, and switch to **text-based tool calling**.
  In that mode the tools are described in the prompt and the model writes `<tool_call>{…}</tool_call>` blocks, which clod parses.
  Calls that models write as plain JSON or in fenced code blocks are also parsed, even in native mode.
- `<think>` reasoning is displayed dimmed and is not kept in the history.
- A loop guard stops the turn if the model repeats an identical tool call.
- Ollama's default context (2–4K) is too small for agent work, so clod requests 16K by default. Raise it with `/ctx` if your hardware allows.

Config is stored in `~/.config/clod/config.json`.

## Development

```sh
go test ./...
```

Layout:
- `cmd/clod`: entry point and flags
- `internal/ollama`: streaming HTTP client for `/api/chat`, `/api/tags` and `/api/show`
- `internal/agent`: the model ↔ tool loop, system prompt, text tool-call parser, compaction
- `internal/tools`: the bash/read/write/edit/glob/grep/ls tools
- `internal/ui`: terminal rendering, permission prompts, REPL and slash commands
