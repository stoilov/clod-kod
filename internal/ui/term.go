// Package ui implements the terminal interface.
package ui

import (
	"bufio"
	"cmp"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/stoilov/qubike/internal/agent"
)

// ANSI styles.
const (
	reset   = "\x1b[0m"
	bold    = "\x1b[1m"
	dim     = "\x1b[2m"
	italic  = "\x1b[3m"
	red     = "\x1b[31m"
	green   = "\x1b[32m"
	yellow  = "\x1b[33m"
	blue    = "\x1b[34m"
	magenta = "\x1b[35m"
	cyan    = "\x1b[36m"
	gray    = "\x1b[90m"
)

type outState int

const (
	stateNone outState = iota
	stateText
	stateThinking
)

// Term is a line-based terminal UI. It implements agent.UI.
type Term struct {
	In  *bufio.Reader
	Out io.Writer

	Color        bool
	Interactive  bool // stdin is a terminal
	ShowThinking bool
	// ShowStats prints a token/speed/context line after each answer.
	ShowStats bool
	// AutoDeny denies permission prompts instead of asking (non-interactive runs without --yes).
	AutoDeny bool

	mu       sync.Mutex
	state    outState
	atBOL    bool // cursor at beginning of line
	spinStop chan struct{}
	spinDone chan struct{}
	// Activity indicator state: what we wait for, when output last appeared, and whether the
	// indicator line is on screen.
	label      string
	serverDown bool
	lastOut    time.Time
	spinShown  bool
}

// NewTerm creates a terminal UI on stdin/stdout.
func NewTerm() *Term {
	t := &Term{
		In:           bufio.NewReader(os.Stdin),
		Out:          os.Stdout,
		Color:        isTerminal(os.Stdout) && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" && enableVT(os.Stdout),
		Interactive:  isTerminal(os.Stdin),
		ShowThinking: true,
		ShowStats:    true,
		atBOL:        true,
	}
	return t
}

func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func (t *Term) c(style, s string) string {
	if !t.Color || s == "" {
		return s
	}
	return style + s + reset
}

func (t *Term) write(s string) {
	if s == "" {
		return
	}
	t.clearSpin()
	io.WriteString(t.Out, s)
	t.atBOL = strings.HasSuffix(s, "\n")
	t.lastOut = time.Now()
}

// clearSpin removes the activity indicator line; t.mu must be held.
func (t *Term) clearSpin() {
	if t.spinShown {
		io.WriteString(t.Out, "\r\x1b[2K")
		t.spinShown = false
	}
}

// newline ends the current line if needed.
func (t *Term) newline() {
	if !t.atBOL {
		t.write("\n")
	}
}

// Printf prints a line of normal output.
func (t *Term) Printf(format string, args ...any) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.newline()
	t.write(fmt.Sprintf(format, args...))
	t.newline()
}

// Errorf prints an error line.
func (t *Term) Errorf(format string, args ...any) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.newline()
	t.write(t.c(red, "Error: "+fmt.Sprintf(format, args...)) + "\n")
}

// Dimf prints a dimmed line.
func (t *Term) Dimf(format string, args ...any) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.newline()
	t.write(t.c(gray, fmt.Sprintf(format, args...)) + "\n")
}

// --- agent.UI ---

func (t *Term) AssistantText(s string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.state != stateText {
		if t.state == stateThinking {
			t.newline()
		}
		// Skip leading blank space at the start of a message.
		s = strings.TrimLeft(s, "\n")
		if s == "" {
			return
		}
		t.newline()
		t.write("\n")
		t.state = stateText
	}
	t.write(s)
}

func (t *Term) Thinking(s string) {
	if !t.ShowThinking {
		t.mu.Lock()
		if t.state != stateThinking {
			t.newline()
			t.write(t.c(gray+italic, "∴ thinking...") + "\n")
			t.state = stateThinking
		}
		t.mu.Unlock()
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.state != stateThinking {
		s = strings.TrimLeft(s, "\n")
		if s == "" {
			return
		}
		t.newline()
		t.write(t.c(gray+italic, "∴ "))
		t.state = stateThinking
	}
	t.write(t.c(gray+italic, s))
}

func (t *Term) EndMessage() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.newline()
	t.state = stateNone
}

func (t *Term) ToolStart(name, summary string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.newline()
	summary = firstLine(summary, 120)
	t.write("\n" + t.c(green, "● ") + t.c(bold, name) + t.c(gray, "("+summary+")") + "\n")
	t.label = "running " + name
}

func (t *Term) ToolResult(name, result string, err error) {
	t.mu.Lock()
	if err != nil {
		t.write(t.c(gray, "  ⎿ ") + t.c(red, err.Error()) + "\n")
	} else {
		lines := strings.Split(strings.TrimRight(result, "\n"), "\n")
		const show = 4
		for i, l := range lines {
			if i == show {
				t.write(t.c(gray, fmt.Sprintf("    … %d more lines", len(lines)-show)) + "\n")
				break
			}
			prefix := "    "
			if i == 0 {
				prefix = "  ⎿ "
			}
			t.write(t.c(gray, prefix+truncRunes(l, 160)) + "\n")
		}
	}
	t.mu.Unlock()
}

func (t *Term) Approve(req agent.ApprovalRequest) agent.Approval {
	t.mu.Lock()
	defer t.mu.Unlock()
	name, summary, preview := req.Tool, req.Summary, req.Preview
	if req.Path != "" {
		t.write("    " + t.c(gray, "file: ") + req.Path + "\n")
	}
	if req.OutsideRoot {
		t.write("    " + t.c(bold+red, "⚠ outside the project folder ") + t.c(red, req.Root) + "\n")
	}
	if preview != "" {
		for _, l := range strings.Split(preview, "\n") {
			switch {
			case strings.HasPrefix(l, "+ "):
				t.write("    " + t.c(green, l) + "\n")
			case strings.HasPrefix(l, "- "):
				t.write("    " + t.c(red, l) + "\n")
			default:
				t.write("    " + t.c(gray, l) + "\n")
			}
		}
	} else if strings.Contains(summary, "\n") {
		for _, l := range strings.Split(summary, "\n") {
			t.write("    " + t.c(gray, l) + "\n")
		}
	}
	if t.AutoDeny || !t.Interactive {
		reason := "non-interactive; use --yes to allow tools"
		if req.OutsideRoot {
			reason = "non-interactive, and the file is outside the project folder"
		}
		t.write(t.c(yellow, "  Permission denied ("+reason+")") + "\n")
		return agent.Deny
	}
	for {
		t.write(t.c(yellow, fmt.Sprintf("  Allow %s? ", name)) + t.c(bold, "[y]es") + " / " +
			t.c(bold, "[a]lways") + " (this session) / " + t.c(bold, "[n]o") + ": ")
		line, err := t.In.ReadString('\n')
		t.atBOL, t.lastOut = true, time.Now()
		if err != nil && line == "" {
			t.write("\n")
			return agent.Deny
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
			return agent.AllowOnce
		case "a", "always":
			return agent.AllowAlways
		case "n", "no":
			return agent.Deny
		}
	}
}

func (t *Term) Info(s string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.newline()
	t.write(t.c(yellow, s) + "\n")
}

func (t *Term) Stats(s agent.TurnStats) {
	if !t.ShowStats {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.newline()
	t.write(t.c(gray, FormatStats(s)) + "\n")
}

// FormatStats renders turn statistics as one line, e.g.
// "169 tokens · 25.6 tok/s · 7.1s · context ~2.4K / 16K (15%)".
func FormatStats(s agent.TurnStats) string {
	parts := []string{fmt.Sprintf("%d tokens", s.OutputTokens)}
	if tps := s.TokensPerSecond(); tps > 0 {
		parts = append(parts, fmt.Sprintf("%.1f tok/s", tps))
	}
	parts = append(parts, fmt.Sprintf("%.1fs", s.Wall.Seconds()))
	if s.Calls > 1 {
		parts = append(parts, fmt.Sprintf("%d model calls", s.Calls))
	}
	ctx := "context ~" + kTokens(s.ContextTokens)
	if s.NumCtx > 0 {
		ctx += fmt.Sprintf(" / %s (%d%%)", kTokens(s.NumCtx), s.ContextTokens*100/s.NumCtx)
	}
	parts = append(parts, ctx)
	return strings.Join(parts, " · ")
}

func kTokens(n int) string {
	if n < 1000 {
		return fmt.Sprintf("%d", n)
	}
	return fmt.Sprintf("%.1fK", float64(n)/1000)
}

// --- spinner ---

// StartSpinner shows an activity indicator whenever nothing has been printed for a moment,
// until StopSpinner. It runs for a whole turn, so long silences (prompt processing, a tool call
// being generated, a slow command) always show what qubike is waiting for.
func (t *Term) StartSpinner() {
	if !t.Color {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.spinStop != nil {
		return
	}
	t.label, t.serverDown, t.lastOut = "", false, time.Now()
	stop, done := make(chan struct{}), make(chan struct{})
	t.spinStop, t.spinDone = stop, done
	go func() {
		defer close(done)
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for i := 0; ; i++ {
			select {
			case <-stop:
				t.mu.Lock()
				t.clearSpin()
				t.mu.Unlock()
				return
			case <-tick.C:
			}
			t.mu.Lock()
			if idle := time.Since(t.lastOut); idle > 700*time.Millisecond {
				if !t.spinShown && !t.atBOL {
					io.WriteString(t.Out, "\n")
					t.atBOL = true
				}
				line := fmt.Sprintf("%s %s… %ds", frames[i%len(frames)], truncRunes(cmp.Or(t.label, "working"), 40), int(idle.Seconds()))
				style := magenta
				if t.serverDown {
					line += " · Ollama server not responding"
					style = yellow
				} else if idle > 30*time.Second {
					line += " · ctrl+c stops"
				}
				io.WriteString(t.Out, "\r\x1b[2K"+t.c(style, line))
				t.spinShown = true
			}
			t.mu.Unlock()
		}
	}()
}

// StopSpinner removes the activity indicator.
func (t *Term) StopSpinner() {
	t.mu.Lock()
	stop, done := t.spinStop, t.spinDone
	t.spinStop, t.spinDone = nil, nil
	t.mu.Unlock()
	if stop != nil {
		close(stop)
		<-done
	}
}

// Status sets what the activity indicator says qubike is waiting for.
func (t *Term) Status(s string) {
	t.mu.Lock()
	t.label = s
	t.mu.Unlock()
}

// ServerOK reports whether the Ollama server still answers during a long silence.
func (t *Term) ServerOK(ok bool) {
	t.mu.Lock()
	t.serverDown = !ok
	t.mu.Unlock()
}

func firstLine(s string, n int) string {
	lines := strings.SplitN(strings.TrimSpace(s), "\n", 2)
	out := truncRunes(lines[0], n)
	if len(lines) > 1 && !strings.HasSuffix(out, "…") {
		out += " …"
	}
	return out
}

func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
