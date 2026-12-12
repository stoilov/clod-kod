package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const cwdMarker = "__QUBIKE_CWD__"

// BashTool runs shell commands. The working directory persists between calls.
type BashTool struct{}

type bashArgs struct {
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

func (BashTool) Name() string { return "bash" }
func (BashTool) Description() string {
	return "Run a shell command (bash) in the working directory and return its combined stdout/stderr and exit code. " +
		"Use it for building, running tests, git, installing packages, etc. A `cd` persists to later calls. " +
		"Commands must be non-interactive. Default timeout 120 seconds (max 600). " +
		"Prefer the read/glob/grep/ls tools over cat/find/grep for exploring files."
}
func (BashTool) Schema() map[string]any {
	return schema([]string{"command"}, map[string]map[string]any{
		"command": prop("string", "The command to execute."),
		"timeout": prop("integer", "Timeout in seconds (optional, default 120, max 600)."),
	})
}
func (BashTool) ReadOnly() bool { return false }
func (BashTool) Summary(_ *Env, raw json.RawMessage) string {
	var a bashArgs
	_ = decodeArgs(raw, &a)
	return a.Command
}

func shell() (string, []string, error) {
	if p := findBash(); p != "" {
		return p, []string{"-c"}, nil
	}
	if runtime.GOOS == "windows" {
		return "", nil, fmt.Errorf("bash not found: install Git for Windows (https://git-scm.com), which includes Git Bash")
	}
	return "/bin/sh", []string{"-c"}, nil
}

// ShellNote describes the shell for the system prompt, or "" when it is plain bash.
func ShellNote() string {
	if runtime.GOOS != "windows" {
		return ""
	}
	return "Git Bash on Windows: use bash syntax, `python` (not `python3`), and paths like C:/Users/name or /c/Users/name"
}

func (BashTool) Run(ctx context.Context, env *Env, raw json.RawMessage) (string, error) {
	var a bashArgs
	if err := decodeArgs(raw, &a); err != nil {
		return "", err
	}
	if strings.TrimSpace(a.Command) == "" {
		return "", fmt.Errorf("command is required")
	}
	timeout := 120 * time.Second
	if a.Timeout > 0 {
		timeout = time.Duration(min(a.Timeout, 600)) * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Report the final directory so `cd` persists, while preserving the exit code.
	// `pwd -W` gives a Windows path (C:/...) in Git Bash; elsewhere it fails and `pwd` runs.
	script := a.Command + "\n__qubike_ec=$?; printf '\\n" + cwdMarker + "%s' \"$(pwd -W 2>/dev/null || pwd)\"; exit $__qubike_ec"
	sh, shArgs, err := shell()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(sh, append(shArgs, script)...)
	cmd.Dir = env.Cwd
	cmd.Env = append(os.Environ(), "QUBIKE=1", "PWD="+env.Cwd, "GIT_PAGER=cat", "PAGER=cat", "GIT_TERMINAL_PROMPT=0")
	cmd.Stdin = nil
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	setProcessGroup(cmd)

	if err := cmd.Start(); err != nil {
		return "", err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var runErr error
	select {
	case runErr = <-done:
	case <-ctx.Done():
		killProcessGroup(cmd)
		<-done
		runErr = ctx.Err()
	}

	out := buf.String()
	cwdNote := ""
	if i := strings.LastIndex(out, cwdMarker); i >= 0 {
		dir := strings.TrimSpace(out[i+len(cwdMarker):])
		out = strings.TrimSuffix(out[:i], "\n")
		cwdNote = updateCwd(env, dir)
	}
	out = truncate(out, MaxOutput)

	var b strings.Builder
	b.WriteString(out)
	if cwdNote != "" {
		b.WriteString("\n" + cwdNote)
	}
	switch {
	case errors.Is(runErr, context.DeadlineExceeded):
		fmt.Fprintf(&b, "\n[command timed out after %s]", timeout)
	case errors.Is(runErr, context.Canceled):
		b.WriteString("\n[command interrupted by user]")
	case runErr != nil:
		var ee *exec.ExitError
		if errors.As(runErr, &ee) {
			fmt.Fprintf(&b, "\n[exit code %d]", ee.ExitCode())
		} else {
			fmt.Fprintf(&b, "\n[error: %v]", runErr)
		}
	}
	if strings.TrimSpace(b.String()) == "" {
		return "(no output)", nil
	}
	return b.String(), nil
}

// updateCwd applies a directory change made by a command. It persists only inside the project
// folder, so later relative paths cannot silently land somewhere else. It returns a note for
// the model when a change was undone, or "".
func updateCwd(env *Env, dir string) string {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() || filepath.Clean(dir) == env.Cwd {
		return ""
	}
	dir = filepath.Clean(dir)
	if !env.InRoot(dir) {
		return fmt.Sprintf("[qubike: the working directory stays %s; changing directory outside the project folder (%s) does not persist. To work there, use `cd dir && command` in a single call.]", env.Cwd, env.Root)
	}
	env.Cwd = dir
	return ""
}
