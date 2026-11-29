// Package agent runs the model <-> tools loop.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/stoilov/clod-kod/internal/ollama"
	"github.com/stoilov/clod-kod/internal/tools"
)

// Approval is the user's answer to a permission prompt.
type Approval int

const (
	Deny Approval = iota
	AllowOnce
	AllowAlways
)

// UI receives events from the agent and answers permission prompts.
type UI interface {
	AssistantText(s string)
	Thinking(s string)
	// EndMessage is called when a model response finished streaming.
	EndMessage()
	ToolStart(name, summary string)
	ToolResult(name, result string, err error)
	Approve(name, summary, preview string) Approval
	Info(s string)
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
	// AutoApprove skips permission prompts.
	AutoApprove bool
	// MaxSteps bounds the number of model calls per user turn.
	MaxSteps int

	Messages []ollama.Message
	allowed  map[string]bool

	// Detection of a model stuck repeating the same tool call.
	lastCall    string
	repeatCount int

	// Token counts from the last response.
	PromptTokens int
	OutputTokens int
}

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
	return SystemPrompt(a.Env, a.Tools, a.TextMode)
}

func (a *Agent) options() map[string]any {
	if a.NumCtx > 0 {
		return map[string]any{"num_ctx": a.NumCtx}
	}
	return nil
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

	for step := 0; step < a.MaxSteps; step++ {
		a.Messages[0].Content = a.systemPrompt()
		req := ollama.ChatRequest{Model: a.Model, Messages: a.Messages, Options: a.options()}
		if !a.TextMode {
			req.Tools = a.Tools.OllamaTools()
		}

		filter := &StreamFilter{Emit: func(k SegmentKind, s string) {
			switch k {
			case SegText:
				a.UI.AssistantText(s)
			case SegThinking:
				a.UI.Thinking(s)
			}
		}}
		msg, last, err := a.Client.Chat(ctx, req, func(ch ollama.ChatResponse) {
			if ch.Message.Thinking != "" {
				a.UI.Thinking(ch.Message.Thinking)
			}
			filter.Write(ch.Message.Content)
		})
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

		content := StripThink(msg.Content)
		var textCalls []TextCall
		if len(msg.ToolCalls) == 0 {
			textCalls = ParseTextCalls(content)
		}
		a.Messages = append(a.Messages, ollama.Message{Role: "assistant", Content: content, ToolCalls: msg.ToolCalls})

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
		case len(textCalls) > 0:
			var b strings.Builder
			denied := false
			for _, c := range textCalls {
				var res string
				if denied {
					res = "Skipped: the user denied an earlier tool call."
				} else {
					res, denied = a.execute(ctx, c.Name, c.Args)
				}
				fmt.Fprintf(&b, "<tool_result name=%q>\n%s\n</tool_result>\n", c.Name, res)
			}
			a.Messages = append(a.Messages, ollama.Message{Role: "user", Content: b.String()})
			if denied {
				return nil
			}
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

	if !t.ReadOnly() && !a.AutoApprove && !a.allowed[t.Name()] {
		preview := ""
		if p, ok := t.(tools.Previewer); ok {
			preview = p.Preview(a.Env, args)
		}
		switch a.UI.Approve(t.Name(), summary, preview) {
		case Deny:
			a.UI.ToolResult(t.Name(), "", errors.New("denied by user"))
			return "The user denied this tool call. Stop and wait for the user's instructions.", true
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

const maxRepeats = 4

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
