package tools

import (
	"context"
	"encoding/json"
	"fmt"
)

// RememberTool lets the model save a note to the project's memory, which is loaded
// into future sessions. It needs approval like other tools that change things.
type RememberTool struct {
	Append func(note string) error
}

type rememberArgs struct {
	Note string `json:"note"`
}

func (RememberTool) Name() string { return "remember" }
func (RememberTool) Description() string {
	return "Save a short note to this project's memory, which is loaded at the start of every future session. " +
		"Use it for durable facts that will help later: how to build and test, project conventions, the user's " +
		"preferences and corrections. Do not save temporary details of the current task."
}
func (RememberTool) Schema() map[string]any {
	return schema([]string{"note"}, map[string]map[string]any{
		"note": prop("string", "One concise sentence to remember."),
	})
}
func (RememberTool) ReadOnly() bool { return false }
func (RememberTool) Summary(_ *Env, raw json.RawMessage) string {
	var a rememberArgs
	_ = decodeArgs(raw, &a)
	return a.Note
}

func (t RememberTool) Run(_ context.Context, _ *Env, raw json.RawMessage) (string, error) {
	var a rememberArgs
	if err := decodeArgs(raw, &a); err != nil {
		return "", err
	}
	if err := t.Append(a.Note); err != nil {
		return "", err
	}
	return fmt.Sprintf("Remembered: %s", a.Note), nil
}
