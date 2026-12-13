// Package agent runs the model <-> tools loop.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/stoilov/qubike/internal/memory"
	"github.com/stoilov/qubike/internal/ollama"
	"github.com/stoilov/qubike/internal/tools"
)

// Approval is the user's answer to a permission prompt.
type Approval int

const (
	Deny Approval = iota
	AllowOnce
	AllowAlways
)

// ApprovalRequest describes a tool call that needs the user's permission.
type ApprovalRequest struct {
	Tool    string
	Summary string
	// Preview is an optional diff of the change.
	Preview string
	// Path is the absolute file the call modifies ("" if not a file tool).
	Path string
	// OutsideRoot is set when Path is outside the project folder (Root).
	OutsideRoot bool
	Root        string
}

// TurnStats summarises the model calls made for one user message.
type TurnStats struct {
	Calls         int           // model requests
	OutputTokens  int           // tokens generated
	GenDuration   time.Duration // time spent generating output tokens
	Wall          time.Duration // total wall-clock time, including tools and approvals
	ContextTokens int           // estimated tokens in the conversation now
	NumCtx        int           // context window
}

// TokensPerSecond returns the generation speed.
func (s TurnStats) TokensPerSecond() float64 {
	if s.GenDuration <= 0 {
		return 0
	}
	return float64(s.OutputTokens) / s.GenDuration.Seconds()
}

// UI receives events from the agent and answers permission prompts.
type UI interface {
	AssistantText(s string)
	Thinking(s string)
	// EndMessage is called when a model response finished streaming.
	EndMessage()
	ToolStart(name, summary string)
	ToolResult(name, result string, err error)
	Approve(req ApprovalRequest) Approval
	Info(s string)
	// Status says what qubike is waiting for, for the activity indicator.
	Status(s string)
	// ServerOK reports whether the Ollama server answers while a reply is silent.
	ServerOK(ok bool)
	// Stats is called at the end of each user turn that reached the model.
	Stats(s TurnStats)
}

// Agent holds a conversation with a model and executes its tool calls.
type Agent struct {
	Client *ollama.Client
	Model  string
	Tools  *tools.Registry
	Env    *tools.Env
	UI     UI

	// NumCtx is the context window requested from Ollama (0 = server default).
	NumCtx int
	// TextMode makes the agent describe tools in the prompt and parse calls from text,
	// for models without native tool support.
	TextMode bool
	// SmallModel constrains every reply to one JSON action (a tool call or a final answer),
	// which small models follow far more reliably than free-form tool calling.
	SmallModel bool
	// AutoApprove skips permission prompts (except for files outside the project folder).
	AutoApprove bool
	// MaxSteps bounds the number of model calls per user turn.
	MaxSteps int
	// Options are extra Ollama model options, e.g. temperature or seed.
	Options map[string]any

	// Memory is the project's MEMORY.md, loaded into the system prompt (nil = none).
	Memory *memory.File

	Messages []ollama.Message
	allowed  map[string]bool

	// Detection of a model stuck repeating the same tool call.
	lastCall    string
	repeatCount int

	// Token counts from the last response.
	PromptTokens int
	OutputTokens int
}

const (
	maxRepeats      = 4
	maxParseRetries = 2
)

// New creates an agent.
func New(client *ollama.Client, model string, reg *tools.Registry, env *tools.Env, ui UI) *Agent {
	a := &Agent{
		Client:   client,
		Model:    model,
		Tools:    reg,
		Env:      env,
		UI:       ui,
		MaxSteps: 60,
		allowed:  map[string]bool{},
	}
	a.Reset()
	return a
}

// Reset clears the conversation (but keeps session permissions).
func (a *Agent) Reset() {
	a.Messages = []ollama.Message{{Role: "system", Content: a.systemPrompt()}}
	a.PromptTokens, a.OutputTokens = 0, 0
}

// AllowedTools returns tools the user approved for the whole session.
func (a *Agent) AllowedTools() []string {
	var out []string
	for _, t := range a.Tools.All() {
		if a.allowed[t.Name()] {
			out = append(out, t.Name())
		}
	}
	return out
}

func (a *Agent) systemPrompt() string {
	mem := ""
	if a.Memory != nil {
		mem = a.Memory.Load()
	}
	return SystemPrompt(a.Env, a.Tools, a.TextMode, a.SmallModel, mem)
}

func (a *Agent) options() map[string]any {
	opts := map[string]any{}
	for k, v := range a.Options {
		opts[k] = v
	}
	if a.NumCtx > 0 {
		opts["num_ctx"] = a.NumCtx
	}
	return opts
}

func (a *Agent) isTool(name string) bool {
	_, ok := a.Tools.Get(name)
	return ok
}

// ContextTokens estimates how many tokens the conversation currently uses.
func (a *Agent) ContextTokens() int {
	chars := 0
	for _, m := range a.Messages {
		chars += len(m.Content)
		for _, c := range m.ToolCalls {
			chars += len(c.Function.Arguments) + len(c.Function.Name)
		}
	}
	return max(a.PromptTokens+a.OutputTokens, chars/4)
}

// Run processes one user message, looping over tool calls until the model answers.
func (a *Agent) Run(ctx context.Context, input string) error {
	if a.NumCtx > 0 && a.ContextTokens() > a.NumCtx*8/10 && len(a.Messages) > 3 {
		a.UI.Info("Context is nearly full; compacting the conversation first...")
		if err := a.Compact(ctx, ""); err != nil {
			a.UI.Info("Compaction failed: " + err.Error())
		}
	}
	a.Messages = append(a.Messages, ollama.Message{Role: "user", Content: input})
	a.lastCall, a.repeatCount = "", 0

	stats := TurnStats{}
	start := time.Now()
	defer func() {
		if stats.Calls > 0 {
			stats.Wall = time.Since(start)
			stats.ContextTokens = a.ContextTokens()
			stats.NumCtx = a.NumCtx
			a.UI.Stats(stats)
		}
	}()
	parseRetries := 0

	for step := 0; step < a.MaxSteps; step++ {
		a.Messages[0].Content = a.systemPrompt()
		req := ollama.ChatRequest{Model: a.Model, Messages: a.Messages, Options: a.options()}
		if a.SmallModel {
			// Small models tend to answer from guesses, so the first step must use a tool.
			req.Format = a.Tools.ActionSchema(step > 0)
		} else if !a.TextMode {
			req.Tools = a.Tools.OllamaTools()
		}

		filter := &StreamFilter{Emit: func(k SegmentKind, s string) {
			switch k {
			case SegText:
				if !a.SmallModel { // small-model replies are JSON; the answer is shown once parsed
					a.UI.AssistantText(s)
				}
			case SegThinking:
				a.UI.Thinking(s)
			}
		}}
		a.UI.Status("waiting for " + a.Model)
		var lastChunk atomic.Int64
		started := time.Now().UnixNano()
		lastChunk.Store(started)
		stopWatch := a.watchServer(ctx, &lastChunk)
		msg, last, err := a.Client.Chat(ctx, req, func(ch ollama.ChatResponse) {
			// Ollama sends nothing while a native tool call is generated, and hidden text
			// (text-mode calls, small-model JSON) prints nothing; the indicator covers both.
			if lastChunk.Swap(time.Now().UnixNano()) == started {
				a.UI.Status(a.Model + " is writing")
			}
			if ch.Message.Thinking != "" {
				a.UI.Thinking(ch.Message.Thinking)
			}
			filter.Write(ch.Message.Content)
		})
		stopWatch()
		filter.Flush()
		a.UI.EndMessage()

		if err != nil {
			if !a.TextMode && ollama.IsToolsUnsupported(err) {
				a.UI.Info(fmt.Sprintf("%s has no native tool support; switching to text-based tool calling.", a.Model))
				a.TextMode = true
				step--
				continue
			}
			if errors.Is(ctx.Err(), context.Canceled) {
				if c := strings.TrimSpace(StripThink(msg.Content)); c != "" {
					a.Messages = append(a.Messages, ollama.Message{Role: "assistant", Content: c + "\n[interrupted by user]"})
				}
				return ctx.Err()
			}
			return err
		}
		a.PromptTokens, a.OutputTokens = last.PromptEvalCount, last.EvalCount
		stats.Calls++
		stats.OutputTokens += last.EvalCount
		stats.GenDuration += time.Duration(last.EvalDuration)

		content := StripThink(msg.Content)
		var parsed ParseResult
		a.Messages = append(a.Messages, ollama.Message{Role: "assistant", Content: content, ToolCalls: msg.ToolCalls})
		if a.SmallModel {
			parsed, content = parseAction(content)
			if len(parsed.Calls) == 0 && content != "" {
				a.UI.AssistantText(content)
				a.UI.EndMessage()
			}
		} else if len(msg.ToolCalls) == 0 {
			parsed = ParseTextCalls(content, a.isTool)
		}

		switch {
		case len(msg.ToolCalls) > 0:
			denied := false
			for _, c := range msg.ToolCalls {
				var res string
				if denied {
					res = "Skipped: the user denied an earlier tool call."
				} else {
					res, denied = a.execute(ctx, c.Function.Name, c.Function.Arguments)
				}
				a.Messages = append(a.Messages, ollama.Message{Role: "tool", Content: res, ToolName: c.Function.Name})
			}
			if denied {
				return nil
			}
		case len(parsed.Calls) > 0:
			var b strings.Builder
			denied := false
			for _, c := range parsed.Calls {
				var res string
				if denied {
					res = "Skipped: the user denied an earlier tool call."
				} else {
					res, denied = a.execute(ctx, c.Name, c.Args)
				}
				fmt.Fprintf(&b, "<tool_result name=%q>\n%s\n</tool_result>\n", c.Name, res)
			}
			for _, e := range parsed.Errors {
				fmt.Fprintf(&b, "<tool_error>Another tool call in your reply could not be read and was NOT executed: %s</tool_error>\n", e)
			}
			a.Messages = append(a.Messages, ollama.Message{Role: "user", Content: b.String()})
			if denied {
				return nil
			}
		case len(parsed.Errors) > 0:
			// The model tried to call a tool but wrote it wrongly. Tell it, rather than treating
			// the attempt as a normal answer (which leads to claims of edits that never happened).
			parseRetries++
			if parseRetries > maxParseRetries {
				a.UI.Info("The model's tool call still could not be read; stopping this turn. Nothing was executed.")
				return nil
			}
			a.UI.Info("Couldn't read the model's tool call (" + parsed.Errors[0] + "). Nothing was executed; asking the model to retry.")
			a.Messages = append(a.Messages, ollama.Message{Role: "user", Content: parseFeedback(parsed.Errors)})
		default:
			if strings.TrimSpace(content) == "" && strings.TrimSpace(msg.Thinking) == "" {
				a.UI.Info("(the model returned an empty response)")
			}
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	a.UI.Info(fmt.Sprintf("Stopped after %d steps. Send a message to continue.", a.MaxSteps))
	return nil
}

// watchServer checks that the Ollama server still answers while a reply has been silent for a
// while, so a lost connection shows up instead of an endless wait. It returns a stop function.
func (a *Agent) watchServer(ctx context.Context, lastChunk *atomic.Int64) func() {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(10 * time.Second)
		defer tick.Stop()
		ok := true
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			if time.Since(time.Unix(0, lastChunk.Load())) < 10*time.Second {
				continue
			}
			pctx, pcancel := context.WithTimeout(ctx, 5*time.Second)
			_, err := a.Client.ListModels(pctx)
			pcancel()
			if ctx.Err() != nil {
				return
			}
			if (err == nil) != ok {
				ok = err == nil
				a.UI.ServerOK(ok)
			}
		}
	}()
	return func() {
		cancel()
		<-done
		a.UI.ServerOK(true)
	}
}

func parseFeedback(errs []string) string {
	var b strings.Builder
	b.WriteString("[qubike] Your tool call could not be read, so NOTHING was executed (no file was written, no command was run):\n")
	for _, e := range errs {
		b.WriteString("- " + e + "\n")
	}
	b.WriteString("Write the call again as strict JSON, for example:\n" +
		"<tool_call>\n" +
		`{"name": "write", "arguments": {"path": "hello.py", "content": "print('hi')\n"}}` + "\n" +
		"</tool_call>\n" +
		`Use only double-quoted JSON strings (no """ or ''' strings) and write newlines inside strings as \n.`)
	return b.String()
}

// execute runs one tool call, asking for permission when required.
// It returns the result for the model and whether the turn must stop (user denied the call,
// or the model is stuck in a loop).
func (a *Agent) execute(ctx context.Context, name string, args json.RawMessage) (string, bool) {
	t, ok := a.Tools.Get(name)
	if !ok {
		var names []string
		for _, t := range a.Tools.All() {
			names = append(names, t.Name())
		}
		msg := fmt.Sprintf("Error: unknown tool %q. Available tools: %s", name, strings.Join(names, ", "))
		a.UI.ToolStart(name, "")
		a.UI.ToolResult(name, "", errors.New("unknown tool"))
		return msg, false
	}
	summary := t.Summary(a.Env, args)

	// Small local models sometimes loop on an identical call; nudge them, then stop the turn.
	key := t.Name() + ":" + canonicalJSON(args)
	if key == a.lastCall {
		a.repeatCount++
	} else {
		a.lastCall, a.repeatCount = key, 1
	}
	if a.repeatCount >= maxRepeats {
		a.UI.Info(fmt.Sprintf("The model repeated the same %s call %d times; stopping this turn.", t.Name(), a.repeatCount))
		return "Error: this exact tool call was repeated too many times and was not executed.", true
	}

	a.UI.ToolStart(t.Name(), summary)

	req := ApprovalRequest{Tool: t.Name(), Summary: summary, Root: a.Env.Root}
	if pt, ok := t.(tools.PathTool); ok {
		req.Path = pt.TargetPath(a.Env, args)
		req.OutsideRoot = req.Path != "" && !a.Env.InRoot(req.Path)
	}
	// Changes outside the project folder always ask, even with auto-approve or "always".
	if !t.ReadOnly() && (req.OutsideRoot || !a.AutoApprove && !a.allowed[t.Name()]) {
		if p, ok := t.(tools.Previewer); ok {
			req.Preview = p.Preview(a.Env, args)
		}
		ans := a.UI.Approve(req)
		if ans == AllowAlways && req.OutsideRoot {
			ans = AllowOnce // "always" only covers files inside the project folder
		}
		switch ans {
		case Deny:
			a.UI.ToolResult(t.Name(), "", errors.New("denied by user"))
			msg := "The user denied this tool call. Stop and wait for the user's instructions."
			if req.OutsideRoot {
				msg += fmt.Sprintf(" (%s is outside the project folder %s.)", req.Path, a.Env.Root)
			}
			return msg, true
		case AllowAlways:
			a.allowed[t.Name()] = true
		}
	}

	out, err := t.Run(ctx, a.Env, args)
	a.UI.ToolResult(t.Name(), out, err)
	if err != nil {
		out = "Error: " + err.Error()
	}
	if a.repeatCount >= 2 {
		out += fmt.Sprintf("\n\n[Note: you have made this exact %s call %d times in a row. Do not repeat it; use the result above to move on, or answer the user.]", t.Name(), a.repeatCount)
	}
	return out, false
}

// canonicalJSON normalises arguments so equivalent calls compare equal.
func canonicalJSON(raw json.RawMessage) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

const compactPrompt = `Summarize our conversation so far so that work can continue in a fresh context. Include:
- The user's goals and requests, in order
- Key decisions, findings and the current state of the work
- Files that were read, created or modified (with paths) and important code details
- Errors encountered and how they were resolved
- What remains to be done next
Be thorough but concise. Reply with the summary only and do not call any tools.`

// Compact replaces the conversation with a model-written summary.
func (a *Agent) Compact(ctx context.Context, focus string) error {
	if len(a.Messages) <= 1 {
		return nil
	}
	prompt := compactPrompt
	if focus != "" {
		prompt += "\nPay special attention to: " + focus
	}
	msgs := append(append([]ollama.Message{}, a.Messages...), ollama.Message{Role: "user", Content: prompt})
	msg, _, err := a.Client.Chat(ctx, ollama.ChatRequest{Model: a.Model, Messages: msgs, Options: a.options()}, nil)
	if err != nil {
		return err
	}
	summary := strings.TrimSpace(StripThink(msg.Content))
	if summary == "" {
		return errors.New("model returned an empty summary")
	}
	a.Reset()
	a.Messages = append(a.Messages,
		ollama.Message{Role: "user", Content: "This session continues from an earlier conversation. Summary of it:\n\n" + summary},
		ollama.Message{Role: "assistant", Content: "Understood. I have the context from the summary and will continue from there."},
	)
	return nil
}

// ReplyText returns the text a user should see for a saved assistant message. In
// small-model mode, answers are stored as {"action": "reply", "message": ...}; this
// returns the message. Anything else is returned unchanged.
func ReplyText(content string) string {
	t := strings.TrimSpace(content)
	if !strings.HasPrefix(t, "{") {
		return content
	}
	var act struct {
		Action  string `json:"action"`
		Message string `json:"message"`
	}
	if json.Unmarshal([]byte(t), &act) == nil && act.Action == "reply" && act.Message != "" {
		return act.Message
	}
	return content
}

// parseAction reads a small-model reply: a tool call, or the final answer's text.
func parseAction(content string) (ParseResult, string) {
	var act struct {
		Action    string          `json:"action"`
		Arguments json.RawMessage `json:"arguments"`
		Message   string          `json:"message"`
	}
	if err := json.Unmarshal([]byte(content), &act); err != nil {
		return ParseResult{Errors: []string{"the reply was not one valid JSON object: " + err.Error()}}, ""
	}
	if act.Action == "reply" || act.Action == "" {
		return ParseResult{}, act.Message
	}
	return ParseResult{Calls: []TextCall{{Name: act.Action, Args: act.Arguments}}}, ""
}
