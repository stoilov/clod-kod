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
	"strings"
	"time"
)

const cwdMarker = "__CLOD_CWD__"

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

func shell() (string, []string) {
	if p, err := exec.LookPath("bash"); err == nil {
		return p, []string{"-c"}
	}
	return "/bin/sh", []string{"-c"}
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
	script := a.Command + "\n__clod_ec=$?; printf '\\n" + cwdMarker + "%s' \"$PWD\"; exit $__clod_ec"
	sh, shArgs := shell()
	cmd := exec.Command(sh, append(shArgs, script)...)
	cmd.Dir = env.Cwd
	cmd.Env = append(os.Environ(), "CLOD=1", "PWD="+env.Cwd, "GIT_PAGER=cat", "PAGER=cat", "GIT_TERMINAL_PROMPT=0")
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
		if out = strings.TrimRight(out, "\n"); out != "" {
			b.Reset()
			b.WriteString(out + "\n")
		}
		b.WriteString(cwdNote)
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

// updateCwd applies a directory change made by a command. The working directory may move
// freely inside the project folder, but never persists outside it, so later relative paths
// cannot silently land somewhere else. It returns a note for the model, or "".
func updateCwd(env *Env, dir string) string {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() || filepath.Clean(dir) == env.Cwd {
		return ""
	}
	dir = filepath.Clean(dir)
	if !env.InRoot(dir) {
		return fmt.Sprintf("[clod: the working directory stays %s; changing directory outside the project folder (%s) does not persist. Use absolute paths, or `cd dir && command` in a single call.]", env.Cwd, env.Root)
	}
	env.Cwd = dir
	return fmt.Sprintf("[clod: working directory is now %s]", dir)
}
