// Command qubike is a local AI assistant for quantum computing research, running on local models through Ollama.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/stoilov/qubike/internal/agent"
	"github.com/stoilov/qubike/internal/config"
	"github.com/stoilov/qubike/internal/memory"
	"github.com/stoilov/qubike/internal/ollama"
	"github.com/stoilov/qubike/internal/session"
	"github.com/stoilov/qubike/internal/tools"
	"github.com/stoilov/qubike/internal/ui"
)

func main() {
	os.Exit(run())
}

func run() int {
	cfg := config.Load()

	var (
		model     = flag.String("model", "", "Ollama model to use (default: last used)")
		host      = flag.String("host", "", "Ollama server URL (default: $OLLAMA_HOST or "+ollama.DefaultHost+")")
		numCtx    = flag.Int("ctx", 0, "context window size in tokens (num_ctx)")
		prompt    = flag.String("p", "", "run a single prompt non-interactively and exit")
		yes       = flag.Bool("yes", false, "approve all tool calls without asking")
		textTools = flag.Bool("text-tools", false, "force text-based tool calling instead of native tools")
		small     = flag.String("small", "auto", "small-model mode: auto (models under 5B), on or off")
		noStats   = flag.Bool("no-stats", false, "don't print the tokens/speed/context line after answers")
		maxSteps  = flag.Int("max-steps", 60, "maximum model calls per prompt")
		cont      = flag.Bool("continue", false, "resume the most recent conversation in this folder")
		resume    = flag.Bool("resume", false, "choose an earlier conversation in this folder to resume")
		noSave    = flag.Bool("no-save", false, "don't save the conversation")
		version   = flag.Bool("version", false, "print version and exit")
	)
	flag.StringVar(model, "m", "", "shorthand for -model")
	flag.BoolVar(cont, "c", false, "shorthand for -continue")
	flag.BoolVar(resume, "r", false, "shorthand for -resume")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "qubike %s — a local AI assistant for quantum computing research\n\n", ui.Version)
		fmt.Fprintf(os.Stderr, "Usage:\n  qubike [flags] [initial prompt]\n  qubike -p \"prompt\" [flags]   (non-interactive)\n\nFlags:\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	if *version {
		fmt.Println("qubike", ui.Version)
		return 0
	}

	h := *host
	if h == "" {
		if os.Getenv("OLLAMA_HOST") != "" {
			h = os.Getenv("OLLAMA_HOST")
		} else {
			h = cfg.Host
		}
	}
	client := ollama.New(h)
	if *numCtx > 0 {
		cfg.NumCtx = *numCtx
	}

	term := ui.NewTerm()
	term.ShowStats = !*noStats
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	models, err := client.ListModels(ctx)
	cancel()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Cannot reach Ollama at %s: %v\nIs it running? Start it with `ollama serve`, or set --host / OLLAMA_HOST.\n", client.Host, err)
		return 1
	}

	name, err := chooseModel(term, models, *model, cfg.Model)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}

	ag := agent.New(client, name, tools.Default(), tools.NewEnv(cwd), term)
	ag.Memory = memory.ForProject(session.DataDir(), session.ProjectKey(cwd))
	ag.MaxSteps = *maxSteps
	ag.AutoApprove = *yes

	ctx, cancel = context.WithTimeout(context.Background(), 15*time.Second)
	info, err := client.Show(ctx, name)
	cancel()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Cannot load model %q: %v\nInstall it with: ollama pull %s\n", name, err, name)
		return 1
	}
	ui.ConfigureForModel(ag, info, cfg.NumCtx)
	if *textTools {
		ag.TextMode = true
	}
	if *small != "auto" {
		ag.SmallModel = *small == "on"
	}
	ag.Reset() // rebuild the system prompt for the selected tool mode

	// Remember explicit choices for next time.
	if cfg.Model != name || (*numCtx > 0) {
		cfg.Model = name
		_ = config.Save(cfg)
	}

	repl := &ui.REPL{Term: term, Agent: ag, Client: client, Config: cfg}
	if !*noSave {
		repl.Sessions = &session.Store{Dir: session.DefaultDir()}
	}
	oneShot := *prompt != "" || !term.Interactive && strings.TrimSpace(strings.Join(flag.Args(), "")) != ""
	if !oneShot {
		repl.Banner()
	}
	switch {
	case *cont && repl.Sessions != nil:
		if s, err := repl.Sessions.Latest(ag.Env.Root); err != nil {
			term.Errorf("%v", err)
		} else if s == nil {
			term.Info("No earlier conversation in this folder; starting a new one.")
		} else {
			repl.Resume(s)
		}
	case *resume:
		if s := repl.PickSession(""); s != nil {
			repl.Resume(s)
		}
	}

	initial := strings.TrimSpace(strings.Join(flag.Args(), " "))
	if *prompt != "" || !term.Interactive && initial != "" {
		p := *prompt
		if p == "" {
			p = initial
		}
		if !term.Interactive {
			// Piped stdin is extra context: `cat log | qubike -p "why does this fail?"`.
			if data, _ := io.ReadAll(io.LimitReader(os.Stdin, 1<<20)); len(strings.TrimSpace(string(data))) > 0 {
				p += "\n\n<stdin>\n" + string(data) + "\n</stdin>"
			}
			term.AutoDeny = !*yes
		}
		if err := repl.RunPrompt(p); err != nil {
			return 1
		}
		return 0
	}

	if initial != "" {
		repl.RunPrompt(initial)
		repl.Term.Printf("")
	}
	repl.Loop()
	return 0
}

func chooseModel(term *ui.Term, models []ollama.ModelInfo, flagModel, saved string) (string, error) {
	if flagModel != "" {
		return flagModel, nil
	}
	installed := func(n string) bool {
		for _, m := range models {
			if m.Name == n || strings.TrimSuffix(m.Name, ":latest") == n {
				return true
			}
		}
		return false
	}
	if saved != "" && installed(saved) {
		return saved, nil
	}
	if len(models) == 0 {
		return "", fmt.Errorf("No models are installed in Ollama. Pull one first, e.g.:\n  ollama pull qwen2.5-coder:7b")
	}
	if len(models) == 1 {
		return models[0].Name, nil
	}
	if !term.Interactive {
		return "", fmt.Errorf("several models are installed; choose one with -m <model>")
	}
	sort.Slice(models, func(i, j int) bool { return models[i].Name < models[j].Name })
	fmt.Println("Select a model:")
	for i, m := range models {
		fmt.Printf("  %2d. %s  %s\n", i+1, m.Name, m.Details.ParameterSize)
	}
	for {
		fmt.Print("> ")
		line, err := term.In.ReadString('\n')
		if err != nil {
			return "", fmt.Errorf("no model selected")
		}
		line = strings.TrimSpace(line)
		if n, err := strconv.Atoi(line); err == nil && n >= 1 && n <= len(models) {
			return models[n-1].Name, nil
		}
		if installed(line) {
			return line, nil
		}
	}
}
