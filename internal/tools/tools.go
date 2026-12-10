// Package tools implements the actions the agent can take on the user's machine.
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/stoilov/clod-kod/internal/ollama"
)

// MaxOutput is the maximum number of characters a tool result may return to the model.
const MaxOutput = 30000

// Env is the shared state tools operate on.
type Env struct {
	// Root is the project folder clod was started in. It does not change.
	Root string
	// Cwd is the working directory. The bash tool updates it when a command changes directory,
	// but only within Root.
	Cwd string
	// ReadFiles tracks files the model has read, so edits to unread files can be rejected.
	ReadFiles map[string]bool
}

// NewEnv returns an Env rooted at cwd.
func NewEnv(cwd string) *Env {
	return &Env{Root: cwd, Cwd: cwd, ReadFiles: map[string]bool{}}
}

// InRoot reports whether the absolute path p is inside the project folder.
func (e *Env) InRoot(p string) bool {
	return within(e.Root, p)
}

func within(root, p string) bool {
	r, err := filepath.Rel(root, p)
	return err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) && !filepath.IsAbs(r)
}

// Abs resolves p relative to the working directory.
func (e *Env) Abs(p string) string {
	p = expandHome(strings.TrimSpace(p))
	if p == "" {
		return e.Cwd
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(e.Cwd, p)
	}
	return filepath.Clean(p)
}

// Rel returns p relative to the working directory when it is inside it, otherwise absolute.
func (e *Env) Rel(p string) string {
	if within(e.Cwd, p) {
		if r, err := filepath.Rel(e.Cwd, p); err == nil {
			return r
		}
	}
	return p
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, p[1:])
		}
	}
	return p
}

// Tool is a capability exposed to the model.
type Tool interface {
	Name() string
	Description() string
	// Schema is the JSON schema of the arguments object.
	Schema() map[string]any
	// ReadOnly tools run without asking the user for permission.
	ReadOnly() bool
	// Summary is a short human-readable description of a call, shown in the UI.
	Summary(env *Env, args json.RawMessage) string
	Run(ctx context.Context, env *Env, args json.RawMessage) (string, error)
}

// PathTool is implemented by tools that modify a file; it returns the absolute target path.
type PathTool interface {
	TargetPath(env *Env, args json.RawMessage) string
}

// Previewer is implemented by tools that can show a detailed preview (e.g. a diff) before approval.
type Previewer interface {
	Preview(env *Env, args json.RawMessage) string
}

// Registry is an ordered set of tools.
type Registry struct {
	tools []Tool
	byKey map[string]Tool
}

// NewRegistry returns a registry with the given tools.
func NewRegistry(ts ...Tool) *Registry {
	r := &Registry{byKey: map[string]Tool{}}
	for _, t := range ts {
		r.tools = append(r.tools, t)
		r.byKey[t.Name()] = t
	}
	return r
}

// Default returns the standard tool set.
func Default() *Registry {
	return NewRegistry(
		&BashTool{},
		&ReadTool{},
		&WriteTool{},
		&EditTool{},
		&GlobTool{},
		&GrepTool{},
		&LsTool{},
		&WebFetchTool{},
		&WebSearchTool{},
	)
}

// All returns tools in registration order.
func (r *Registry) All() []Tool { return r.tools }

// Get returns a tool by name. Lookups are forgiving about case and common aliases.
func (r *Registry) Get(name string) (Tool, bool) {
	if t, ok := r.byKey[name]; ok {
		return t, true
	}
	n := strings.ToLower(strings.TrimSpace(name))
	if t, ok := r.byKey[n]; ok {
		return t, true
	}
	aliases := map[string]string{
		"read_file": "read", "readfile": "read", "cat": "read", "view": "read",
		"write_file": "write", "writefile": "write", "create_file": "write",
		"edit_file": "edit", "str_replace": "edit", "replace": "edit",
		"shell": "bash", "run": "bash", "execute": "bash", "run_command": "bash", "terminal": "bash",
		"search": "grep", "find_files": "glob", "list_dir": "ls", "list_directory": "ls", "list_files": "ls",
		"fetch": "web_fetch", "fetch_url": "web_fetch", "webfetch": "web_fetch", "browse": "web_fetch", "open_url": "web_fetch",
		"websearch": "web_search", "search_web": "web_search", "internet_search": "web_search", "google": "web_search",
	}
	if a, ok := aliases[n]; ok {
		t, ok := r.byKey[a]
		return t, ok
	}
	return nil, false
}

// OllamaTools converts the registry to Ollama tool definitions.
func (r *Registry) OllamaTools() []ollama.Tool {
	out := make([]ollama.Tool, 0, len(r.tools))
	for _, t := range r.tools {
		out = append(out, ollama.Tool{
			Type: "function",
			Function: ollama.ToolFunction{
				Name:        t.Name(),
				Description: t.Description(),
				Parameters:  t.Schema(),
			},
		})
	}
	return out
}

// TextDescription documents the tools in plain text, for models without native tool calling.
// ActionSchema is a JSON schema for one reply in small-model mode: a single tool call
// ({"action": name, "arguments": {...}}) or, if allowReply, a final answer
// ({"action": "reply", "message": "..."}).
//
// "action" must sort before "arguments": the JSON keys come out in alphabetical order, and the
// model has to choose the action before it writes anything else.
func (r *Registry) ActionSchema(allowReply bool) map[string]any {
	var options []any
	for _, t := range r.tools {
		options = append(options, map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":    map[string]any{"type": "string", "enum": []string{t.Name()}},
				"arguments": t.Schema(),
			},
			"required": []string{"action", "arguments"},
		})
	}
	if allowReply {
		options = append(options, map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":  map[string]any{"type": "string", "enum": []string{"reply"}},
				"message": map[string]any{"type": "string"},
			},
			"required": []string{"action", "message"},
		})
	}
	return map[string]any{"anyOf": options}
}

func (r *Registry) TextDescription() string {
	var b strings.Builder
	for _, t := range r.tools {
		fmt.Fprintf(&b, "### %s\n%s\nArguments (JSON schema): ", t.Name(), t.Description())
		s, _ := json.Marshal(t.Schema())
		b.Write(s)
		b.WriteString("\n\n")
	}
	return b.String()
}

// --- argument helpers ---

// schema builds an object schema. props maps name -> {type, description}.
func schema(required []string, props map[string]map[string]any) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{
		"type":       "object",
		"properties": orderedProps{required, props},
		"required":   required,
	}
}

// orderedProps marshals the required properties first, in the order given, then the rest
// alphabetically. Constrained output (small-model mode) writes keys in schema order, so this
// makes the model write path and old_string before new_string rather than alphabetically.
type orderedProps struct {
	first []string
	props map[string]map[string]any
}

func (o orderedProps) MarshalJSON() ([]byte, error) {
	keys := append([]string{}, o.first...)
	var rest []string
	for k := range o.props {
		if !slices.Contains(o.first, k) {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range append(keys, rest...) {
		if i > 0 {
			b.WriteByte(',')
		}
		kj, _ := json.Marshal(k)
		vj, err := json.Marshal(o.props[k])
		if err != nil {
			return nil, err
		}
		b.Write(kj)
		b.WriteByte(':')
		b.Write(vj)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func prop(typ, desc string) map[string]any {
	return map[string]any{"type": typ, "description": desc}
}

// decodeArgs unmarshals args into v, tolerating arguments that were encoded as a JSON string
// and numbers/booleans sent as strings.
func decodeArgs(args json.RawMessage, v any) error {
	args = json.RawMessage(strings.TrimSpace(string(args)))
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage("{}")
	}
	if args[0] == '"' {
		var s string
		if err := json.Unmarshal(args, &s); err == nil {
			args = json.RawMessage(s)
		}
	}
	var m map[string]any
	if err := json.Unmarshal(args, &m); err != nil {
		return fmt.Errorf("invalid arguments: %v", err)
	}
	// Models send "10" for an int, "true" for a bool and 9090 for a string. Fix the field the
	// decoder complains about and retry.
	for range len(m) + 1 {
		b, _ := json.Marshal(m)
		err := json.Unmarshal(b, v)
		var te *json.UnmarshalTypeError
		if err == nil || !errors.As(err, &te) {
			if err != nil {
				return fmt.Errorf("invalid arguments: %v", err)
			}
			return nil
		}
		x, ok := m[te.Field]
		if !ok {
			return fmt.Errorf("invalid arguments: %v", err)
		}
		switch y := x.(type) {
		case string:
			var z any
			if json.Unmarshal([]byte(y), &z) != nil {
				return fmt.Errorf("invalid arguments: %v", err)
			}
			m[te.Field] = z
		case float64, bool:
			j, _ := json.Marshal(y)
			m[te.Field] = string(j)
		default:
			return fmt.Errorf("invalid arguments: %v", err)
		}
	}
	return fmt.Errorf("invalid arguments")
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	half := n / 2
	return s[:half] + fmt.Sprintf("\n\n... [%d characters truncated] ...\n\n", len(s)-n) + s[len(s)-half:]
}

// skipDirs are never descended into by search tools.
var skipDirs = map[string]bool{
	".git": true, "node_modules": true, ".hg": true, ".svn": true,
	"__pycache__": true, ".venv": true, ".idea": true, ".cache": true,
}
