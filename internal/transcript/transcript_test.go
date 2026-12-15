package transcript

import (
	"encoding/json"
	"testing"
)

func TestMCPCalledInput(t *testing.T) {
	events := []Event{
		{Type: ToolCall, Tool: "Bash", Input: json.RawMessage(`{"city":"Oslo"}`)},
		{Type: ToolCall, MCP: &MCPRef{Server: "weather", Tool: "forecast"},
			Input: json.RawMessage(`{"city": "Oslo", "days": 1, "id": 1234567890123456788, "opts": {"units": "c"}, "tags": ["a", "b"]}`)},
	}
	for _, tc := range []struct {
		tool  string
		input map[string]any
		want  bool
	}{
		{"forecast", nil, true},
		{"forecast", map[string]any{"city": "Oslo"}, true},
		{"forecast", map[string]any{"city": "Oslo", "days": json.Number("1")}, true},
		{"forecast", map[string]any{"days": json.Number("1.0")}, true},
		{"forecast", map[string]any{"id": json.Number("1234567890123456788")}, true},
		{"forecast", map[string]any{"id": json.Number("1234567890123456789")}, false},
		{"forecast", map[string]any{"opts": map[string]any{"units": "c"}}, true},
		{"forecast", map[string]any{"tags": []any{"a", "b"}}, true},
		{"forecast", map[string]any{"city": "Bergen"}, false},
		{"forecast", map[string]any{"days": "1"}, false},
		{"forecast", map[string]any{"tags": []any{"a"}}, false},
		{"forecast", map[string]any{"opts": map[string]any{}}, false},
		{"forecast", map[string]any{"region": nil}, false},
		{"alerts", map[string]any{"city": "Oslo"}, false},
	} {
		if got := MCPCalled(events, "weather", tc.tool, tc.input); got != tc.want {
			t.Errorf("MCPCalled(%s, %v) = %v, want %v", tc.tool, tc.input, got, tc.want)
		}
	}
}
