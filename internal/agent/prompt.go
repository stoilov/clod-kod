package agent

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/stoilov/clod-kod/internal/tools"
)

// ProjectFiles are instruction files loaded from the working directory, in priority order.
var ProjectFiles = []string{"AGENTS.md", "CLAUDE.md"}

const basePrompt = `You are Clod, an interactive coding agent running in the user's terminal. You help with software engineering tasks: writing code, fixing bugs, refactoring, explaining code, running commands and tests.

# How to work
- Use the tools to inspect the project before answering questions about it. Never guess file contents: read them.
- Explore with ls, glob and grep; read relevant files; then make changes with edit (or write for new files).
- Work inside the project folder. Use paths relative to the working directory (e.g. "main.py"); create files where the user says, in the working directory by default, and do not invent absolute paths. Files outside the project folder need the user's explicit approval.
- Always read a file before editing it. Keep edits minimal and consistent with the existing code style.
- After changing code, verify it when possible (build, run tests, run the program) using the bash tool.
- Do one step at a time. When a tool returns an error, read it carefully and fix the cause.
- When the task is done, stop calling tools and reply with a short summary of what you did.

# Style
- Be concise and direct. Your output is shown in a terminal; use short paragraphs and plain Markdown.
- Do not repeat file contents back to the user unless asked. Refer to code as path:line.
- If the request is ambiguous, ask a brief clarifying question instead of guessing.
- Never run destructive commands (rm -rf, git reset --hard, force push) unless the user explicitly asks.`

const textToolsPrompt = `

# Tools
You can call tools. To call a tool, output a block in exactly this format and then STOP writing and wait for the result:

<tool_call>
{"name": "TOOL_NAME", "arguments": {"arg": "value"}}
</tool_call>

The arguments must be valid JSON (escape newlines in strings as \n and quotes as \"). You may make several tool calls in one reply. The results will be sent back to you in <tool_result> blocks. Do not invent tool results. When you do not need a tool, just answer normally without any <tool_call> block.

Available tools:

`

const smallModelPrompt = `

# Tools
Every reply is exactly one JSON object and nothing else:
- To use a tool: {"action": "TOOL_NAME", "arguments": {...}}
- To answer the user: {"action": "reply", "message": "your answer"}

Use one tool per reply; its result comes back in a <tool_result> block. You cannot see files or command output without tools: read files with read, run commands with bash, change files with edit (or write for a new file). Never answer from guesses or claim something no tool result shows. When the task is done, reply with what you did and what the tool results showed (for example the command's output).

Example:
User: Run test.py and tell me what it prints.
{"action": "bash", "arguments": {"command": "python3 test.py"}}
<tool_result name="bash">
42
</tool_result>
{"action": "reply", "message": "test.py prints 42."}

Available tools:

`

// SystemPrompt builds the system prompt for the given environment. memory is the content of
// the project's MEMORY.md ("" if none).
func SystemPrompt(env *tools.Env, reg *tools.Registry, textMode, smallModel bool, memory string) string {
	var b strings.Builder
	b.WriteString(basePrompt)

	b.WriteString("\n\n# Environment\n")
	fmt.Fprintf(&b, "- Project folder: %s\n", env.Root)
	if env.Cwd != env.Root {
		fmt.Fprintf(&b, "- Current working directory: %s\n", env.Cwd)
	}
	fmt.Fprintf(&b, "- Platform: %s/%s\n", runtime.GOOS, runtime.GOARCH)
	if note := tools.ShellNote(); note != "" {
		fmt.Fprintf(&b, "- Shell: %s\n", note)
	}
	fmt.Fprintf(&b, "- Date: %s\n", time.Now().Format("2006-01-02"))
	if branch := gitBranch(env.Cwd); branch != "" {
		fmt.Fprintf(&b, "- Git repository: yes (branch %s)\n", branch)
	} else {
		b.WriteString("- Git repository: no\n")
	}
	if top := topLevel(env.Cwd); top != "" {
		b.WriteString("- Top-level entries: " + top + "\n")
	}

	if name, content := ProjectInstructions(env.Root); content != "" {
		fmt.Fprintf(&b, "\n# Project instructions (from %s)\n%s\n", name, content)
	}
	if memory != "" {
		fmt.Fprintf(&b, "\n# Memory\nNotes saved in earlier sessions in this project. They may be outdated; trust the code over them.\n%s\n", memory)
	}

	if smallModel {
		b.WriteString(smallModelPrompt)
		b.WriteString(reg.TextDescription())
	} else if textMode {
		b.WriteString(textToolsPrompt)
		b.WriteString(reg.TextDescription())
	}
	return b.String()
}

// ProjectInstructions returns the first project instruction file found in dir.
func ProjectInstructions(dir string) (string, string) {
	for _, name := range ProjectFiles {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err == nil && len(strings.TrimSpace(string(data))) > 0 {
			s := string(data)
			if len(s) > 20000 {
				s = s[:20000] + "\n[truncated]"
			}
			return name, s
		}
	}
	return "", ""
}

func gitBranch(dir string) string {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		// A repository without commits still has a branch name.
		out, err = exec.Command("git", "-C", dir, "symbolic-ref", "--short", "HEAD").Output()
		if err != nil {
			return ""
		}
	}
	return strings.TrimSpace(string(out))
}

func topLevel(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	var names []string
	for _, e := range entries {
		if e.Name() == ".git" {
			continue
		}
		n := e.Name()
		if e.IsDir() {
			n += "/"
		}
		names = append(names, n)
		if len(names) == 40 {
			names = append(names, "...")
			break
		}
	}
	return strings.Join(names, ", ")
}
