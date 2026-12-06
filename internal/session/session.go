// Package session saves conversations to disk so they can be resumed later.
package session

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/stoilov/clod-kod/internal/ollama"
)

// MaxPerProject is how many sessions are kept per project folder; older ones are deleted.
const MaxPerProject = 50

// Session is a saved conversation.
type Session struct {
	ID      string    `json:"id"`
	Project string    `json:"project"`
	Model   string    `json:"model"`
	Title   string    `json:"title"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
	// Messages excludes the system prompt, which is rebuilt when a session is resumed.
	Messages []ollama.Message `json:"messages"`
}

// New starts an unsaved session for the project folder.
func New(project, model string) *Session {
	now := time.Now()
	b := make([]byte, 2)
	_, _ = rand.Read(b)
	return &Session{
		ID:      now.Format("20060102-150405") + "-" + hex.EncodeToString(b),
		Project: project,
		Model:   model,
		Created: now,
	}
}

// UserMessages counts the messages the user typed (not tool results or notes).
func (s *Session) UserMessages() int {
	n := 0
	for _, m := range s.Messages {
		if m.Role == "user" && !IsInternal(m.Content) {
			n++
		}
	}
	return n
}

// IsInternal reports whether a user-role message was written by clod rather than the user
// (tool results, retry notes, compaction summaries, shell output).
func IsInternal(content string) bool {
	return strings.HasPrefix(content, "<tool_result") || strings.HasPrefix(content, "[clod]") ||
		strings.HasPrefix(content, "This session continues from an earlier conversation") ||
		strings.HasPrefix(content, "I ran this shell command myself")
}

// Store keeps sessions under a base directory, one subdirectory per project folder.
type Store struct {
	Dir string
}

// DataDir returns clod's data folder: $XDG_DATA_HOME/clod or ~/.local/share/clod.
func DataDir() string {
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "clod")
}

// DefaultDir returns the folder where sessions are stored.
func DefaultDir() string {
	return filepath.Join(DataDir(), "sessions")
}

// ProjectKey names a project folder in clod's data folder, e.g. "clod-kod-1a2b3c4d".
func ProjectKey(project string) string {
	sum := sha256.Sum256([]byte(project))
	return filepath.Base(project) + "-" + hex.EncodeToString(sum[:4])
}

func (st *Store) projectDir(project string) string {
	return filepath.Join(st.Dir, ProjectKey(project))
}

// Save writes the session with the given conversation (system prompt first, as in agent.Messages).
// Sessions without any user message are not saved.
func (st *Store) Save(s *Session, messages []ollama.Message) error {
	if len(messages) > 0 && messages[0].Role == "system" {
		messages = messages[1:]
	}
	s.Messages = messages
	if s.UserMessages() == 0 {
		return nil
	}
	if s.Title == "" {
		s.Title = title(messages)
	}
	s.Updated = time.Now()

	dir := st.projectDir(s.Project)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	// Write to a temporary file first so a crash never leaves a half-written session.
	tmp := filepath.Join(dir, s.ID+".json.tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, s.ID+".json")); err != nil {
		return err
	}
	st.prune(dir)
	return nil
}

// List returns the project's sessions, most recently updated first.
func (st *Store) List(project string) ([]*Session, error) {
	dir := st.projectDir(project)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []*Session
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		s, err := load(filepath.Join(dir, e.Name()))
		if err != nil {
			continue // skip unreadable files rather than failing the whole list
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out, nil
}

// Latest returns the project's most recent session, or nil if there is none.
func (st *Store) Latest(project string) (*Session, error) {
	list, err := st.List(project)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

func load(path string) (*Session, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s Session
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("%s: %v", filepath.Base(path), err)
	}
	return &s, nil
}

func (st *Store) prune(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	if len(names) <= MaxPerProject {
		return
	}
	sort.Strings(names) // IDs start with a timestamp, so this is oldest first
	for _, n := range names[:len(names)-MaxPerProject] {
		_ = os.Remove(filepath.Join(dir, n))
	}
}

// title is the first line of the first user message, shortened.
func title(messages []ollama.Message) string {
	for _, m := range messages {
		if m.Role == "user" && !IsInternal(m.Content) {
			t := strings.TrimSpace(strings.SplitN(strings.TrimSpace(m.Content), "\n", 2)[0])
			if r := []rune(t); len(r) > 60 {
				t = string(r[:60]) + "…"
			}
			return t
		}
	}
	return ""
}

// Ago formats how long ago t was, e.g. "5m ago", "3h ago", "2d ago".
func Ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}
