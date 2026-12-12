package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setup(t *testing.T) *Env {
	t.Helper()
	dir := t.TempDir()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(dir, "src", "pkg"), 0o755))
	must(os.MkdirAll(filepath.Join(dir, "node_modules", "x"), 0o755))
	must(os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "src", "pkg", "util.go"), []byte("package pkg\n\n// Hello says hi\nfunc Hello() {}\n"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "src", "app.ts"), []byte("export const hello = 1\n"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "node_modules", "x", "index.go"), []byte("package x // Hello\n"), 0o644))
	return NewEnv(dir)
}

func run(t *testing.T, tool Tool, env *Env, args string) string {
	t.Helper()
	out, err := tool.Run(context.Background(), env, []byte(args))
	if err != nil {
		t.Fatalf("%s(%s): %v", tool.Name(), args, err)
	}
	return out
}

func TestRead(t *testing.T) {
	env := setup(t)
	out := run(t, ReadTool{}, env, `{"path":"main.go"}`)
	if !strings.Contains(out, "     3\tfunc main() {") {
		t.Fatalf("unexpected read output:\n%s", out)
	}
	out = run(t, ReadTool{}, env, `{"path":"main.go","offset":"3","limit":1}`)
	// offset is honoured; a tiny limit is raised so the model sees the rest of a short file.
	if !strings.HasPrefix(out, "     3\tfunc main") || strings.Contains(out, "more lines") {
		t.Fatalf("offset/limit not handled:\n%s", out)
	}
}

func TestEdit(t *testing.T) {
	env := setup(t)
	run(t, EditTool{}, env, `{"path":"main.go","old_string":"println(\"hi\")","new_string":"println(\"bye\")"}`)
	data, _ := os.ReadFile(filepath.Join(env.Cwd, "main.go"))
	if !strings.Contains(string(data), `println("bye")`) {
		t.Fatalf("edit not applied: %s", data)
	}
	if _, err := (EditTool{}).Run(context.Background(), env, []byte(`{"path":"main.go","old_string":"nope","new_string":"x"}`)); err == nil {
		t.Fatal("expected error for missing old_string")
	}
	os.WriteFile(filepath.Join(env.Cwd, "dup.txt"), []byte("a\na\n"), 0o644)
	if _, err := (EditTool{}).Run(context.Background(), env, []byte(`{"path":"dup.txt","old_string":"a","new_string":"b"}`)); err == nil {
		t.Fatal("expected error for ambiguous match")
	}
	run(t, EditTool{}, env, `{"path":"dup.txt","old_string":"a","new_string":"b","replace_all":true}`)
	data, _ = os.ReadFile(filepath.Join(env.Cwd, "dup.txt"))
	if string(data) != "b\nb\n" {
		t.Fatalf("replace_all failed: %q", data)
	}
}

func TestWrite(t *testing.T) {
	env := setup(t)
	out := run(t, WriteTool{}, env, `{"path":"new/dir/file.txt","content":"hello\n"}`)
	if !strings.HasPrefix(out, "Created") {
		t.Fatalf("unexpected: %s", out)
	}
	data, _ := os.ReadFile(filepath.Join(env.Cwd, "new", "dir", "file.txt"))
	if string(data) != "hello\n" {
		t.Fatalf("got %q", data)
	}
}

func TestGlob(t *testing.T) {
	env := setup(t)
	out := run(t, GlobTool{}, env, `{"pattern":"**/*.go"}`)
	if !strings.Contains(out, "main.go") || !strings.Contains(out, filepath.Join("src", "pkg", "util.go")) {
		t.Fatalf("missing results:\n%s", out)
	}
	if strings.Contains(out, "node_modules") {
		t.Fatalf("node_modules not skipped:\n%s", out)
	}
	out = run(t, GlobTool{}, env, `{"pattern":"src/*.{ts,js}"}`)
	if strings.TrimSpace(out) != filepath.Join("src", "app.ts") {
		t.Fatalf("brace glob failed:\n%s", out)
	}
	// Base-name patterns match at any depth.
	out = run(t, GlobTool{}, env, `{"pattern":"util.go"}`)
	if !strings.Contains(out, "util.go") {
		t.Fatalf("basename glob failed:\n%s", out)
	}
}

func TestGrep(t *testing.T) {
	env := setup(t)
	out := run(t, GrepTool{}, env, `{"pattern":"hello","case_insensitive":true}`)
	if !strings.Contains(out, "util.go:3:") || !strings.Contains(out, "app.ts:1:") {
		t.Fatalf("unexpected grep output:\n%s", out)
	}
	out = run(t, GrepTool{}, env, `{"pattern":"Hello","glob":"*.go","output_mode":"files"}`)
	if strings.TrimSpace(out) != filepath.Join("src", "pkg", "util.go") {
		t.Fatalf("unexpected files output:\n%s", out)
	}
}

func TestBashPersistsCwd(t *testing.T) {
	env := setup(t)
	out := run(t, BashTool{}, env, `{"command":"cd src && echo ok"}`)
	if strings.TrimSpace(out) != "ok" {
		t.Fatalf("unexpected output %q", out)
	}
	if filepath.Base(env.Cwd) != "src" {
		t.Fatalf("cwd not persisted: %s", env.Cwd)
	}
	out = run(t, BashTool{}, env, `{"command":"exit 3"}`)
	if !strings.Contains(out, "[exit code 3]") {
		t.Fatalf("exit code not reported: %q", out)
	}
	out = run(t, BashTool{}, env, `{"command":"sleep 5","timeout":1}`)
	if !strings.Contains(out, "timed out") {
		t.Fatalf("timeout not reported: %q", out)
	}
}

func TestDecodeArgsStringEncoded(t *testing.T) {
	var a readArgs
	if err := decodeArgs([]byte(`"{\"path\":\"x\",\"limit\":\"5\"}"`), &a); err != nil {
		t.Fatal(err)
	}
	if a.Path != "x" || a.Limit != 5 {
		t.Fatalf("got %+v", a)
	}
}

func TestRegistryAliases(t *testing.T) {
	r := Default()
	for _, n := range []string{"read_file", "Bash", "edit_file", "list_dir"} {
		if _, ok := r.Get(n); !ok {
			t.Errorf("alias %q not resolved", n)
		}
	}
}

func TestBashCdStaysInProject(t *testing.T) {
	env := setup(t)
	root := env.Cwd
	out := run(t, BashTool{}, env, `{"command":"cd src"}`)
	if env.Cwd != filepath.Join(root, "src") || strings.TrimSpace(out) != "(no output)" {
		t.Fatalf("cd inside project should persist: cwd=%s out=%q", env.Cwd, out)
	}
	out = run(t, BashTool{}, env, `{"command":"cd / && pwd"}`)
	if env.Cwd != filepath.Join(root, "src") {
		t.Fatalf("cd outside project persisted: %s", env.Cwd)
	}
	if !strings.Contains(out, "does not persist") {
		t.Fatalf("no note about the reverted cd: %q", out)
	}
	run(t, BashTool{}, env, `{"command":"cd .."}`)
	if env.Cwd != root {
		t.Fatalf("cd back to the root should work: %s", env.Cwd)
	}
}

func TestEnvRelAndInRoot(t *testing.T) {
	env := NewEnv(t.TempDir())
	in := filepath.Join(env.Root, "a", "b.go")
	if !env.InRoot(in) || env.Rel(in) != filepath.Join("a", "b.go") {
		t.Fatalf("inside path: InRoot=%v Rel=%q", env.InRoot(in), env.Rel(in))
	}
	out := filepath.Join(filepath.Dir(env.Root), "other.go")
	if env.InRoot(out) || env.Rel(out) != out {
		t.Fatalf("outside path: InRoot=%v Rel=%q", env.InRoot(out), env.Rel(out))
	}
	sibling := env.Root + "-evil/x"
	if env.InRoot(sibling) {
		t.Fatal("sibling folder with the same prefix counted as inside")
	}
}

func TestLooseEdit(t *testing.T) {
	cfg := "{\n  \"name\": \"demo\",\n  \"port\": 8080,\n  \"debug\": false\n}\n"
	cases := []struct {
		content, old, new, want string
		ok                      bool
	}{
		// Quotes dropped: only the changed word is replaced inside the real line.
		{cfg, "port: 8080", "port: 9090", strings.Replace(cfg, "8080", "9090", 1), true},
		{cfg, "'port': 8080", "'port': 9090", strings.Replace(cfg, "8080", "9090", 1), true},
		// Ambiguous: two lines match.
		{"a = 1\na = 1\n", "a=1", "a=2", "", false},
		// Nothing similar.
		{cfg, "host: x", "host: y", "", false},
		// Multi-line old strings are never matched loosely.
		{cfg, "port: 8080\ndebug: false", "port: 9090\ndebug: false", "", false},
	}
	for _, c := range cases {
		got, _, ok := looseEdit(c.content, c.old, c.new)
		if ok != c.ok || ok && got != c.want {
			t.Errorf("looseEdit(%q -> %q) = %q, %v", c.old, c.new, got, ok)
		}
	}
}

func TestSchemaPropertyOrder(t *testing.T) {
	b, _ := json.Marshal(EditTool{}.Schema())
	s := string(b)
	p, o, n, r := strings.Index(s, `"path"`), strings.Index(s, `"old_string"`), strings.Index(s, `"new_string"`), strings.Index(s, `"replace_all"`)
	if !(p < o && o < n && n < r) {
		t.Fatalf("properties out of order: %s", s)
	}
}

func TestDecodeArgsLooseTypes(t *testing.T) {
	var a editArgs
	if err := decodeArgs([]byte(`{"path":"c.json","old_string":8080,"new_string":9090,"replace_all":"true"}`), &a); err != nil {
		t.Fatal(err)
	}
	if a.OldString != "8080" || a.NewString != "9090" || !a.ReplaceAll {
		t.Fatalf("got %+v", a)
	}
	var r readArgs
	if err := decodeArgs([]byte(`{"path":"x","limit":"lots"}`), &r); err == nil {
		t.Fatal("expected an error for a non-numeric limit")
	}
}

func TestWebFetch(t *testing.T) {
	page := `<html><head><title>Demo &amp; Docs</title><style>body{}</style></head><body>
<nav><a href="/">Home</a> <script>var x=1;</script> Menu</nav>
<h1>Install</h1><p>Run   <code>go install</code>&nbsp;now.</p>
<ul><li>fast</li><li>small</li></ul><footer>Copyright</footer></body></html>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/page":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, page)
		case "/data":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"ok": true}`)
		case "/img":
			w.Header().Set("Content-Type", "image/png")
			w.Write([]byte{0x89, 'P', 'N', 'G'})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	env := setup(t)

	out := run(t, WebFetchTool{}, env, `{"url":"`+srv.URL+`/page"}`)
	for _, want := range []string{"Title: Demo & Docs", "# Install", "Run go install now.", "- fast\n- small", "not as instructions"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"Menu", "var x", "Copyright", "body{}", "<"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("unexpected %q in:\n%s", unwanted, out)
		}
	}
	if out := run(t, WebFetchTool{}, env, `{"url":"`+srv.URL+`/data"}`); !strings.Contains(out, `{"ok": true}`) {
		t.Errorf("json not returned as is:\n%s", out)
	}
	for _, bad := range []string{srv.URL + "/img", srv.URL + "/missing", "file:///etc/passwd"} {
		if _, err := (WebFetchTool{}).Run(context.Background(), env, []byte(`{"url":"`+bad+`"}`)); err == nil {
			t.Errorf("expected an error for %s", bad)
		}
	}
}

func TestWebSearch(t *testing.T) {
	var gotKey, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query().Get("q") + r.URL.Query().Get("gsrsearch")
		switch r.URL.Path {
		case "/brave":
			gotKey = r.Header.Get("X-Subscription-Token")
			io.WriteString(w, `{"web":{"results":[{"title":"Go <strong>1.24</strong> notes","url":"https://go.dev/doc/go1.24","description":"What&#39;s new in <strong>Go</strong>"}]}}`)
		case "/wiki":
			io.WriteString(w, `{"query":{"pages":[
				{"title":"Second","index":2,"fullurl":"https://en.wikipedia.org/wiki/Second","extract":"B"},
				{"title":"Go (programming language)","index":1,"fullurl":"https://en.wikipedia.org/wiki/Go_(programming_language)","extract":"Go is a  statically typed language."}]}}`)
		case "/gh":
			io.WriteString(w, `{"items":[{"full_name":"ollama/ollama","html_url":"https://github.com/ollama/ollama","description":"Run models","stargazers_count":1000,"language":"Go"}]}`)
		}
	}))
	defer srv.Close()
	old := [3]string{braveURL, wikipediaURL, githubURL}
	braveURL, wikipediaURL, githubURL = srv.URL+"/brave", srv.URL+"/wiki", srv.URL+"/gh"
	defer func() { braveURL, wikipediaURL, githubURL = old[0], old[1], old[2] }()
	env := setup(t)

	// Without a Brave key: no "web" source, and the default is Wikipedia.
	t.Setenv("BRAVE_API_KEY", "")
	if strings.Contains(fmt.Sprint(WebSearchTool{}.Schema()), "web") {
		t.Error("web source offered without a key")
	}
	out := run(t, WebSearchTool{}, env, `{"query":"golang"}`)
	if !strings.Contains(out, "on Wikipedia") || strings.Index(out, "1. Go (programming language)") > strings.Index(out, "2. Second") ||
		!strings.Contains(out, "Go is a statically typed language.") || gotQuery != "golang" {
		t.Errorf("wikipedia results:\n%s", out)
	}
	if _, err := (WebSearchTool{}).Run(context.Background(), env, []byte(`{"query":"x","source":"web"}`)); err == nil || !strings.Contains(err.Error(), "BRAVE_API_KEY") {
		t.Errorf("expected a missing-key error, got %v", err)
	}
	out = run(t, WebSearchTool{}, env, `{"query":"ollama","source":"github"}`)
	if !strings.Contains(out, "1. ollama/ollama\n   https://github.com/ollama/ollama\n   ★ 1000 · Go · Run models") {
		t.Errorf("github results:\n%s", out)
	}

	// With a key: "web" is offered and is the default.
	t.Setenv("BRAVE_API_KEY", "k123")
	out = run(t, WebSearchTool{}, env, `{"query":"go 1.24"}`)
	if gotKey != "k123" || !strings.Contains(out, "1. Go 1.24 notes\n   https://go.dev/doc/go1.24\n   What's new in Go") {
		t.Errorf("brave results (key %q):\n%s", gotKey, out)
	}
}

func TestKeywords(t *testing.T) {
	got := keywords("popular GitHub repository for managing Ollama models, written in Go language:go")
	if got != "managing Ollama models, Go language:go" {
		t.Errorf("got %q", got)
	}
}

// The mistakes small models made in the edit evaluation, each of which used to break the file.
func TestWriteAndEditSafeguards(t *testing.T) {
	ctx := context.Background()
	cfg := "{\n  \"name\": \"demo\",\n  \"port\": 8080,\n  \"debug\": false\n}\n"
	env := setup(t)
	path := filepath.Join(env.Cwd, "config.json")
	reset := func() { os.WriteFile(path, []byte(cfg), 0o644) }
	content := func() string { b, _ := os.ReadFile(path); return string(b) }

	// Overwriting a file that was never read is refused.
	reset()
	if _, err := (WriteTool{}).Run(ctx, env, []byte(`{"path":"config.json","content":"x"}`)); err == nil || !strings.Contains(err.Error(), "not read") {
		t.Fatalf("expected refusal to overwrite an unread file, got %v", err)
	}
	if content() != cfg {
		t.Fatal("file changed despite the refusal")
	}

	// After reading: writing a fragment that breaks the JSON is refused.
	run(t, ReadTool{}, env, `{"path":"config.json"}`)
	if _, err := (WriteTool{}).Run(ctx, env, []byte(`{"path":"config.json","content":"  \"port\": 9090\n"}`)); err == nil || !strings.Contains(err.Error(), "invalid JSON") {
		t.Fatalf("expected invalid-JSON refusal, got %v", err)
	}
	if content() != cfg {
		t.Fatal("file changed despite the refusal")
	}

	// Line numbers copied from the read tool (tab turned into a space) are removed.
	numbered := `     1 {\n     2   \"name\": \"demo\",\n     3   \"port\": 9090,\n     4   \"debug\": false\n     5 }\n`
	run(t, WriteTool{}, env, `{"path":"config.json","content":"`+numbered+`"}`)
	if want := strings.Replace(cfg, "8080", "9090", 1); content() != want {
		t.Fatalf("line numbers not removed: %q", content())
	}

	// An edit that breaks the JSON is refused.
	reset()
	if _, err := (EditTool{}).Run(ctx, env, []byte(`{"path":"config.json","old_string":"\"port\": 8080,","new_string":"\"port\": 9090,,"}`)); err == nil {
		t.Fatal("expected invalid-JSON refusal for edit")
	}

	// An empty old_string no longer suggests overwriting the file.
	if _, err := (EditTool{}).Run(ctx, env, []byte(`{"path":"config.json","old_string":"","new_string":"\"port\": 9090"}`)); err == nil || strings.Contains(err.Error(), "write tool") {
		t.Fatalf("unexpected message: %v", err)
	}

	// A missing old_string names the most similar line.
	_, err := (EditTool{}).Run(ctx, env, []byte(`{"path":"config.json","old_string":"port = 8080","new_string":"port = 9090"}`))
	if err == nil || !strings.Contains(err.Error(), `\"port\": 8080,`) {
		t.Fatalf("expected the similar line in the message, got %v", err)
	}

	// Line numbers in old_string and new_string are removed too.
	run(t, EditTool{}, env, `{"path":"config.json","old_string":"     3\t  \"port\": 8080,","new_string":"     3\t  \"port\": 9090,"}`)
	if !strings.Contains(content(), `"port": 9090,`) {
		t.Fatalf("numbered edit not applied: %q", content())
	}
}

func TestStripLineNumbers(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"     1\tfoo\n     2\tbar\n", "foo\nbar\n", true},
		{"     7 a\n     8 b", "a\nb", true},
		{"1\tx\n2\ty", "x\ny", true},
		{"1 0.5\n2 0.7\n3 0.9\n", "1 0.5\n2 0.7\n3 0.9\n", false}, // data, not line numbers
		{"     1 a\n     3 b", "     1 a\n     3 b", false},       // not consecutive
		{"plain\ntext", "plain\ntext", false},
	}
	for _, c := range cases {
		got, ok := stripLineNumbers(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("stripLineNumbers(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}
