// Package transcript defines touchstone's common transcript format: one JSON event per line.
package transcript

import (
	"bytes"
	"encoding/json"
	"strconv"
)

// Event types.
const (
	Message    = "message"
	ToolCall   = "tool_call"
	ToolResult = "tool_result"
	Usage      = "usage"
)

// MCPRef names the MCP server and tool behind a tool call.
type MCPRef struct {
	Server string `json:"server"`
	Tool   string `json:"tool"`
}

// ReplyRef says which of the case's replies answered a question: Question is the reply's
// description (nil when a default was used), P the probability JEV gave it.
type ReplyRef struct {
	Question *string  `json:"question"`
	P        *float64 `json:"p"`
}

// Event is one transcript entry. Which fields apply depends on Type.
type Event struct {
	Type string

	// message
	Role string
	Text string

	// message from a reply, and tool_result of an answered ask-tool call
	Reply *ReplyRef

	// tool_call and tool_result
	ID      string
	Tool    string
	Input   json.RawMessage
	MCP     *MCPRef
	Skill   *string
	Output  string
	IsError bool

	// usage
	InputTokens  *int64
	OutputTokens *int64
}

// MarshalJSON writes only the fields of the event's type.
func (e Event) MarshalJSON() ([]byte, error) {
	switch e.Type {
	case Message:
		return json.Marshal(struct {
			Type  string    `json:"type"`
			Role  string    `json:"role"`
			Text  string    `json:"text"`
			Reply *ReplyRef `json:"reply,omitempty"`
		}{e.Type, e.Role, e.Text, e.Reply})
	case ToolCall:
		input := e.Input
		if len(input) == 0 {
			input = json.RawMessage("null")
		}
		return json.Marshal(struct {
			Type  string          `json:"type"`
			ID    string          `json:"id"`
			Tool  string          `json:"tool"`
			Input json.RawMessage `json:"input"`
			MCP   *MCPRef         `json:"mcp"`
			Skill *string         `json:"skill"`
		}{e.Type, e.ID, e.Tool, input, e.MCP, e.Skill})
	case ToolResult:
		return json.Marshal(struct {
			Type    string    `json:"type"`
			ID      string    `json:"id"`
			Output  string    `json:"output"`
			IsError bool      `json:"is_error"`
			Reply   *ReplyRef `json:"reply,omitempty"`
		}{e.Type, e.ID, e.Output, e.IsError, e.Reply})
	default:
		return json.Marshal(struct {
			Type         string `json:"type"`
			InputTokens  *int64 `json:"input_tokens"`
			OutputTokens *int64 `json:"output_tokens"`
		}{e.Type, e.InputTokens, e.OutputTokens})
	}
}

// JSONL encodes events one per line.
func JSONL(events []Event) []byte {
	var b bytes.Buffer
	for _, e := range events {
		line, _ := json.Marshal(e) // Event always marshals.
		b.Write(line)
		b.WriteByte('\n')
	}
	return b.Bytes()
}

// FinalMessage returns the text of the last assistant message, or "".
func FinalMessage(events []Event) string {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Type == Message && events[i].Role == "assistant" {
			return events[i].Text
		}
	}
	return ""
}

// Tokens returns the run's token totals, summed over its usage events (one per turn), or nils.
func Tokens(events []Event) (in, out *int64) {
	var i, o int64
	found := false
	for _, e := range events {
		if e.Type == Usage && e.InputTokens != nil && e.OutputTokens != nil {
			found = true
			i += *e.InputTokens
			o += *e.OutputTokens
		}
	}
	if !found {
		return nil, nil
	}
	return &i, &o
}

// SkillLoaded reports whether any tool call loaded the named skill.
func SkillLoaded(events []Event, name string) bool {
	for _, e := range events {
		if e.Type == ToolCall && e.Skill != nil && *e.Skill == name {
			return true
		}
	}
	return false
}

// MCPCalled reports whether any tool call hit server, and tool if tool is not "".
func MCPCalled(events []Event, server, tool string, input map[string]any) bool {
	for _, e := range events {
		if e.Type == ToolCall && e.MCP != nil && e.MCP.Server == server && (tool == "" || e.MCP.Tool == tool) &&
			hasInput(e.Input, input) {
			return true
		}
	}
	return false
}

// hasInput reports whether the call's raw JSON input has every key of want with an equal
// JSON value. want holds JSON decoded with UseNumber (json.Number, []any, map[string]any).
func hasInput(raw json.RawMessage, want map[string]any) bool {
	if len(want) == 0 {
		return true
	}
	var got map[string]any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(&got) != nil {
		return false
	}
	return jsonEqual(want, got, true)
}

// jsonEqual compares decoded JSON values. Whole numbers compare exactly, so long IDs don't
// round; other numbers compare as float64. With subset, b may have keys that a lacks.
func jsonEqual(a, b any, subset bool) bool {
	switch a := a.(type) {
	case json.Number:
		b, ok := b.(json.Number)
		if !ok {
			return false
		}
		x, errX := strconv.ParseInt(string(a), 10, 64)
		y, errY := strconv.ParseInt(string(b), 10, 64)
		if errX == nil && errY == nil {
			return x == y
		}
		f, errF := a.Float64()
		g, errG := b.Float64()
		return errF == nil && errG == nil && f == g
	case map[string]any:
		b, ok := b.(map[string]any)
		if !ok || !subset && len(a) != len(b) {
			return false
		}
		for k, v := range a {
			if w, ok := b[k]; !ok || !jsonEqual(v, w, false) {
				return false
			}
		}
		return true
	case []any:
		b, ok := b.([]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for i := range a {
			if !jsonEqual(a[i], b[i], false) {
				return false
			}
		}
		return true
	default: // string, bool, nil
		return a == b
	}
}
