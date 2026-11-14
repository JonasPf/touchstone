// Package transcript defines touchstone's common transcript format: one JSON event per line.
package transcript

import (
	"bytes"
	"encoding/json"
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

// Event is one transcript entry. Which fields apply depends on Type.
type Event struct {
	Type string

	// message
	Role string
	Text string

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
			Type string `json:"type"`
			Role string `json:"role"`
			Text string `json:"text"`
		}{e.Type, e.Role, e.Text})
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
			Type    string `json:"type"`
			ID      string `json:"id"`
			Output  string `json:"output"`
			IsError bool   `json:"is_error"`
		}{e.Type, e.ID, e.Output, e.IsError})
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
func MCPCalled(events []Event, server, tool string) bool {
	for _, e := range events {
		if e.Type == ToolCall && e.MCP != nil && e.MCP.Server == server && (tool == "" || e.MCP.Tool == tool) {
			return true
		}
	}
	return false
}
