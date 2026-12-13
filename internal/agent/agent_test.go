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
	"time"

	"github.com/stoilov/qubike/internal/memory"
	"github.com/stoilov/qubike/internal/ollama"
	"github.com/stoilov/qubike/internal/tools"
)

func TestParseTextCalls(t *testing.T) {
	cases := map[string]struct {
		in   string
		name string
		n    int
	}{
		"tagged":     {"Let me look.\n<tool_call>\n{\"name\": \"ls\", \"arguments\": {\"path\": \".\"}}\n</tool_call>", "ls", 1},
		"unclosed":   {"<tool_call>{\"name\": \"read\", \"arguments\": {\"path\": \"a\"}}", "read", 1},
		"two":        {"<tool_call>{\"name\":\"ls\",\"arguments\":{}}</tool_call><tool_call>{\"name\":\"glob\",\"arguments\":{\"pattern\":\"*\"}}</tool_call>", "ls", 2},
		"fenced":     {"```json\n{\"name\": \"bash\", \"parameters\": {\"command\": \"ls\"}}\n```", "bash", 1},
		"bash fence": {"Run it:\n```bash\n{\"name\": \"bash\", \"arguments\": {\"command\": \"ls\"}}\n```", "bash", 1},
		"in prose":   {"I will use edit:\n\n{\"name\": \"edit\", \"parameters\": {\"path\": \"c.json\", \"old_string\": \"a\", \"new_string\": \"b\"}}", "edit", 1},
		"bare":       {"{\"name\": \"grep\", \"arguments\": \"{\\\"pattern\\\": \\\"x\\\"}\"}", "grep", 1},
		"wrapped":    {"<tool_call>{\"function\": {\"name\": \"ls\", \"arguments\": {}}}</tool_call>", "ls", 1},
		"none":       {"Here is some {json-ish} text but no call.", "", 0},
	}
	for name, c := range cases {
		res := ParseTextCalls(c.in, knownTool)
		got := res.Calls
		if len(res.Errors) > 0 {
			t.Errorf("%s: unexpected errors %v", name, res.Errors)
		}
		if len(got) != c.n {
			t.Errorf("%s: got %d calls, want %d", name, len(got), c.n)
			continue
		}
		if c.n > 0 && got[0].Name != c.name {
			t.Errorf("%s: got name %q, want %q", name, got[0].Name, c.name)
		}
	}
	got := ParseTextCalls("{\"name\": \"grep\", \"arguments\": \"{\\\"pattern\\\": \\\"x\\\"}\"}", knownTool).Calls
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

func knownTool(name string) bool {
	_, ok := tools.Default().Get(name)
	return ok
}

// The exact malformed call a 1.5B model produced in a real session: a fenced block with a
// Python triple-quoted string.
const pythonStyleCall = "It looks like the script was executed successfully.\n\n```json\n" + `{
    "name": "write",
    "arguments": {
        "path": "random_list.py",
        "content": """
# Import necessary modules
import random

random_numbers = [random.randint(1, 100) for _ in range(10)]
random_numbers.sort()
print(sorted(random_numbers))
"""
    }
}` + "\n```\n\nAfter running this script again, it should update the file."

func TestParseRepairsPythonStyleCall(t *testing.T) {
	res := ParseTextCalls(pythonStyleCall, knownTool)
	if len(res.Errors) > 0 || len(res.Calls) != 1 {
		t.Fatalf("calls=%d errors=%v", len(res.Calls), res.Errors)
	}
	var args struct{ Path, Content string }
	if err := json.Unmarshal(res.Calls[0].Args, &args); err != nil {
		t.Fatal(err)
	}
	if args.Path != "random_list.py" || !strings.HasPrefix(args.Content, "# Import necessary modules\nimport random\n") {
		t.Fatalf("bad args: %+v", args)
	}
}

func TestParseRepairs(t *testing.T) {
	for name, in := range map[string]string{
		"raw newline in string": "<tool_call>{\"name\": \"write\", \"arguments\": {\"path\": \"a\", \"content\": \"line1\nline2\"}}</tool_call>",
		"trailing comma":        "<tool_call>{\"name\": \"ls\", \"arguments\": {\"path\": \".\",},}</tool_call>",
	} {
		res := ParseTextCalls(in, knownTool)
		if len(res.Calls) != 1 || len(res.Errors) != 0 {
			t.Errorf("%s: calls=%d errors=%v", name, len(res.Calls), res.Errors)
		}
	}
}

func TestParseReportsUnreadableCalls(t *testing.T) {
	res := ParseTextCalls("<tool_call>{\"name\": \"write\", \"arguments\": {\"path\": </tool_call>", knownTool)
	if len(res.Calls) != 0 || len(res.Errors) != 1 {
		t.Fatalf("broken tagged call: calls=%d errors=%v", len(res.Calls), res.Errors)
	}
	res = ParseTextCalls("```json\n{\"name\": \"bash\", \"arguments\": {\"command\": ls}}\n```", knownTool)
	if len(res.Calls) != 0 || len(res.Errors) != 1 {
		t.Fatalf("broken fenced call: calls=%d errors=%v", len(res.Calls), res.Errors)
	}
	// JSON that does not name one of our tools is an example, not a call.
	res = ParseTextCalls("Example config:\n```json\n{\"name\": \"my-app\", \"version\": 1}\n```", knownTool)
	if len(res.Calls) != 0 || len(res.Errors) != 0 {
		t.Fatalf("example JSON treated as call: calls=%d errors=%v", len(res.Calls), res.Errors)
	}
}

// fakeUI records events and answers approvals with answer (AllowOnce by default).
type fakeUI struct {
	mu        sync.Mutex
	text      strings.Builder
	tools     []string
	infos     []string
	approvals []ApprovalRequest
	stats     []TurnStats
	answer    *Approval
}

func (u *fakeUI) AssistantText(s string)           { u.mu.Lock(); u.text.WriteString(s); u.mu.Unlock() }
func (u *fakeUI) Thinking(string)                  {}
func (u *fakeUI) EndMessage()                      {}
func (u *fakeUI) ToolStart(n, s string)            { u.tools = append(u.tools, n+":"+s) }
func (u *fakeUI) ToolResult(string, string, error) {}
func (u *fakeUI) Info(s string)                    { u.infos = append(u.infos, s) }
func (u *fakeUI) Status(string)                    {}
func (u *fakeUI) ServerOK(bool)                    {}
func (u *fakeUI) Stats(s TurnStats)                { u.stats = append(u.stats, s) }
func (u *fakeUI) Approve(r ApprovalRequest) Approval {
	u.approvals = append(u.approvals, r)
	if u.answer != nil {
		return *u.answer
	}
	return AllowOnce
}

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
		enc.Encode(ollama.ChatResponse{Done: true, PromptEvalCount: 100, EvalCount: 10, EvalDuration: int64(500 * time.Millisecond)})
	}))
	t.Cleanup(srv.Close)
	return srv, &reqs
}

func TestAgentNativeToolLoop(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hello world\n"), 0o644)
	srv, reqs := fakeOllama(t, true, []ollama.Message{
		{Content: "", ToolCalls: []ollama.ToolCall{{Function: ollama.ToolCallFunction{Name: "read", Arguments: json.RawMessage(`{"path":"hello.txt"}`)}}}},
		{Content: "", ToolCalls: []ollama.ToolCall{{Function: ollama.ToolCallFunction{Name: "edit", Arguments: json.RawMessage(`{"path":"hello.txt","old_string":"world","new_string":"qubike"}`)}}}},
		{Content: "Done: replaced world with qubike."},
	})
	ui := &fakeUI{}
	a := New(ollama.New(srv.URL), "fake", tools.Default(), tools.NewEnv(dir), ui)
	a.NumCtx = 8192
	if err := a.Run(context.Background(), "change world to qubike in hello.txt"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "hello.txt"))
	if string(data) != "hello qubike\n" {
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

func TestAgentAsksModelToRetryUnreadableCall(t *testing.T) {
	dir := t.TempDir()
	srv, reqs := fakeOllama(t, true, []ollama.Message{
		{Content: "```json\n{\"name\": \"bash\", \"arguments\": {\"command\": python3 x.py}}\n```"},
		{Content: "", ToolCalls: []ollama.ToolCall{{Function: ollama.ToolCallFunction{Name: "ls", Arguments: json.RawMessage(`{}`)}}}},
		{Content: "Done."},
	})
	ui := &fakeUI{}
	a := New(ollama.New(srv.URL), "fake", tools.Default(), tools.NewEnv(dir), ui)
	if err := a.Run(context.Background(), "run it"); err != nil {
		t.Fatal(err)
	}
	if len(*reqs) != 3 {
		t.Fatalf("expected 3 model calls, got %d", len(*reqs))
	}
	fb := (*reqs)[1].Messages[len((*reqs)[1].Messages)-1]
	if fb.Role != "user" || !strings.Contains(fb.Content, "NOTHING was executed") {
		t.Fatalf("no retry feedback sent: %+v", fb)
	}
}

func TestAgentGivesUpOnRepeatedUnreadableCalls(t *testing.T) {
	bad := ollama.Message{Content: "<tool_call>{\"name\": \"write\", broken</tool_call>"}
	srv, reqs := fakeOllama(t, true, []ollama.Message{bad, bad, bad, bad})
	a := New(ollama.New(srv.URL), "fake", tools.Default(), tools.NewEnv(t.TempDir()), &fakeUI{})
	if err := a.Run(context.Background(), "write it"); err != nil {
		t.Fatal(err)
	}
	if len(*reqs) != maxParseRetries+1 {
		t.Fatalf("expected %d model calls, got %d", maxParseRetries+1, len(*reqs))
	}
}

func TestAgentStats(t *testing.T) {
	srv, _ := fakeOllama(t, true, []ollama.Message{
		{ToolCalls: []ollama.ToolCall{{Function: ollama.ToolCallFunction{Name: "ls", Arguments: json.RawMessage(`{}`)}}}},
		{Content: "ok"},
	})
	ui := &fakeUI{}
	a := New(ollama.New(srv.URL), "fake", tools.Default(), tools.NewEnv(t.TempDir()), ui)
	a.NumCtx = 4096
	if err := a.Run(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	if len(ui.stats) != 1 {
		t.Fatalf("expected one stats event, got %d", len(ui.stats))
	}
	s := ui.stats[0]
	if s.Calls != 2 || s.OutputTokens != 20 || s.TokensPerSecond() != 20 || s.NumCtx != 4096 || s.ContextTokens == 0 {
		t.Fatalf("bad stats: %+v (tok/s %.1f)", s, s.TokensPerSecond())
	}
}

func TestOutsideProjectAlwaysAsks(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "stray.py")
	inside := filepath.Join(root, "ok.py")
	srv, _ := fakeOllama(t, true, []ollama.Message{
		{ToolCalls: []ollama.ToolCall{{Function: ollama.ToolCallFunction{Name: "write",
			Arguments: json.RawMessage(fmt.Sprintf(`{"path":%q,"content":"x"}`, inside))}}}},
		{ToolCalls: []ollama.ToolCall{{Function: ollama.ToolCallFunction{Name: "write",
			Arguments: json.RawMessage(fmt.Sprintf(`{"path":%q,"content":"x"}`, outside))}}}},
	})
	deny := Deny
	ui := &fakeUI{answer: &deny}
	a := New(ollama.New(srv.URL), "fake", tools.Default(), tools.NewEnv(root), ui)
	a.AutoApprove = true // like --yes / /yolo
	if err := a.Run(context.Background(), "write files"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(inside); err != nil {
		t.Fatalf("inside write should be auto-approved: %v", err)
	}
	if len(ui.approvals) != 1 || !ui.approvals[0].OutsideRoot || ui.approvals[0].Path != outside {
		t.Fatalf("outside write did not ask with the full path: %+v", ui.approvals)
	}
	if _, err := os.Stat(outside); err == nil {
		t.Fatal("denied outside write was executed")
	}
}

func TestMemoryInSystemPrompt(t *testing.T) {
	mem := memory.ForProject(t.TempDir(), "p")
	if err := mem.Append("build with make"); err != nil {
		t.Fatal(err)
	}
	srv, reqs := fakeOllama(t, true, []ollama.Message{{Content: "ok"}})
	a := New(ollama.New(srv.URL), "fake", tools.Default(), tools.NewEnv(t.TempDir()), &fakeUI{})
	a.Memory = mem
	if err := a.Run(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	if sys := (*reqs)[0].Messages[0].Content; !strings.Contains(sys, "# Memory") || !strings.Contains(sys, "- build with make") {
		t.Fatalf("memory not in the system prompt:\n%s", sys)
	}
}

func TestAgentSmallModelMode(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hello world\n"), 0o644)
	srv, reqs := fakeOllama(t, true, []ollama.Message{
		{Content: `{"action": "read", "arguments": {"path": "hello.txt"}}`},
		{Content: `{"action": "reply", "message": "It says hello world."}`},
	})
	ui := &fakeUI{}
	a := New(ollama.New(srv.URL), "fake", tools.Default(), tools.NewEnv(dir), ui)
	a.SmallModel = true
	if err := a.Run(context.Background(), "what does hello.txt say?"); err != nil {
		t.Fatal(err)
	}
	if got := ui.text.String(); got != "It says hello world." {
		t.Fatalf("only the answer should be shown, got %q", got)
	}
	if len(ui.tools) != 1 || ui.tools[0] != "read:hello.txt" {
		t.Fatalf("expected one read call, got %v", ui.tools)
	}
	req := (*reqs)[1]
	if req.Format == nil || len(req.Tools) != 0 {
		t.Fatal("small-model mode should constrain the format and send no native tools")
	}
	if res := req.Messages[3]; !strings.Contains(res.Content, "hello world") {
		t.Fatalf("tool result not sent back: %+v", res)
	}
}

func TestReplyText(t *testing.T) {
	cases := map[string]string{
		`{"action": "reply", "message": "hello.py prints hi."}`: "hello.py prints hi.",
		`  {"action":"reply","message":"x"}  `:                  "x",
		"plain answer":                                          "plain answer",
		`{"action": "read", "arguments": {"path": "a.py"}}`:     `{"action": "read", "arguments": {"path": "a.py"}}`,
		`{"not": "an action"}`:                                  `{"not": "an action"}`,
		`{broken`:                                               `{broken`,
	}
	for in, want := range cases {
		if got := ReplyText(in); got != want {
			t.Errorf("ReplyText(%q) = %q, want %q", in, got, want)
		}
	}
}
