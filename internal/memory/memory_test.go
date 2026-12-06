package memory

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestAppendAndLoad(t *testing.T) {
	f := ForProject(t.TempDir(), "proj-1234")
	if f.Load() != "" {
		t.Fatal("new memory should be empty")
	}
	if err := f.Append("  run tests with   go test ./...\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Append("run tests with go test ./..."); err != nil { // duplicate
		t.Fatal(err)
	}
	if err := f.Append("user prefers tabs"); err != nil {
		t.Fatal(err)
	}
	want := "# Memory\n\n- run tests with go test ./...\n- user prefers tabs"
	if got := f.Load(); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if err := f.Append("   "); err == nil {
		t.Fatal("empty note accepted")
	}
}

func TestLoadKeepsNewestNotes(t *testing.T) {
	f := ForProject(t.TempDir(), "p")
	for i := 0; i < 400; i++ {
		if err := f.Append("a fairly long note about the project, number " + strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	got := f.Load()
	if len(got) > MaxLoad+100 || !strings.HasPrefix(got, "[older notes omitted]\n- ") || !strings.HasSuffix(got, " 399") {
		t.Fatalf("bad capped load (len %d): %.80q ... %q", len(got), got, got[len(got)-20:])
	}
	if data, _ := os.ReadFile(f.Path); len(data) <= MaxLoad {
		t.Fatal("test file too small to exercise the cap")
	}
}
