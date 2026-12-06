package session

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stoilov/clod-kod/internal/ollama"
)

func conv(userMsgs ...string) []ollama.Message {
	msgs := []ollama.Message{{Role: "system", Content: "sys"}}
	for _, u := range userMsgs {
		msgs = append(msgs,
			ollama.Message{Role: "user", Content: u},
			ollama.Message{Role: "assistant", Content: "reply to " + u},
		)
	}
	return msgs
}

func TestSaveListLatest(t *testing.T) {
	st := &Store{Dir: t.TempDir()}
	project := "/home/me/proj"

	empty := New(project, "m")
	if err := st.Save(empty, conv()); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.List(project); len(list) != 0 {
		t.Fatalf("a session without user messages was saved: %d", len(list))
	}

	a := New(project, "m1")
	if err := st.Save(a, conv("fix the failing test\nmore detail")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	b := New(project, "m2")
	b.ID += "x" // same-second IDs could collide in a fast test
	if err := st.Save(b, conv("add a flag", "and a test")); err != nil {
		t.Fatal(err)
	}

	list, err := st.List(project)
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %v, %d sessions", err, len(list))
	}
	if list[0].ID != b.ID || list[1].Title != "fix the failing test" {
		t.Fatalf("wrong order or title: %q %q", list[0].ID, list[1].Title)
	}
	if list[0].Messages[0].Role != "user" {
		t.Fatal("system prompt was saved")
	}
	if n := list[0].UserMessages(); n != 2 {
		t.Fatalf("UserMessages = %d, want 2", n)
	}
	if latest, _ := st.Latest(project); latest.ID != b.ID {
		t.Fatalf("Latest = %s, want %s", latest.ID, b.ID)
	}
	if other, _ := st.List("/home/me/other"); len(other) != 0 {
		t.Fatal("sessions leaked into another project")
	}

	// Saving again updates the same file rather than creating a new one.
	if err := st.Save(a, conv("fix the failing test", "now run it")); err != nil {
		t.Fatal(err)
	}
	list, _ = st.List(project)
	if len(list) != 2 || list[0].ID != a.ID || list[0].UserMessages() != 2 {
		t.Fatalf("re-save did not update in place: %d sessions, first %s", len(list), list[0].ID)
	}
}

func TestInternalMessagesNotCounted(t *testing.T) {
	s := &Session{Messages: []ollama.Message{
		{Role: "user", Content: "<tool_result name=\"ls\">x</tool_result>"},
		{Role: "user", Content: "[clod] Your tool call could not be read"},
		{Role: "user", Content: "real question"},
	}}
	if s.UserMessages() != 1 {
		t.Fatalf("UserMessages = %d, want 1", s.UserMessages())
	}
}

func TestPrune(t *testing.T) {
	st := &Store{Dir: t.TempDir()}
	for i := 0; i < MaxPerProject+5; i++ {
		s := New("/p", "m")
		s.ID = fmt.Sprintf("20260101-0000%02d-%04d", i%60, i)
		if err := st.Save(s, conv("q")); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(filepath.Dir(filepath.Join(st.projectDir("/p"), "x")))
	if len(entries) != MaxPerProject {
		t.Fatalf("kept %d sessions, want %d", len(entries), MaxPerProject)
	}
}

func TestCorruptFileSkipped(t *testing.T) {
	st := &Store{Dir: t.TempDir()}
	s := New("/p", "m")
	if err := st.Save(s, conv("q")); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(st.projectDir("/p"), "bad.json"), []byte("{not json"), 0o600)
	if list, err := st.List("/p"); err != nil || len(list) != 1 {
		t.Fatalf("corrupt file broke listing: %v, %d", err, len(list))
	}
}
