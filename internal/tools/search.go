package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// globToRegexp converts a glob (supporting **, *, ?, [..] and {a,b}) to an anchored regexp.
func globToRegexp(glob string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	inBrace := 0
	for i := 0; i < len(glob); i++ {
		c := glob[i]
		switch c {
		case '*':
			if i+1 < len(glob) && glob[i+1] == '*' {
				i++
				if i+1 < len(glob) && glob[i+1] == '/' {
					i++
					b.WriteString("(?:.*/)?")
				} else {
					b.WriteString(".*")
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		case '[':
			j := strings.IndexByte(glob[i:], ']')
			if j < 0 {
				b.WriteString(`\[`)
			} else {
				cls := glob[i+1 : i+j]
				if strings.HasPrefix(cls, "!") {
					cls = "^" + cls[1:]
				}
				b.WriteString("[" + cls + "]")
				i += j
			}
		case '{':
			inBrace++
			b.WriteString("(?:")
		case '}':
			if inBrace > 0 {
				inBrace--
				b.WriteString(")")
			} else {
				b.WriteString(`\}`)
			}
		case ',':
			if inBrace > 0 {
				b.WriteString("|")
			} else {
				b.WriteString(",")
			}
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

// matcher matches a relative slash path against a glob. Globs without a "/" match the base name
// at any depth (like `find -name`).
type matcher struct {
	re       *regexp.Regexp
	baseOnly bool
}

func newMatcher(glob string) (*matcher, error) {
	glob = strings.TrimPrefix(filepath.ToSlash(glob), "./")
	re, err := globToRegexp(glob)
	if err != nil {
		return nil, fmt.Errorf("bad glob %q: %v", glob, err)
	}
	return &matcher{re: re, baseOnly: !strings.Contains(glob, "/")}, nil
}

func (m *matcher) match(rel string) bool {
	rel = filepath.ToSlash(rel)
	if m.baseOnly {
		return m.re.MatchString(pathBase(rel))
	}
	return m.re.MatchString(rel)
}

func pathBase(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

// walk visits regular files under root, skipping noisy directories.
func walk(ctx context.Context, root string, fn func(path, rel string, d fs.DirEntry) error) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if p == root {
				return err
			}
			return nil
		}
		if d.IsDir() {
			if p != root && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		return fn(p, rel, d)
	})
}

// ---------------- glob ----------------

// GlobTool finds files by name pattern.
type GlobTool struct{}

type globArgs struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
}

func (GlobTool) Name() string { return "glob" }
func (GlobTool) Description() string {
	return "Find files by glob pattern, e.g. \"**/*.go\", \"src/**/*.{ts,tsx}\". A pattern without \"/\" " +
		"(like \"*.py\") matches file names at any depth. Returns paths sorted by modification time, newest first. " +
		"Skips .git and node_modules."
}
func (GlobTool) Schema() map[string]any {
	return schema([]string{"pattern"}, map[string]map[string]any{
		"pattern": prop("string", "Glob pattern to match."),
		"path":    prop("string", "Directory to search in (optional, default: working directory)."),
	})
}
func (GlobTool) ReadOnly() bool { return true }
func (GlobTool) Summary(_ *Env, raw json.RawMessage) string {
	var a globArgs
	_ = decodeArgs(raw, &a)
	if a.Path != "" {
		return a.Pattern + " in " + a.Path
	}
	return a.Pattern
}

func (GlobTool) Run(ctx context.Context, env *Env, raw json.RawMessage) (string, error) {
	var a globArgs
	if err := decodeArgs(raw, &a); err != nil {
		return "", err
	}
	if a.Pattern == "" {
		return "", fmt.Errorf("pattern is required")
	}
	root := env.Abs(a.Path)
	m, err := newMatcher(a.Pattern)
	if err != nil {
		return "", err
	}
	type hit struct {
		path string
		mod  time.Time
	}
	var hits []hit
	err = walk(ctx, root, func(p, rel string, d fs.DirEntry) error {
		if m.match(rel) {
			info, _ := d.Info()
			var mt time.Time
			if info != nil {
				mt = info.ModTime()
			}
			hits = append(hits, hit{env.Rel(p), mt})
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(hits) == 0 {
		return "No files found.", nil
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].mod.After(hits[j].mod) })
	const limit = 200
	var b strings.Builder
	for i, h := range hits {
		if i == limit {
			fmt.Fprintf(&b, "... and %d more (narrow the pattern)\n", len(hits)-limit)
			break
		}
		b.WriteString(h.path + "\n")
	}
	return b.String(), nil
}

// ---------------- grep ----------------

// GrepTool searches file contents with a regular expression.
type GrepTool struct{}

type grepArgs struct {
	Pattern         string `json:"pattern"`
	Path            string `json:"path"`
	Glob            string `json:"glob"`
	OutputMode      string `json:"output_mode"`
	CaseInsensitive bool   `json:"case_insensitive"`
}

func (GrepTool) Name() string { return "grep" }
func (GrepTool) Description() string {
	return "Search file contents with a regular expression (Go/RE2 syntax). " +
		"output_mode \"content\" (default) shows matching lines as path:line:text; \"files\" lists only matching file paths. " +
		"Optionally filter files with a glob (e.g. \"*.go\"). Skips binary files, .git and node_modules."
}
func (GrepTool) Schema() map[string]any {
	return schema([]string{"pattern"}, map[string]map[string]any{
		"pattern":          prop("string", "Regular expression to search for."),
		"path":             prop("string", "File or directory to search (optional, default: working directory)."),
		"glob":             prop("string", "Only search files matching this glob (optional)."),
		"output_mode":      map[string]any{"type": "string", "enum": []string{"content", "files"}, "description": "\"content\" (default) or \"files\"."},
		"case_insensitive": prop("boolean", "Case-insensitive search (optional)."),
	})
}
func (GrepTool) ReadOnly() bool { return true }
func (GrepTool) Summary(_ *Env, raw json.RawMessage) string {
	var a grepArgs
	_ = decodeArgs(raw, &a)
	s := a.Pattern
	if a.Glob != "" {
		s += " (" + a.Glob + ")"
	}
	if a.Path != "" {
		s += " in " + a.Path
	}
	return s
}

func (GrepTool) Run(ctx context.Context, env *Env, raw json.RawMessage) (string, error) {
	var a grepArgs
	if err := decodeArgs(raw, &a); err != nil {
		return "", err
	}
	if a.Pattern == "" {
		return "", fmt.Errorf("pattern is required")
	}
	pat := a.Pattern
	if a.CaseInsensitive {
		pat = "(?i)" + pat
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		return "", fmt.Errorf("bad regexp: %v", err)
	}
	var m *matcher
	if a.Glob != "" {
		if m, err = newMatcher(a.Glob); err != nil {
			return "", err
		}
	}
	filesOnly := a.OutputMode == "files" || a.OutputMode == "files_with_matches"
	root := env.Abs(a.Path)

	var b strings.Builder
	matches, files := 0, 0
	const maxMatches = 300
	truncated := false

	search := func(p string) error {
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		head := make([]byte, 512)
		n, _ := f.Read(head)
		if bytes.IndexByte(head[:n], 0) >= 0 {
			return nil
		}
		if _, err := f.Seek(0, 0); err != nil {
			return nil
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		line, found := 0, false
		for sc.Scan() {
			line++
			text := sc.Text()
			if !re.MatchString(text) {
				continue
			}
			if !found {
				found = true
				files++
				if filesOnly {
					b.WriteString(env.Rel(p) + "\n")
					return nil
				}
			}
			if len(text) > 300 {
				text = text[:300] + "..."
			}
			fmt.Fprintf(&b, "%s:%d:%s\n", env.Rel(p), line, text)
			matches++
			if matches >= maxMatches {
				truncated = true
				return filepath.SkipAll
			}
		}
		return nil
	}

	st, err := os.Stat(root)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		_ = search(root)
	} else {
		err = walk(ctx, root, func(p, rel string, d fs.DirEntry) error {
			if m != nil && !m.match(rel) {
				return nil
			}
			if info, err := d.Info(); err == nil && info.Size() > 5<<20 {
				return nil
			}
			return search(p)
		})
		if err != nil && err != filepath.SkipAll {
			return "", err
		}
	}
	if files == 0 {
		return "No matches found.", nil
	}
	if truncated {
		fmt.Fprintf(&b, "... [stopped after %d matches; narrow the search]\n", maxMatches)
	}
	return truncate(b.String(), MaxOutput), nil
}

// ---------------- ls ----------------

// LsTool lists a directory.
type LsTool struct{}

type lsArgs struct {
	Path string `json:"path"`
}

func (LsTool) Name() string { return "ls" }
func (LsTool) Description() string {
	return "List the entries of a directory. Directories are shown with a trailing \"/\"."
}
func (LsTool) Schema() map[string]any {
	return schema(nil, map[string]map[string]any{
		"path": prop("string", "Directory to list (optional, default: working directory)."),
	})
}
func (LsTool) ReadOnly() bool { return true }
func (LsTool) Summary(env *Env, raw json.RawMessage) string {
	var a lsArgs
	_ = decodeArgs(raw, &a)
	if a.Path == "" {
		return "."
	}
	return a.Path
}

func (LsTool) Run(_ context.Context, env *Env, raw json.RawMessage) (string, error) {
	var a lsArgs
	if err := decodeArgs(raw, &a); err != nil {
		return "", err
	}
	p := env.Abs(a.Path)
	entries, err := os.ReadDir(p)
	if err != nil {
		return "", err
	}
	if len(entries) == 0 {
		return "(empty directory)", nil
	}
	var b strings.Builder
	for i, e := range entries {
		if i == 500 {
			fmt.Fprintf(&b, "... and %d more entries\n", len(entries)-500)
			break
		}
		name := e.Name()
		if e.IsDir() {
			name += "/"
		} else if info, err := e.Info(); err == nil {
			name = fmt.Sprintf("%s  (%s)", name, humanSize(info.Size()))
		}
		b.WriteString(name + "\n")
	}
	return b.String(), nil
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1fG", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1fM", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1fK", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%dB", n)
}
