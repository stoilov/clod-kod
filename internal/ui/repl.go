package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stoilov/clod-kod/internal/agent"
	"github.com/stoilov/clod-kod/internal/config"
	"github.com/stoilov/clod-kod/internal/ollama"
	"github.com/stoilov/clod-kod/internal/session"
	"github.com/stoilov/clod-kod/internal/tools"
)

// Version is the program version.
const Version = "0.1.0"

// REPL is the interactive session.
type REPL struct {
	Term   *Term
	Agent  *agent.Agent
	Client *ollama.Client
	Config config.Config

	// Sessions saves the conversation after every turn; nil disables saving.
	Sessions *session.Store
	Session  *session.Session

	mu        sync.Mutex
	cancel    context.CancelFunc
	lastSigAt time.Time
}

type command struct {
	name  string
	args  string
	help  string
	run   func(r *REPL, arg string) (quit bool)
	alias []string
}

var commands []command

func init() {
	commands = []command{
		{name: "help", help: "Show this help", run: (*REPL).cmdHelp, alias: []string{"?"}},
		{name: "model", args: "[name]", help: "Show or switch the model (pick from a list without a name)", run: (*REPL).cmdModel},
		{name: "models", help: "List models installed in Ollama", run: (*REPL).cmdModels},
		{name: "clear", help: "Start a new conversation (the current one stays saved)", run: (*REPL).cmdClear, alias: []string{"reset", "new"}},
		{name: "resume", args: "[number]", help: "Resume an earlier conversation in this folder", run: (*REPL).cmdResume, alias: []string{"continue"}},
		{name: "remember", args: "<note>", help: "Save a note to this project's memory (loaded every session)", run: (*REPL).cmdRemember},
		{name: "memory", help: "Show this project's memory and where it is stored", run: (*REPL).cmdMemory},
		{name: "compact", args: "[focus]", help: "Summarize the conversation to free up context", run: (*REPL).cmdCompact},
		{name: "status", help: "Show model, context usage and settings", run: (*REPL).cmdStatus},
		{name: "ctx", args: "[tokens]", help: "Show or set the context window (num_ctx) sent to Ollama", run: (*REPL).cmdCtx},
		{name: "init", help: "Analyze the project and write an AGENTS.md instructions file", run: (*REPL).cmdInit},
		{name: "tools", help: "List available tools", run: (*REPL).cmdTools},
		{name: "yolo", help: "Toggle auto-approval of all tool calls", run: (*REPL).cmdYolo},
		{name: "stats", help: "Toggle the tokens/speed/context line after each answer", run: (*REPL).cmdStats},
		{name: "think", help: "Toggle showing the model's reasoning", run: (*REPL).cmdThink},
		{name: "smallmode", help: "Toggle small-model mode (each reply is one JSON tool call or answer)", run: (*REPL).cmdSmallMode},
		{name: "textmode", help: "Toggle text-based tool calling (for models without native tools)", run: (*REPL).cmdTextMode},
		{name: "exit", help: "Quit", run: func(*REPL, string) bool { return true }, alias: []string{"quit", "q"}},
	}
}

func findCommand(name string) *command {
	for i := range commands {
		c := &commands[i]
		if c.name == name {
			return c
		}
		for _, a := range c.alias {
			if a == name {
				return c
			}
		}
	}
	return nil
}

// Banner prints the welcome screen.
func (r *REPL) Banner() {
	t := r.Term
	t.Printf("%s %s", t.c(bold+magenta, "✻ clod"), t.c(gray, "v"+Version+" — a terminal coding agent for local models"))
	t.Dimf("  model: %s (%s)  ·  ollama: %s", r.Agent.Model, ToolMode(r.Agent), r.Client.Host)
	t.Dimf("  project folder: %s  (files outside it always need approval)", r.Agent.Env.Root)
	if name, _ := agent.ProjectInstructions(r.Agent.Env.Root); name != "" {
		t.Dimf("  loaded project instructions from %s", name)
	}
	if r.Agent.Memory != nil && r.Agent.Memory.Load() != "" {
		t.Dimf("  loaded memory (/memory to view)")
	}
	t.Dimf("  /help for commands · !cmd runs a shell command · end a line with \\ for multi-line · ctrl+d to quit")
}

// Loop runs the interactive session until the user quits.
func (r *REPL) Loop() {
	r.handleSignals()
	for {
		input, err := r.readInput()
		if err != nil {
			r.Term.Printf("")
			return
		}
		input = strings.TrimSpace(input)
		if input == "" {
			continue
		}
		switch {
		case strings.HasPrefix(input, "/"):
			name, arg, _ := strings.Cut(input[1:], " ")
			c := findCommand(strings.ToLower(name))
			if c == nil {
				r.Term.Errorf("unknown command /%s (try /help)", name)
				continue
			}
			if c.run(r, strings.TrimSpace(arg)) {
				return
			}
		case strings.HasPrefix(input, "!"):
			r.shell(strings.TrimSpace(input[1:]))
		default:
			r.RunPrompt(input)
		}
	}
}

func (r *REPL) readInput() (string, error) {
	t := r.Term
	t.write("\n" + t.c(bold+cyan, "> "))
	var lines []string
	for {
		line, err := t.In.ReadString('\n')
		t.atBOL = true
		if err != nil {
			if err == io.EOF && line != "" {
				return strings.Join(append(lines, line), "\n"), nil
			}
			return "", err
		}
		line = strings.TrimRight(line, "\r\n")
		if strings.HasSuffix(line, "\\") {
			lines = append(lines, strings.TrimSuffix(line, "\\"))
			t.write(t.c(cyan, ". "))
			continue
		}
		lines = append(lines, line)
		return strings.Join(lines, "\n"), nil
	}
}

// RunPrompt sends input to the agent, with ctrl+c cancelling the turn.
func (r *REPL) RunPrompt(input string) error {
	ctx, cancel := context.WithCancel(context.Background())
	r.mu.Lock()
	r.cancel = cancel
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.cancel = nil
		r.mu.Unlock()
		cancel()
	}()

	r.Term.StartSpinner()
	err := r.Agent.Run(ctx, input)
	r.Term.StopSpinner()
	switch {
	case errors.Is(err, context.Canceled):
		r.Term.Info("Interrupted.")
	case err != nil:
		r.Term.Errorf("%v", err)
	}
	r.contextWarning()
	r.save()
	return err
}

// save writes the conversation to the session store.
func (r *REPL) save() {
	if r.Sessions == nil {
		return
	}
	if r.Session == nil {
		r.Session = session.New(r.Agent.Env.Root, r.Agent.Model)
	}
	r.Session.Model = r.Agent.Model
	if err := r.Sessions.Save(r.Session, r.Agent.Messages); err != nil {
		r.Term.Dimf("(could not save the session: %v)", err)
	}
}

// Resume loads a saved session into the agent and shows where it left off.
func (r *REPL) Resume(s *session.Session) {
	r.save() // keep the current conversation before switching
	r.Agent.Reset()
	r.Agent.Messages = append(r.Agent.Messages, s.Messages...)
	r.Session = s
	t := r.Term
	t.Printf("Resumed %s %s", t.c(bold, strconv.Quote(s.Title)), t.c(gray, fmt.Sprintf("(%s, ~%d tokens)",
		session.Ago(s.Updated), r.Agent.ContextTokens())))
	if s.Model != "" && s.Model != r.Agent.Model {
		t.Dimf("  it was started with %s; continuing with %s (/model to switch)", s.Model, r.Agent.Model)
	}
	// Show the last reply so it's clear where the conversation stopped.
	for i := len(s.Messages) - 1; i >= 0; i-- {
		if m := s.Messages[i]; m.Role == "assistant" && strings.TrimSpace(m.Content) != "" {
			t.Dimf("  last reply: %s", firstLine(m.Content, 100))
			break
		}
	}
	r.contextWarning()
}

// PickSession lists this folder's saved sessions and returns the one chosen by number
// (arg), or asks the user to choose. It returns nil if nothing was chosen.
func (r *REPL) PickSession(arg string) *session.Session {
	t := r.Term
	if r.Sessions == nil {
		t.Errorf("session saving is disabled")
		return nil
	}
	list, err := r.Sessions.List(r.Agent.Env.Root)
	if err != nil {
		t.Errorf("%v", err)
		return nil
	}
	if r.Session != nil { // the current conversation is not a choice
		for i, s := range list {
			if s.ID == r.Session.ID {
				list = append(list[:i], list[i+1:]...)
				break
			}
		}
	}
	if len(list) == 0 {
		t.Info("No saved conversations in this folder yet.")
		return nil
	}
	if arg == "" {
		const show = 15
		for i, s := range list {
			if i == show {
				t.Dimf("  … %d older", len(list)-show)
				break
			}
			t.Printf("  %2d. %s %s", i+1, s.Title, t.c(gray, fmt.Sprintf("· %s · %s", session.Ago(s.Updated), s.Model)))
		}
		if !t.Interactive {
			return nil
		}
		t.write(t.c(cyan, "Resume which conversation? (number, enter to cancel): "))
		line, err := t.In.ReadString('\n')
		t.atBOL = true
		if arg = strings.TrimSpace(line); err != nil || arg == "" {
			return nil
		}
	}
	n, err := strconv.Atoi(arg)
	if err != nil || n < 1 || n > len(list) {
		t.Errorf("no conversation #%s", arg)
		return nil
	}
	return list[n-1]
}

func (r *REPL) cmdRemember(note string) bool {
	if r.Agent.Memory == nil {
		r.Term.Errorf("memory is disabled")
		return false
	}
	if strings.TrimSpace(note) == "" {
		r.Term.Errorf("usage: /remember <note>")
		return false
	}
	if err := r.Agent.Memory.Append(note); err != nil {
		r.Term.Errorf("%v", err)
		return false
	}
	r.Term.Printf("Remembered. It will be loaded in every session in this folder (/memory to view).")
	return false
}

func (r *REPL) cmdMemory(string) bool {
	t := r.Term
	if r.Agent.Memory == nil {
		t.Errorf("memory is disabled")
		return false
	}
	content := r.Agent.Memory.Load()
	if content == "" {
		t.Printf("No memory yet. Add notes with /remember <note>.")
	} else {
		t.Printf("%s", content)
	}
	t.Dimf("file: %s (edit it with any editor)", r.Agent.Memory.Path)
	return false
}

func (r *REPL) cmdResume(arg string) bool {
	if s := r.PickSession(arg); s != nil {
		r.Resume(s)
	}
	return false
}

func (r *REPL) contextWarning() {
	a := r.Agent
	if a.NumCtx <= 0 {
		return
	}
	used := a.ContextTokens()
	pct := used * 100 / a.NumCtx
	if pct >= 70 {
		r.Term.Dimf("context: %d%% of %d tokens used — consider /compact", pct, a.NumCtx)
	}
}

func (r *REPL) handleSignals() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt)
	go func() {
		for range ch {
			r.mu.Lock()
			cancel := r.cancel
			now := time.Now()
			recent := now.Sub(r.lastSigAt) < 2*time.Second
			r.lastSigAt = now
			r.mu.Unlock()
			if cancel != nil {
				cancel()
				continue
			}
			if recent {
				r.Term.Printf("")
				os.Exit(0)
			}
			r.Term.Dimf("\n(press ctrl+c again to quit, or type /exit)")
			r.Term.write(r.Term.c(bold+cyan, "> "))
		}
	}()
}

func (r *REPL) shell(cmd string) {
	if cmd == "" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.mu.Lock()
	r.cancel = cancel
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.cancel = nil
		r.mu.Unlock()
		cancel()
	}()
	args := fmt.Sprintf(`{"command": %s}`, strconv.Quote(cmd))
	out, err := (tools.BashTool{}).Run(ctx, r.Agent.Env, []byte(args))
	if err != nil {
		r.Term.Errorf("%v", err)
		return
	}
	r.Term.Printf("%s", strings.TrimRight(out, "\n"))
	// Make the output available to the model, like typing it into the conversation.
	r.Agent.Messages = append(r.Agent.Messages,
		ollama.Message{Role: "user", Content: fmt.Sprintf("I ran this shell command myself:\n$ %s\n%s", cmd, truncateStr(out, 8000))},
		ollama.Message{Role: "assistant", Content: "Noted."},
	)
	r.save()
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n[truncated]"
}

// --- commands ---

func (r *REPL) cmdHelp(string) bool {
	t := r.Term
	t.Printf("%s", t.c(bold, "Commands"))
	for _, c := range commands {
		name := "/" + c.name
		if c.args != "" {
			name += " " + c.args
		}
		t.Printf("  %s %s", t.c(cyan, fmt.Sprintf("%-20s", name)), t.c(gray, c.help))
	}
	t.Printf("\n%s", t.c(bold, "Input"))
	t.Printf("  %s", t.c(gray, "!<command>    run a shell command directly (output is shared with the model)"))
	t.Printf("  %s", t.c(gray, "line ending \\ continue on the next line"))
	t.Printf("  %s", t.c(gray, "ctrl+c        interrupt the model; twice at the prompt to quit"))
	t.Printf("  %s", t.c(gray, "ctrl+d        quit"))
	return false
}

func (r *REPL) listModels() ([]ollama.ModelInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	models, err := r.Client.ListModels(ctx)
	if err != nil {
		return nil, err
	}
	sort.Slice(models, func(i, j int) bool { return models[i].Name < models[j].Name })
	return models, nil
}

func (r *REPL) printModels(models []ollama.ModelInfo) {
	t := r.Term
	for i, m := range models {
		marker := "  "
		if m.Name == r.Agent.Model {
			marker = t.c(green, "● ")
		}
		meta := strings.TrimSpace(strings.Join([]string{m.Details.ParameterSize, m.Details.QuantizationLevel, humanBytes(m.Size)}, " "))
		t.Printf("%s%2d. %s %s", marker, i+1, m.Name, t.c(gray, meta))
	}
}

func (r *REPL) cmdModels(string) bool {
	models, err := r.listModels()
	if err != nil {
		r.Term.Errorf("%v", err)
		return false
	}
	if len(models) == 0 {
		r.Term.Info("No models installed. Pull one with: ollama pull qwen2.5-coder")
		return false
	}
	r.printModels(models)
	return false
}

func (r *REPL) cmdModel(arg string) bool {
	t := r.Term
	if arg == "" {
		models, err := r.listModels()
		if err != nil {
			t.Errorf("%v", err)
			return false
		}
		if len(models) == 0 {
			t.Info("No models installed. Pull one with: ollama pull qwen2.5-coder")
			return false
		}
		t.Printf("Current model: %s", t.c(bold, r.Agent.Model))
		r.printModels(models)
		t.write(t.c(cyan, "Select a model (number or name, enter to keep): "))
		line, err := t.In.ReadString('\n')
		t.atBOL = true
		line = strings.TrimSpace(line)
		if err != nil || line == "" {
			return false
		}
		if n, err := strconv.Atoi(line); err == nil {
			if n < 1 || n > len(models) {
				t.Errorf("no model #%d", n)
				return false
			}
			arg = models[n-1].Name
		} else {
			arg = line
		}
	}
	if err := r.SwitchModel(arg); err != nil {
		t.Errorf("%v", err)
	}
	return false
}

// SwitchModel changes the active model, detecting its tool support, and persists the choice.
func (r *REPL) SwitchModel(name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	info, err := r.Client.Show(ctx, name)
	if err != nil {
		return fmt.Errorf("cannot use model %q: %v (install it with: ollama pull %s)", name, err, name)
	}
	ConfigureForModel(r.Agent, info, r.Config.NumCtx)
	r.Agent.Model = name
	r.Term.Printf("Switched to %s %s", r.Term.c(bold, name), r.Term.c(gray, "("+ToolMode(r.Agent)+", num_ctx "+strconv.Itoa(r.Agent.NumCtx)+")"))
	r.Config.Model = name
	if err := config.Save(r.Config); err != nil {
		r.Term.Dimf("(could not save config: %v)", err)
	}
	return nil
}

// DefaultNumCtx is the context window used when none is configured. Ollama's own default
// (2-4K tokens) is too small for agentic work.
const DefaultNumCtx = 16384

// SmallModelParams is the size below which models get small-model mode: replies constrained
// to one JSON action, which small models follow more reliably than free-form tool calls.
const SmallModelParams = 5_000_000_000

// ToolMode describes how the agent calls tools.
func ToolMode(a *agent.Agent) string {
	switch {
	case a.SmallModel:
		return "small-model mode"
	case a.TextMode:
		return "text tools"
	}
	return "native tools"
}

// ConfigureForModel sets small-model mode, text mode and context size from the model's capabilities.
func ConfigureForModel(a *agent.Agent, info *ollama.ShowResponse, numCtx int) {
	n := info.ParameterCount()
	a.SmallModel = n > 0 && n < SmallModelParams
	if has, ok := info.HasCapability("tools"); ok {
		a.TextMode = !has
	} else {
		a.TextMode = false // unknown: try native first, fall back on error
	}
	if numCtx <= 0 {
		numCtx = DefaultNumCtx
	}
	if max := info.ContextLength(); max > 0 && numCtx > max {
		numCtx = max
	}
	a.NumCtx = numCtx
}

func (r *REPL) cmdClear(string) bool {
	r.save()
	r.Agent.Reset()
	r.Session = nil // the next message starts a new saved session
	r.Term.Printf("Started a new conversation. The previous one is saved (/resume).")
	return false
}

func (r *REPL) cmdCompact(focus string) bool {
	ctx, cancel := context.WithCancel(context.Background())
	r.mu.Lock()
	r.cancel = cancel
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.cancel = nil
		r.mu.Unlock()
		cancel()
	}()
	before := r.Agent.ContextTokens()
	r.Term.StartSpinner()
	err := r.Agent.Compact(ctx, focus)
	r.Term.StopSpinner()
	if err != nil {
		r.Term.Errorf("compact failed: %v", err)
		return false
	}
	r.Term.Printf("Compacted conversation: ~%d → ~%d tokens.", before, r.Agent.ContextTokens())
	r.save()
	return false
}

func (r *REPL) cmdStatus(string) bool {
	t := r.Term
	a := r.Agent
	used := a.ContextTokens()
	t.Printf("%-14s %s", "model", t.c(bold, a.Model))
	t.Printf("%-14s %s", "ollama", r.Client.Host)
	t.Printf("%-14s %s", "tool calling", ToolMode(a))
	t.Printf("%-14s ~%d / %d tokens (%d messages)", "context", used, a.NumCtx, len(a.Messages))
	t.Printf("%-14s %s", "project", a.Env.Root)
	if a.Env.Cwd != a.Env.Root {
		t.Printf("%-14s %s", "cwd", a.Env.Cwd)
	}
	t.Printf("%-14s %v", "auto-approve", a.AutoApprove)
	if al := a.AllowedTools(); len(al) > 0 {
		t.Printf("%-14s %s", "always allowed", strings.Join(al, ", "))
	}
	if r.Session != nil && r.Sessions != nil {
		t.Printf("%-14s %s %s", "session", r.Session.ID, t.c(gray, strconv.Quote(r.Session.Title)))
	} else if r.Sessions == nil {
		t.Printf("%-14s %s", "session", "not saved (--no-save)")
	}
	t.Printf("%-14s %s", "config", config.Path())
	return false
}

func (r *REPL) cmdCtx(arg string) bool {
	if arg == "" {
		r.Term.Printf("num_ctx = %d", r.Agent.NumCtx)
		return false
	}
	n, err := strconv.Atoi(strings.TrimSuffix(strings.ToLower(arg), "k"))
	if err == nil && strings.HasSuffix(strings.ToLower(arg), "k") {
		n *= 1024
	}
	if err != nil || n < 512 {
		r.Term.Errorf("invalid context size %q", arg)
		return false
	}
	r.Agent.NumCtx = n
	r.Config.NumCtx = n
	_ = config.Save(r.Config)
	r.Term.Printf("num_ctx set to %d (the model will be reloaded by Ollama on the next request).", n)
	return false
}

const initPrompt = `Please analyze this codebase and create an AGENTS.md file in the project root with instructions for future coding sessions. Include:
1. Commands to build, lint, run tests (and a single test)
2. A high-level description of the architecture and the important directories/files
3. Code style conventions you observe
Explore with ls, glob, grep and read first. Keep it concise (under 80 lines). If AGENTS.md already exists, improve it instead.`

func (r *REPL) cmdInit(string) bool {
	r.RunPrompt(initPrompt)
	return false
}

func (r *REPL) cmdTools(string) bool {
	t := r.Term
	for _, tool := range r.Agent.Tools.All() {
		kind := "needs approval"
		if tool.ReadOnly() {
			kind = "read-only"
		}
		desc := tool.Description()
		desc = firstSentence(desc)
		t.Printf("  %s %s %s", t.c(cyan, fmt.Sprintf("%-6s", tool.Name())), t.c(gray, "["+kind+"]"), desc)
	}
	return false
}

func (r *REPL) cmdYolo(string) bool {
	r.Agent.AutoApprove = !r.Agent.AutoApprove
	if r.Agent.AutoApprove {
		r.Term.Info("Auto-approve ON: tools run without asking. Use /yolo again to turn off.")
	} else {
		r.Term.Printf("Auto-approve off.")
	}
	return false
}

func (r *REPL) cmdStats(string) bool {
	r.Term.ShowStats = !r.Term.ShowStats
	r.Term.Printf("Show stats: %v", r.Term.ShowStats)
	return false
}

func (r *REPL) cmdThink(string) bool {
	r.Term.ShowThinking = !r.Term.ShowThinking
	r.Term.Printf("Show thinking: %v", r.Term.ShowThinking)
	return false
}

func (r *REPL) cmdSmallMode(string) bool {
	r.Agent.SmallModel = !r.Agent.SmallModel
	r.Term.Printf("Small-model mode: %v", r.Agent.SmallModel)
	return false
}

func (r *REPL) cmdTextMode(string) bool {
	r.Agent.TextMode = !r.Agent.TextMode
	r.Term.Printf("Text-based tool calling: %v", r.Agent.TextMode)
	return false
}

func humanBytes(n int64) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf("%.1fGB", float64(n)/1e9)
}

// firstSentence returns text up to the first ". " that is followed by an upper-case letter.
func firstSentence(s string) string {
	for i := 0; i+2 < len(s); i++ {
		if s[i] == '.' && s[i+1] == ' ' && s[i+2] >= 'A' && s[i+2] <= 'Z' {
			return s[:i+1]
		}
	}
	return s
}
