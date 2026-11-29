package agent

import (
	"encoding/json"
	"regexp"
	"strings"
)

// TextCall is a tool call parsed out of plain model output.
type TextCall struct {
	Name string
	Args json.RawMessage
}

var fencedJSON = regexp.MustCompile("(?s)```(?:json|tool_call|tool)?\\s*\\n(\\{.*?\\})\\s*```")

// ParseTextCalls extracts tool calls written as text, for models without native tool calling
// (or models that write calls into their content anyway). It recognises:
//   - <tool_call>{"name": ..., "arguments": {...}}</tool_call> blocks (closing tag optional at the end)
//   - fenced ```json blocks holding such an object
//   - a reply that consists solely of such an object
func ParseTextCalls(content string) []TextCall {
	var calls []TextCall
	rest := content
	for {
		i := strings.Index(rest, "<tool_call>")
		if i < 0 {
			break
		}
		rest = rest[i+len("<tool_call>"):]
		body := rest
		if j := strings.Index(rest, "</tool_call>"); j >= 0 {
			body = rest[:j]
			rest = rest[j+len("</tool_call>"):]
		} else {
			rest = ""
		}
		calls = append(calls, parseCallObjects(body)...)
	}
	if len(calls) > 0 {
		return calls
	}
	for _, m := range fencedJSON.FindAllStringSubmatch(content, -1) {
		calls = append(calls, parseCallObjects(m[1])...)
	}
	if len(calls) > 0 {
		return calls
	}
	trimmed := strings.TrimSpace(content)
	if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
		return parseCallObjects(trimmed)
	}
	return nil
}

// parseCallObjects decodes one or more JSON call objects (or an array of them) from s.
func parseCallObjects(s string) []TextCall {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	var out []TextCall
	dec := json.NewDecoder(strings.NewReader(s))
	for {
		var v any
		if err := dec.Decode(&v); err != nil {
			break
		}
		switch x := v.(type) {
		case map[string]any:
			if c, ok := toCall(x); ok {
				out = append(out, c)
			}
		case []any:
			for _, e := range x {
				if m, ok := e.(map[string]any); ok {
					if c, ok := toCall(m); ok {
						out = append(out, c)
					}
				}
			}
		}
	}
	return out
}

func toCall(m map[string]any) (TextCall, bool) {
	// Some models wrap the call: {"function": {...}} or {"tool_call": {...}}.
	for _, k := range []string{"function", "tool_call", "tool"} {
		if inner, ok := m[k].(map[string]any); ok {
			return toCall(inner)
		}
	}
	name, _ := m["name"].(string)
	if name == "" {
		name, _ = m["tool"].(string)
	}
	if name == "" {
		return TextCall{}, false
	}
	var args any = map[string]any{}
	for _, k := range []string{"arguments", "parameters", "args", "input"} {
		if a, ok := m[k]; ok {
			args = a
			break
		}
	}
	if s, ok := args.(string); ok {
		// Arguments encoded as a JSON string.
		var inner any
		if json.Unmarshal([]byte(s), &inner) == nil {
			args = inner
		}
	}
	b, err := json.Marshal(args)
	if err != nil {
		return TextCall{}, false
	}
	return TextCall{Name: name, Args: b}, true
}

// SegmentKind classifies streamed output.
type SegmentKind int

const (
	SegText SegmentKind = iota
	SegThinking
	SegToolCall
)

// StreamFilter splits streamed content into normal text, <think> reasoning and <tool_call> blocks,
// coping with tags that are split across chunks.
type StreamFilter struct {
	buf  string
	mode SegmentKind
	Emit func(kind SegmentKind, s string)
}

var openTags = map[string]SegmentKind{"<think>": SegThinking, "<tool_call>": SegToolCall}
var closeTags = map[SegmentKind]string{SegThinking: "</think>", SegToolCall: "</tool_call>"}

// Write feeds a chunk of streamed content.
func (f *StreamFilter) Write(s string) {
	f.buf += s
	for {
		if f.mode == SegText {
			idx, tag := -1, ""
			for t := range openTags {
				if i := strings.Index(f.buf, t); i >= 0 && (idx < 0 || i < idx) {
					idx, tag = i, t
				}
			}
			if idx >= 0 {
				f.emit(SegText, f.buf[:idx])
				f.buf = f.buf[idx+len(tag):]
				f.mode = openTags[tag]
				continue
			}
			keep := 0
			for t := range openTags {
				keep = max(keep, partialSuffix(f.buf, t))
			}
			f.emit(SegText, f.buf[:len(f.buf)-keep])
			f.buf = f.buf[len(f.buf)-keep:]
			return
		}
		closeTag := closeTags[f.mode]
		if i := strings.Index(f.buf, closeTag); i >= 0 {
			f.emit(f.mode, f.buf[:i])
			f.buf = f.buf[i+len(closeTag):]
			f.mode = SegText
			continue
		}
		keep := partialSuffix(f.buf, closeTag)
		f.emit(f.mode, f.buf[:len(f.buf)-keep])
		f.buf = f.buf[len(f.buf)-keep:]
		return
	}
}

// Flush emits any buffered content.
func (f *StreamFilter) Flush() {
	f.emit(f.mode, f.buf)
	f.buf = ""
	f.mode = SegText
}

func (f *StreamFilter) emit(k SegmentKind, s string) {
	if s != "" && f.Emit != nil {
		f.Emit(k, s)
	}
}

// partialSuffix returns the length of the longest suffix of s that is a proper prefix of tag.
func partialSuffix(s, tag string) int {
	for n := min(len(tag)-1, len(s)); n > 0; n-- {
		if strings.HasSuffix(s, tag[:n]) {
			return n
		}
	}
	return 0
}

// StripThink removes <think>...</think> blocks from content before it is stored in history.
func StripThink(s string) string {
	for {
		i := strings.Index(s, "<think>")
		if i < 0 {
			return s
		}
		j := strings.Index(s[i:], "</think>")
		if j < 0 {
			return s[:i]
		}
		s = s[:i] + s[i+j+len("</think>"):]
	}
}
