//go:build windows

package tools

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

func setProcessGroup(*exec.Cmd) {}

// killProcessGroup ends the shell and everything it started: killing only bash.exe would leave
// a runaway python.exe behind.
func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	if exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run() != nil {
		_ = cmd.Process.Kill()
	}
}

// findBash returns Git Bash. A bare `bash` on the PATH is often WSL's launcher
// (C:\Windows\System32\bash.exe), which would run commands inside Linux, so it is skipped.
func findBash() string {
	var candidates []string
	if git, err := exec.LookPath("git"); err == nil {
		root := filepath.Dir(filepath.Dir(git)) // ...\Git\cmd\git.exe -> ...\Git
		candidates = append(candidates, filepath.Join(root, "bin", "bash.exe"), filepath.Join(root, "usr", "bin", "bash.exe"))
	}
	for _, env := range []string{"ProgramFiles", "ProgramW6432", "LOCALAPPDATA"} {
		if base := os.Getenv(env); base != "" {
			sub := "Git"
			if env == "LOCALAPPDATA" {
				sub = filepath.Join("Programs", "Git")
			}
			candidates = append(candidates, filepath.Join(base, sub, "bin", "bash.exe"))
		}
	}
	if p, err := exec.LookPath("bash"); err == nil {
		lp := strings.ToLower(p)
		if !strings.Contains(lp, `\windows\system32\`) && !strings.Contains(lp, `\windowsapps\`) {
			candidates = append(candidates, p)
		}
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}
