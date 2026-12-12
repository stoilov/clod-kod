// Package memory keeps per-project notes (MEMORY.md) that are loaded into every session.
//
// Unlike AGENTS.md, which lives in the repository and is shared, MEMORY.md is personal: it is
// stored in qubike's data folder, never in the project, and holds things learned while working
// (commands that work, conventions, the user's preferences and corrections).
package memory

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// MaxLoad is the most characters of MEMORY.md loaded into the prompt. Newer notes are at
// the end of the file, so when it is larger the oldest part is left out.
const MaxLoad = 6000

// File is a project's MEMORY.md.
type File struct {
	Path string
}

// ForProject returns the memory file for a project folder, under dataDir.
func ForProject(dataDir, projectKey string) *File {
	return &File{Path: filepath.Join(dataDir, "memory", projectKey, "MEMORY.md")}
}

// Load returns the notes to put in the prompt ("" if there are none), capped at MaxLoad.
func (f *File) Load() string {
	data, err := os.ReadFile(f.Path)
	if err != nil {
		return ""
	}
	s := strings.TrimSpace(string(data))
	if len(s) > MaxLoad {
		s = s[len(s)-MaxLoad:]
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:] // start at a whole line
		}
		s = "[older notes omitted]\n" + s
	}
	return s
}

// Append adds a note as a new "- " list item.
func (f *File) Append(note string) error {
	note = strings.Join(strings.Fields(note), " ") // one line
	if note == "" {
		return fmt.Errorf("the note is empty")
	}
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o700); err != nil {
		return err
	}
	if existing := f.Load(); strings.Contains(existing, "- "+note+"\n") || strings.HasSuffix(existing, "- "+note) {
		return nil // already remembered
	}
	h, err := os.OpenFile(f.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer h.Close()
	if st, err := h.Stat(); err == nil && st.Size() == 0 {
		if _, err := h.WriteString("# Memory\n\n"); err != nil {
			return err
		}
	}
	_, err = h.WriteString("- " + note + "\n")
	return err
}
