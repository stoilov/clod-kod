package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ---------------- read ----------------

// ReadTool reads a file with line numbers.
type ReadTool struct{}

type readArgs struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

func (ReadTool) Name() string { return "read" }
func (ReadTool) Description() string {
	return "Read a text file. Returns lines prefixed with line numbers (`   N\\t`). " +
		"By default reads up to 2000 lines from the start; use offset (1-based line) and limit for large files. " +
		"Always read a file before editing it."
}
func (ReadTool) Schema() map[string]any {
	return schema([]string{"path"}, map[string]map[string]any{
		"path":   prop("string", "Path to the file (absolute or relative to the working directory)."),
		"offset": prop("integer", "1-based line number to start reading from (optional)."),
		"limit":  prop("integer", "Maximum number of lines to read (optional, default 2000)."),
	})
}
func (ReadTool) ReadOnly() bool { return true }
func (ReadTool) Summary(env *Env, raw json.RawMessage) string {
	var a readArgs
	_ = decodeArgs(raw, &a)
	return env.Rel(env.Abs(a.Path))
}

func (ReadTool) Run(_ context.Context, env *Env, raw json.RawMessage) (string, error) {
	var a readArgs
	if err := decodeArgs(raw, &a); err != nil {
		return "", err
	}
	if a.Path == "" {
		return "", fmt.Errorf("path is required")
	}
	p := env.Abs(a.Path)
	st, err := os.Stat(p)
	if err != nil {
		return "", err
	}
	if st.IsDir() {
		return "", fmt.Errorf("%s is a directory; use the ls tool", a.Path)
	}
	if st.Size() > 20<<20 {
		return "", fmt.Errorf("file is too large (%d bytes)", st.Size())
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	if bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 {
		return "", fmt.Errorf("%s appears to be a binary file", a.Path)
	}
	env.ReadFiles[p] = true
	if len(data) == 0 {
		return "(empty file)", nil
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	start := 0
	if a.Offset > 0 {
		start = a.Offset - 1
	}
	if start >= len(lines) {
		return "", fmt.Errorf("offset %d is past the end of the file (%d lines)", a.Offset, len(lines))
	}
	limit := a.Limit
	if limit <= 0 {
		limit = 2000
	}
	// Models ask for a line or two and then answer as if they had read the file; lines are
	// cheap, so a small limit reads 100.
	limit = max(limit, 100)
	end := min(len(lines), start+limit)
	var b strings.Builder
	for i := start; i < end; i++ {
		l := lines[i]
		if len(l) > 2000 {
			l = l[:2000] + "... [line truncated]"
		}
		fmt.Fprintf(&b, "%6d\t%s\n", i+1, l)
		if b.Len() > MaxOutput {
			fmt.Fprintf(&b, "... [output truncated at line %d of %d; use offset to read more]\n", i+1, len(lines))
			return b.String(), nil
		}
	}
	if end < len(lines) {
		fmt.Fprintf(&b, "... [%d more lines; use offset=%d to continue]\n", len(lines)-end, end+1)
	}
	return b.String(), nil
}

// ---------------- write ----------------

// WriteTool creates or overwrites a file.
type WriteTool struct{}

type writeArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (WriteTool) Name() string { return "write" }
func (WriteTool) Description() string {
	return "Create a new file or completely overwrite an existing one with the given content. " +
		"Parent directories are created as needed. Prefer the edit tool for changing existing files."
}
func (WriteTool) Schema() map[string]any {
	return schema([]string{"path", "content"}, map[string]map[string]any{
		"path":    prop("string", "Path of the file to write."),
		"content": prop("string", "The full content of the file."),
	})
}
func (WriteTool) ReadOnly() bool { return false }
func (WriteTool) Summary(env *Env, raw json.RawMessage) string {
	var a writeArgs
	_ = decodeArgs(raw, &a)
	return fmt.Sprintf("%s (%d lines)", env.Rel(env.Abs(a.Path)), strings.Count(a.Content, "\n")+1)
}
func (WriteTool) TargetPath(env *Env, raw json.RawMessage) string {
	var a writeArgs
	_ = decodeArgs(raw, &a)
	return env.Abs(a.Path)
}
func (WriteTool) Preview(env *Env, raw json.RawMessage) string {
	var a writeArgs
	if decodeArgs(raw, &a) != nil {
		return ""
	}
	old, _ := os.ReadFile(env.Abs(a.Path))
	return Diff(string(old), a.Content, 40)
}

func (WriteTool) Run(_ context.Context, env *Env, raw json.RawMessage) (string, error) {
	var a writeArgs
	if err := decodeArgs(raw, &a); err != nil {
		return "", err
	}
	if a.Path == "" {
		return "", fmt.Errorf("path is required")
	}
	p := env.Abs(a.Path)
	_, statErr := os.Stat(p)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	mode := os.FileMode(0o644)
	if st, err := os.Stat(p); err == nil {
		mode = st.Mode().Perm()
	}
	if err := os.WriteFile(p, []byte(a.Content), mode); err != nil {
		return "", err
	}
	env.ReadFiles[p] = true
	verb := "Updated"
	if os.IsNotExist(statErr) {
		verb = "Created"
	}
	return fmt.Sprintf("%s %s (%d bytes)", verb, env.Rel(p), len(a.Content)), nil
}

// ---------------- edit ----------------

// EditTool performs exact string replacement in a file.
type EditTool struct{}

type editArgs struct {
	Path       string `json:"path"`
	OldString  string `json:"old_string"`
	NewString  string `json:"new_string"`
	ReplaceAll bool   `json:"replace_all"`
}

func (EditTool) Name() string { return "edit" }
func (EditTool) Description() string {
	return "Edit a file by replacing an exact string. old_string must match the file exactly, including " +
		"whitespace and indentation (do not include the line-number prefixes from the read tool), and must be " +
		"unique in the file unless replace_all is true. Include enough surrounding lines to make it unique. " +
		"Use an empty old_string to create a new file with new_string as its content."
}
func (EditTool) Schema() map[string]any {
	return schema([]string{"path", "old_string", "new_string"}, map[string]map[string]any{
		"path":        prop("string", "Path of the file to edit."),
		"old_string":  prop("string", "The exact text to replace."),
		"new_string":  prop("string", "The replacement text."),
		"replace_all": prop("boolean", "Replace every occurrence instead of requiring a unique match (default false)."),
	})
}
func (EditTool) ReadOnly() bool { return false }
func (EditTool) Summary(env *Env, raw json.RawMessage) string {
	var a editArgs
	_ = decodeArgs(raw, &a)
	return env.Rel(env.Abs(a.Path))
}
func (EditTool) TargetPath(env *Env, raw json.RawMessage) string {
	var a editArgs
	_ = decodeArgs(raw, &a)
	return env.Abs(a.Path)
}
func (EditTool) Preview(env *Env, raw json.RawMessage) string {
	var a editArgs
	if decodeArgs(raw, &a) != nil {
		return ""
	}
	return Diff(a.OldString, a.NewString, 40)
}

func (EditTool) Run(_ context.Context, env *Env, raw json.RawMessage) (string, error) {
	var a editArgs
	if err := decodeArgs(raw, &a); err != nil {
		return "", err
	}
	if a.Path == "" {
		return "", fmt.Errorf("path is required")
	}
	p := env.Abs(a.Path)
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) && a.OldString == "" {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(p, []byte(a.NewString), 0o644); err != nil {
			return "", err
		}
		env.ReadFiles[p] = true
		return "Created " + env.Rel(p), nil
	}
	if err != nil {
		return "", err
	}
	if a.OldString == a.NewString {
		return "", fmt.Errorf("old_string and new_string are identical; nothing to change")
	}
	content := string(data)
	loose := "" // the line changed by a loose match, if any
	if a.OldString == "" {
		if content != "" {
			return "", fmt.Errorf("old_string is empty but the file already has content; use the write tool or give old_string")
		}
		content = a.NewString
	} else {
		old := a.OldString
		n := strings.Count(content, old)
		if n == 0 && strings.Contains(content, "\r\n") {
			// Tolerate models that send LF line endings for CRLF files.
			old = strings.ReplaceAll(old, "\n", "\r\n")
			a.NewString = strings.ReplaceAll(a.NewString, "\n", "\r\n")
			n = strings.Count(content, old)
		}
		if n == 0 && !a.ReplaceAll {
			if c, line, ok := looseEdit(content, old, a.NewString); ok {
				content, loose, n = c, line, -1
			}
		}
		switch {
		case n == -1: // already edited by looseEdit
		case n == 0:
			hint := ""
			if !env.ReadFiles[p] {
				hint = " Read the file first to see its exact content."
			}
			return "", fmt.Errorf("old_string not found in %s.%s", env.Rel(p), hint)
		case n > 1 && !a.ReplaceAll:
			return "", fmt.Errorf("old_string occurs %d times in %s; add more context to make it unique or set replace_all", n, env.Rel(p))
		}
		if a.ReplaceAll {
			content = strings.ReplaceAll(content, old, a.NewString)
		} else if n == 1 {
			content = strings.Replace(content, old, a.NewString, 1)
		}
	}
	st, _ := os.Stat(p)
	if err := os.WriteFile(p, []byte(content), st.Mode().Perm()); err != nil {
		return "", err
	}
	env.ReadFiles[p] = true
	if loose != "" {
		return "Edited " + env.Rel(p) + ". old_string did not match exactly; changed this line instead:\n" + loose, nil
	}
	return "Edited " + env.Rel(p), nil
}

// looseEdit handles a one-line old_string that matches no text exactly, as small models write
// when they drop quotes or spacing (port: 8080 for "port": 8080). If exactly one line of the
// file matches when quotes and whitespace are ignored, the words that differ between old and
// new are replaced in that line. It returns the new content and the edited line.
func looseEdit(content, old, new string) (string, string, bool) {
	key := looseKey(old)
	if strings.Contains(strings.TrimSpace(old), "\n") || key == "" {
		return "", "", false
	}
	lines := strings.Split(content, "\n")
	idx := -1
	for i, l := range lines {
		if strings.Contains(looseKey(l), key) {
			if idx >= 0 {
				return "", "", false // ambiguous
			}
			idx = i
		}
	}
	if idx < 0 {
		return "", "", false
	}
	// The changed part, widened to whole words: "8080" -> "9090".
	pre := 0
	for pre < len(old) && pre < len(new) && old[pre] == new[pre] {
		pre++
	}
	suf := 0
	for suf < len(old)-pre && suf < len(new)-pre && old[len(old)-1-suf] == new[len(new)-1-suf] {
		suf++
	}
	for pre > 0 && isWordByte(old[pre-1]) {
		pre--
	}
	for suf > 0 && isWordByte(old[len(old)-suf]) {
		suf--
	}
	from, to := old[pre:len(old)-suf], new[pre:len(new)-suf]
	line := lines[idx]
	if strings.TrimSpace(from) == "" || strings.Count(line, from) != 1 {
		return "", "", false
	}
	lines[idx] = strings.Replace(line, from, to, 1)
	return strings.Join(lines, "\n"), lines[idx], true
}

func looseKey(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '"' || r == '\'' || r == '`' || r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, s)
}

func isWordByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// Diff renders a minimal line diff between a and b (common prefix/suffix trimmed),
// limited to maxLines lines of output. Lines start with "-", "+" or " ".
func Diff(a, b string, maxLines int) string {
	al := splitLines(a)
	bl := splitLines(b)
	pre := 0
	for pre < len(al) && pre < len(bl) && al[pre] == bl[pre] {
		pre++
	}
	suf := 0
	for suf < len(al)-pre && suf < len(bl)-pre && al[len(al)-1-suf] == bl[len(bl)-1-suf] {
		suf++
	}
	var out []string
	if pre > 0 {
		out = append(out, "  "+al[pre-1])
	}
	for _, l := range al[pre : len(al)-suf] {
		out = append(out, "- "+l)
	}
	for _, l := range bl[pre : len(bl)-suf] {
		out = append(out, "+ "+l)
	}
	if suf > 0 {
		out = append(out, "  "+al[len(al)-suf])
	}
	if len(out) > maxLines {
		more := len(out) - maxLines
		out = append(out[:maxLines], fmt.Sprintf("  ... %d more lines", more))
	}
	return strings.Join(out, "\n")
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}
