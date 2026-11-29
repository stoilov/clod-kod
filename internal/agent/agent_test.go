package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stoilov/clod-kod/internal/ollama"
	"github.com/stoilov/clod-kod/internal/tools"
)

func TestParseTextCalls(t *testing.T) {
	cases := map[string]struct {
		in   string
		name string
		n    int
	}{
		"tagged":   {"Let me look.\n<tool_call>\n{\"name\": \"ls\", \"arguments\": {\"path\": \".\"}}\n</tool_call>", "ls", 1},
		"unclosed": {"<tool_call>{\"name\": \"read\", \"arguments\": {\"path\": \"a\"}}", "read", 1},
		"two":      {"<tool_call>{\"name\":\"ls\",\"arguments\":{}}</tool_call><tool_call>{\"name\":\"glob\",\"arguments\":{\"pattern\":\"*\"}}</tool_call>", "ls", 2},
		"fenced":   {"```json\n{\"name\": \"bash\", \"parameters\": {\"command\": \"ls\"}}\n```", "bash", 1},
		"bare":     {"{\"name\": \"grep\", \"arguments\": \"{\\\"pattern\\\": \\\"x\\\"}\"}", "grep", 1},
		"wrapped":  {"<tool_call>{\"function\": {\"name\": \"ls\", \"arguments\": {}}}</tool_call>", "ls", 1},
		"none":     {"Here is some {json-ish} text but no call.", "", 0},
	}
	for name, c := range cases {
		got := ParseTextCalls(c.in)
		if len(got) != c.n {
			t.Errorf("%s: got %d calls, want %d", name, len(got), c.n)
			continue
		}
		if c.n > 0 && got[0].Name != c.name {
			t.Errorf("%s: got name %q, want %q", name, got[0].Name, c.name)
		}
	}
	got := ParseTextCalls("{\"name\": \"grep\", \"arguments\": \"{\\\"pattern\\\": \\\"x\\\"}\"}")
	if string(got[0].Args) != `{"pattern":"x"}` {
		t.Errorf("string-encoded arguments not decoded: %s", got[0].Args)
	}
}

func TestStreamFilterSplitTags(t *testing.T) {
	var text, think, call strings.Builder
	f := &StreamFilter{Emit: func(k SegmentKind, s string) {
		switch k {
		case SegText:
			text.WriteString(s)
		case SegThinking:
			think.WriteString(s)
		case SegToolCall:
			call.WriteString(s)
		}
	}}
	input := "<think>hmm</think>Hello <tool_call>{\"name\":\"ls\"}</tool_call> done <to"
	for _, r := range input { // feed one byte at a time to exercise partial tags
		f.Write(string(r))
	}
	f.Flush()
	if think.String() != "hmm" || text.String() != "Hello  done <to" || call.String() != `{"name":"ls"}` {
		t.Fatalf("text=%q think=%q call=%q", text.String(), think.String(), call.String())
	}
}

// fakeUI records events and approves everything.
type fakeUI struct {
	mu    sync.Mutex
	text  strings.Builder
	tools []string
	infos []string
}

func (u *fakeUI) AssistantText(s string)                  { u.mu.Lock(); u.text.WriteString(s); u.mu.Unlock() }
func (u *fakeUI) Thinking(string)                         {}
func (u *fakeUI) EndMessage()                             {}
func (u *fakeUI) ToolStart(n, s string)                   { u.tools = append(u.tools, n+":"+s) }
func (u *fakeUI) ToolResult(string, string, error)        {}
func (u *fakeUI) Approve(string, string, string) Approval { return AllowOnce }
func (u *fakeUI) Info(s string)                           { u.infos = append(u.infos, s) }

// fakeOllama replays scripted responses. If nativeTools is false, requests with tools fail
// the way Ollama does for models without tool support.
func fakeOllama(t *testing.T, nativeTools bool, replies []ollama.Message) (*httptest.Server, *[]ollama.ChatRequest) {
	var mu sync.Mutex
	var reqs []ollama.ChatRequest
	i := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req ollama.ChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("bad request: %v", err)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(req.Tools) > 0 && !nativeTools {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"registry.ollama.ai/library/fake:latest does not support tools"}`)
			return
		}
		reqs = append(reqs, req)
		if i >= len(replies) {
			t.Errorf("unexpected extra request %d", i)
			fmt.Fprint(w, `{"message":{"role":"assistant","content":"?"},"done":true}`+"\n")
			return
		}
		m := replies[i]
		i++
		// Stream content in two chunks, then a final chunk with tool calls and counts.
		half := len(m.Content) / 2
		enc := json.NewEncoder(w)
		enc.Encode(ollama.ChatResponse{Message: ollama.Message{Role: "assistant", Content: m.Content[:half]}})
		enc.Encode(ollama.ChatResponse{Message: ollama.Message{Role: "assistant", Content: m.Content[half:], ToolCalls: m.ToolCalls}})
		enc.Encode(ollama.ChatResponse{Done: true, PromptEvalCount: 100, EvalCount: 10})
	}))
	t.Cleanup(srv.Close)
	return srv, &reqs
}

func TestAgentNativeToolLoop(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hello world\n"), 0o644)
	srv, reqs := fakeOllama(t, true, []ollama.Message{
		{Content: "", ToolCalls: []ollama.ToolCall{{Function: ollama.ToolCallFunction{Name: "read", Arguments: json.RawMessage(`{"path":"hello.txt"}`)}}}},
		{Content: "", ToolCalls: []ollama.ToolCall{{Function: ollama.ToolCallFunction{Name: "edit", Arguments: json.RawMessage(`{"path":"hello.txt","old_string":"world","new_string":"clod"}`)}}}},
		{Content: "Done: replaced world with clod."},
	})
	ui := &fakeUI{}
	a := New(ollama.New(srv.URL), "fake", tools.Default(), tools.NewEnv(dir), ui)
	a.NumCtx = 8192
	if err := a.Run(context.Background(), "change world to clod in hello.txt"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "hello.txt"))
	if string(data) != "hello clod\n" {
		t.Fatalf("file not edited: %q", data)
	}
	if !strings.Contains(ui.text.String(), "Done: replaced") {
		t.Fatalf("final text missing: %q", ui.text.String())
	}
	if len(*reqs) != 3 {
		t.Fatalf("expected 3 model calls, got %d", len(*reqs))
	}
	last := (*reqs)[2]
	if len(last.Tools) == 0 || last.Options["num_ctx"] != float64(8192) {
		t.Fatalf("tools/options not sent: %+v", last.Options)
	}
	// History: system, user, assistant(call), tool, assistant(call), tool
	tm := last.Messages[3]
	if tm.Role != "tool" || tm.ToolName != "read" || !strings.Contains(tm.Content, "hello world") {
		t.Fatalf("bad tool message: %+v", tm)
	}
}

func TestAgentFallsBackToTextTools(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644)
	srv, reqs := fakeOllama(t, false, []ollama.Message{
		{Content: "I'll list files.\n<tool_call>\n{\"name\": \"ls\", \"arguments\": {}}\n</tool_call>"},
		{Content: "There is one file: a.go"},
	})
	ui := &fakeUI{}
	a := New(ollama.New(srv.URL), "fake", tools.Default(), tools.NewEnv(dir), ui)
	if err := a.Run(context.Background(), "what files are here?"); err != nil {
		t.Fatal(err)
	}
	if !a.TextMode {
		t.Fatal("agent did not switch to text mode")
	}
	if len(*reqs) != 2 {
		t.Fatalf("expected 2 successful model calls, got %d", len(*reqs))
	}
	if !strings.Contains((*reqs)[0].Messages[0].Content, "<tool_call>") {
		t.Fatal("system prompt lacks text tool instructions")
	}
	res := (*reqs)[1].Messages[len((*reqs)[1].Messages)-1]
	if res.Role != "user" || !strings.Contains(res.Content, `<tool_result name="ls">`) || !strings.Contains(res.Content, "a.go") {
		t.Fatalf("bad tool result message: %+v", res)
	}
	if strings.Contains(ui.text.String(), "<tool_call>") || strings.Contains(ui.text.String(), `"arguments"`) {
		t.Fatalf("tool call markup leaked to the UI: %q", ui.text.String())
	}
}

func TestAgentStopsRepeatedCalls(t *testing.T) {
	call := ollama.Message{ToolCalls: []ollama.ToolCall{{Function: ollama.ToolCallFunction{Name: "ls", Arguments: json.RawMessage(`{"path":"."}`)}}}}
	replies := make([]ollama.Message, 10)
	for i := range replies {
		replies[i] = call
	}
	srv, reqs := fakeOllama(t, true, replies)
	a := New(ollama.New(srv.URL), "fake", tools.Default(), tools.NewEnv(t.TempDir()), &fakeUI{})
	if err := a.Run(context.Background(), "list"); err != nil {
		t.Fatal(err)
	}
	if n := len(*reqs); n != maxRepeats {
		t.Fatalf("expected the loop to stop after %d calls, got %d", maxRepeats, n)
	}
	last := a.Messages[len(a.Messages)-3] // tool result of the 3rd call
	if !strings.Contains(last.Content, "Do not repeat it") {
		t.Fatalf("expected a repetition note, got %q", last.Content)
	}
}
