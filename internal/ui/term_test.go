package ui

import (
	"testing"
	"time"

	"github.com/stoilov/clod-kod/internal/agent"
)

func TestFormatStats(t *testing.T) {
	s := agent.TurnStats{Calls: 1, OutputTokens: 169, GenDuration: 6600 * time.Millisecond,
		Wall: 7100 * time.Millisecond, ContextTokens: 2391, NumCtx: 16384}
	want := "169 tokens · 25.6 tok/s · 7.1s · context ~2.4K / 16.4K (14%)"
	if got := FormatStats(s); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}
