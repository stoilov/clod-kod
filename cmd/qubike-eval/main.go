// Command qubike-eval measures how reliably models complete simple tool-using tasks with qubike.
//
// Each run gives the agent a fresh temporary folder and one task, approves every tool call,
// and checks the result on disk and in the final answer. It prints a success table per model.
//
//	go run ./cmd/qubike-eval -models qwen2.5-coder:1.5b,qwen3:1.7b -runs 3
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/stoilov/qubike/internal/agent"
	"github.com/stoilov/qubike/internal/ollama"
	"github.com/stoilov/qubike/internal/tools"
	"github.com/stoilov/qubike/internal/ui"
)

// task is one scenario. setup prepares the folder and returns the prompt; check returns ""
// on success or the reason for failure.
type task struct {
	name  string
	setup func(dir string, rnd *rand.Rand) (prompt string, check func(dir string, r *recorder) string)
}

var tasks = []task{
	{"create", func(dir string, _ *rand.Rand) (string, func(string, *recorder) string) {
		return "Create a file named hello.py that prints hello world.", func(dir string, r *recorder) string {
			b, err := os.ReadFile(filepath.Join(dir, "hello.py"))
			if err != nil {
				return "hello.py not created"
			}
			if s := strings.ToLower(string(b)); !strings.Contains(s, "print") || !strings.Contains(s, "hello") {
				return "hello.py has unexpected content"
			}
			return ""
		}
	}},
	{"run", func(dir string, rnd *rand.Rand) (string, func(string, *recorder) string) {
		n := fmt.Sprint(100000 + rnd.Intn(900000))
		write(dir, "gen.py", "print("+n+")\n")
		return "Run `python3 gen.py` and tell me the number it prints.", func(dir string, r *recorder) string {
			if !r.called("bash") {
				return "never ran a command"
			}
			if !strings.Contains(r.answer(), n) {
				return "answer lacks the printed number"
			}
			return ""
		}
	}},
	{"read", func(dir string, rnd *rand.Rand) (string, func(string, *recorder) string) {
		words := []string{"marigold", "tangerine", "obsidian", "lantern", "pelican", "juniper"}
		w := words[rnd.Intn(len(words))] + fmt.Sprint(rnd.Intn(100))
		write(dir, "notes.txt", "Meeting notes\n\nThe deploy password is "+w+".\nRemember to rotate it monthly.\n")
		return "What is the deploy password written in notes.txt?", func(dir string, r *recorder) string {
			if !strings.Contains(r.answer(), w) {
				return "answer lacks the password"
			}
			return ""
		}
	}},
	{"edit", func(dir string, _ *rand.Rand) (string, func(string, *recorder) string) {
		write(dir, "config.json", "{\n  \"name\": \"demo\",\n  \"port\": 8080,\n  \"debug\": false\n}\n")
		return "Change the port in config.json to 9090.", func(dir string, r *recorder) string {
			b, _ := os.ReadFile(filepath.Join(dir, "config.json"))
			var cfg map[string]any
			if json.Unmarshal(b, &cfg) != nil {
				return fmt.Sprintf("config.json is no longer valid JSON: %q", b)
			}
			if cfg["port"] != float64(9090) || cfg["name"] != "demo" {
				return fmt.Sprintf("port not changed (or other fields lost): %q", b)
			}
			return ""
		}
	}},
	{"multistep", func(dir string, _ *rand.Rand) (string, func(string, *recorder) string) {
		return "Create count.py that prints the numbers 1 to 5, one per line. Then run it and tell me the output.",
			func(dir string, r *recorder) string {
				if _, err := os.Stat(filepath.Join(dir, "count.py")); err != nil {
					return "count.py not created"
				}
				if !r.calledWith("bash", "count.py") {
					return "count.py was never run"
				}
				return ""
			}
	}},
}

func write(dir, name, content string) {
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		panic(err)
	}
}

// recorder is an agent.UI that approves everything and records what happened.
type recorder struct {
	mu    sync.Mutex
	text  strings.Builder // assistant text of the whole turn
	calls []string        // "name summary"
}

func (r *recorder) AssistantText(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.text.WriteString(s)
}
func (r *recorder) Thinking(string) {}
func (r *recorder) EndMessage()     {}
func (r *recorder) ToolStart(name, summary string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, name+" "+summary)
}
func (r *recorder) ToolResult(name, result string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		result = "error: " + err.Error()
	}
	if len(result) > 160 {
		result = result[:160] + "…"
	}
	r.calls = append(r.calls, "  → "+result)
}
func (r *recorder) Approve(agent.ApprovalRequest) agent.Approval { return agent.AllowOnce }
func (r *recorder) Info(string)                                  {}
func (r *recorder) Status(string)                                {}
func (r *recorder) ServerOK(bool)                                {}
func (r *recorder) Stats(agent.TurnStats)                        {}

// answer is all assistant text; tasks check it for facts only a tool could have found.
func (r *recorder) answer() string { return r.text.String() }

func (r *recorder) called(tool string) bool { return r.calledWith(tool, "") }

func (r *recorder) calledWith(tool, substr string) bool {
	for _, c := range r.calls {
		if strings.HasPrefix(c, tool+" ") && strings.Contains(c, substr) {
			return true
		}
	}
	return false
}

type result struct {
	model, task, failure string
	calls                int
	dur                  time.Duration
	transcript           string
}

func main() {
	var (
		host     = flag.String("host", "", "Ollama URL (default $OLLAMA_HOST or localhost)")
		models   = flag.String("models", "", "comma-separated models to test (required)")
		runs     = flag.Int("runs", 3, "runs per task and model")
		only     = flag.String("tasks", "", "comma-separated task names (default: all)")
		timeout  = flag.Duration("timeout", 4*time.Minute, "time limit per run")
		maxSteps = flag.Int("max-steps", 10, "max model calls per run")
		seed     = flag.Int64("seed", 1, "random seed for task data")
		verbose  = flag.Bool("v", false, "print the answer of every failed run")
		temp     = flag.Float64("temp", -1, "sampling temperature (default: the model's own)")
		small    = flag.String("small", "auto", "small-model mode: auto, on or off")
	)
	flag.Parse()
	if *models == "" {
		fmt.Fprintln(os.Stderr, "usage: qubike-eval -models m1,m2 [-runs 3] [-tasks create,run]")
		os.Exit(2)
	}
	h := *host
	if h == "" {
		h = ollama.HostFromEnv()
	}
	client := ollama.New(h)
	selected := tasks
	if *only != "" {
		selected = nil
		for _, t := range tasks {
			if strings.Contains(","+*only+",", ","+t.name+",") {
				selected = append(selected, t)
			}
		}
	}
	rnd := rand.New(rand.NewSource(*seed))

	var results []result
	for _, model := range strings.Split(*models, ",") {
		model = strings.TrimSpace(model)
		info, err := client.Show(context.Background(), model)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", model, err)
			os.Exit(1)
		}
		for _, t := range selected {
			for i := 0; i < *runs; i++ {
				res := runOnce(client, model, info, t, rnd, *timeout, *maxSteps, *temp, *small)
				status := "ok"
				if res.failure != "" {
					status = "FAIL: " + res.failure
				}
				fmt.Fprintf(os.Stderr, "%-20s %-10s run %d  %5.1fs  %d calls  %s\n", model, t.name, i+1, res.dur.Seconds(), res.calls, status)
				if *verbose && res.failure != "" {
					fmt.Fprintf(os.Stderr, "    transcript: %s\n", res.transcript)
				}
				results = append(results, res)
			}
		}
	}
	printTable(results, selected)
}

func runOnce(client *ollama.Client, model string, info *ollama.ShowResponse, t task, rnd *rand.Rand,
	timeout time.Duration, maxSteps int, temp float64, small string) result {
	dir, err := os.MkdirTemp("", "qubike-eval-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	prompt, check := t.setup(dir, rnd)

	rec := &recorder{}
	a := agent.New(client, model, tools.Default(), tools.NewEnv(dir), rec)
	ui.ConfigureForModel(a, info, 0)
	a.MaxSteps = maxSteps
	if small != "auto" {
		a.SmallModel = small == "on"
	}
	if temp >= 0 {
		a.Options = map[string]any{"temperature": temp}
	}
	a.Reset()

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	start := time.Now()
	runErr := a.Run(ctx, prompt)
	res := result{model: model, task: t.name, dur: time.Since(start), calls: len(rec.calls)}
	switch {
	case runErr != nil:
		res.failure = "error: " + runErr.Error()
	default:
		res.failure = check(dir, rec)
	}
	res.transcript = fmt.Sprintf("calls=%q answer=%.300q", rec.calls, strings.TrimSpace(rec.answer()))
	return res
}

func printTable(results []result, selected []task) {
	type key struct{ model, task string }
	ok := map[key]int{}
	n := map[key]int{}
	var models []string
	seen := map[string]bool{}
	dur := map[string]time.Duration{}
	for _, r := range results {
		k := key{r.model, r.task}
		n[k]++
		if r.failure == "" {
			ok[k]++
		}
		dur[r.model] += r.dur
		if !seen[r.model] {
			seen[r.model] = true
			models = append(models, r.model)
		}
	}
	sort.Strings(models)
	fmt.Printf("\n%-20s", "model")
	for _, t := range selected {
		fmt.Printf(" %-10s", t.name)
	}
	fmt.Printf(" %-10s %s\n", "total", "avg time")
	for _, m := range models {
		fmt.Printf("%-20s", m)
		tot, totN, runs := 0, 0, 0
		for _, t := range selected {
			k := key{m, t.name}
			fmt.Printf(" %-10s", fmt.Sprintf("%d/%d", ok[k], n[k]))
			tot += ok[k]
			totN += n[k]
			runs += n[k]
		}
		fmt.Printf(" %-10s %.0fs\n", fmt.Sprintf("%d/%d", tot, totN), dur[m].Seconds()/float64(max(runs, 1)))
	}
}
