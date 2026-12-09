// Package ollama is a minimal client for the Ollama HTTP API.
package ollama

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// DefaultHost is used when OLLAMA_HOST is not set.
const DefaultHost = "http://localhost:11434"

// Message is a single chat message.
type Message struct {
	Role      string     `json:"role"`
	Content   string     `json:"content"`
	Thinking  string     `json:"thinking,omitempty"`
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`
	ToolName  string     `json:"tool_name,omitempty"`
	Images    []string   `json:"images,omitempty"`
}

// ToolCall is a function call requested by the model.
type ToolCall struct {
	Function ToolCallFunction `json:"function"`
}

// ToolCallFunction holds the name and arguments of a tool call.
type ToolCallFunction struct {
	Index     int             `json:"index,omitempty"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// Tool describes a function the model may call.
type Tool struct {
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

// ToolFunction is the schema of a callable function.
type ToolFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// ChatRequest is the body of POST /api/chat.
type ChatRequest struct {
	Model    string         `json:"model"`
	Messages []Message      `json:"messages"`
	Tools    []Tool         `json:"tools,omitempty"`
	Stream   bool           `json:"stream"`
	Options  map[string]any `json:"options,omitempty"`
	// Format constrains the reply to JSON matching this schema.
	Format    any    `json:"format,omitempty"`
	KeepAlive string `json:"keep_alive,omitempty"`
}

// ChatResponse is one (possibly streamed) chunk of a chat response.
type ChatResponse struct {
	Model           string  `json:"model"`
	Message         Message `json:"message"`
	Done            bool    `json:"done"`
	DoneReason      string  `json:"done_reason,omitempty"`
	PromptEvalCount int     `json:"prompt_eval_count,omitempty"`
	EvalCount       int     `json:"eval_count,omitempty"`
	Error           string  `json:"error,omitempty"`

	// Timings in nanoseconds, reported on the final chunk.
	TotalDuration      int64 `json:"total_duration,omitempty"`
	LoadDuration       int64 `json:"load_duration,omitempty"`
	PromptEvalDuration int64 `json:"prompt_eval_duration,omitempty"`
	EvalDuration       int64 `json:"eval_duration,omitempty"`
}

// ModelInfo is an entry from GET /api/tags.
type ModelInfo struct {
	Name       string    `json:"name"`
	Model      string    `json:"model"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
	Details    struct {
		Family            string `json:"family"`
		ParameterSize     string `json:"parameter_size"`
		QuantizationLevel string `json:"quantization_level"`
	} `json:"details"`
}

// ShowResponse is a subset of POST /api/show.
type ShowResponse struct {
	Capabilities []string       `json:"capabilities"`
	ModelInfo    map[string]any `json:"model_info"`
}

// HasCapability reports whether the model advertises the given capability.
// If the server did not report capabilities at all (older Ollama), it returns ok=false.
func (s *ShowResponse) HasCapability(c string) (has bool, ok bool) {
	if len(s.Capabilities) == 0 {
		return false, false
	}
	for _, x := range s.Capabilities {
		if x == c {
			return true, true
		}
	}
	return false, true
}

// ContextLength returns the model's trained context length if reported.
func (s *ShowResponse) ContextLength() int {
	for k, v := range s.ModelInfo {
		if strings.HasSuffix(k, ".context_length") {
			if f, ok := v.(float64); ok {
				return int(f)
			}
		}
	}
	return 0
}

// ParameterCount returns the model's number of parameters if reported.
func (s *ShowResponse) ParameterCount() int64 {
	if f, ok := s.ModelInfo["general.parameter_count"].(float64); ok {
		return int64(f)
	}
	return 0
}

// APIError is an error reported by the Ollama server.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("ollama: %s (HTTP %d)", e.Message, e.Status)
	}
	return "ollama: " + e.Message
}

// IsToolsUnsupported reports whether err means the model does not support native tool calling.
func IsToolsUnsupported(err error) bool {
	var ae *APIError
	if errors.As(err, &ae) {
		return strings.Contains(strings.ToLower(ae.Message), "does not support tools")
	}
	return false
}

// Client talks to an Ollama server.
type Client struct {
	Host string
	HTTP *http.Client
}

// HostFromEnv returns the Ollama host from OLLAMA_HOST or the default.
func HostFromEnv() string {
	return NormalizeHost(os.Getenv("OLLAMA_HOST"))
}

// NormalizeHost turns values like "0.0.0.0:11434" or "localhost" into a base URL.
func NormalizeHost(h string) string {
	h = strings.TrimSpace(h)
	if h == "" {
		return DefaultHost
	}
	if !strings.Contains(h, "://") {
		h = "http://" + h
	}
	h = strings.TrimRight(h, "/")
	// Add the default port when none was given.
	rest := h[strings.Index(h, "://")+3:]
	if !strings.Contains(rest, ":") && !strings.Contains(rest, "/") {
		h += ":11434"
	}
	// 0.0.0.0 is a listen address; connect to loopback instead.
	h = strings.Replace(h, "://0.0.0.0", "://127.0.0.1", 1)
	return h
}

// New creates a client for host.
func New(host string) *Client {
	return &Client{Host: NormalizeHost(host), HTTP: &http.Client{}}
}

func (c *Client) do(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Host+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		var e struct {
			Error string `json:"error"`
		}
		msg := strings.TrimSpace(string(b))
		if json.Unmarshal(b, &e) == nil && e.Error != "" {
			msg = e.Error
		}
		if msg == "" {
			msg = resp.Status
		}
		return nil, &APIError{Status: resp.StatusCode, Message: msg}
	}
	return resp, nil
}

// ListModels returns locally installed models.
func (c *Client) ListModels(ctx context.Context) ([]ModelInfo, error) {
	resp, err := c.do(ctx, http.MethodGet, "/api/tags", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out struct {
		Models []ModelInfo `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out.Models, nil
}

// Show returns details about a model.
func (c *Client) Show(ctx context.Context, model string) (*ShowResponse, error) {
	resp, err := c.do(ctx, http.MethodPost, "/api/show", map[string]string{"model": model})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out ShowResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Chat sends a streaming chat request. onChunk is called for every streamed chunk.
// It returns the fully accumulated assistant message and the final chunk (with token counts).
func (c *Client) Chat(ctx context.Context, req ChatRequest, onChunk func(ChatResponse)) (Message, ChatResponse, error) {
	req.Stream = true
	resp, err := c.do(ctx, http.MethodPost, "/api/chat", req)
	if err != nil {
		return Message{}, ChatResponse{}, err
	}
	defer resp.Body.Close()

	var (
		msg     = Message{Role: "assistant"}
		content strings.Builder
		think   strings.Builder
		last    ChatResponse
	)
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var chunk ChatResponse
		if err := json.Unmarshal(line, &chunk); err != nil {
			return msg, last, fmt.Errorf("ollama: bad stream chunk: %w", err)
		}
		if chunk.Error != "" {
			return msg, last, &APIError{Message: chunk.Error}
		}
		content.WriteString(chunk.Message.Content)
		think.WriteString(chunk.Message.Thinking)
		msg.ToolCalls = append(msg.ToolCalls, chunk.Message.ToolCalls...)
		if onChunk != nil {
			onChunk(chunk)
		}
		last = chunk
		if chunk.Done {
			break
		}
	}
	if err := sc.Err(); err != nil {
		return msg, last, err
	}
	msg.Content = content.String()
	msg.Thinking = think.String()
	return msg, last, nil
}
