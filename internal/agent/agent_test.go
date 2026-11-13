package agent

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"touchstone/internal/suite"
	"touchstone/internal/transcript"
)

var testSuite = &suite.Suite{
	Skills: []suite.Skill{{Name: "csv-tools"}},
	MCP:    []suite.MCPServer{{Name: "weather", Command: []string{"npx", "weather"}}},
}

func decodeLines(t *testing.T, data []byte) []map[string]any {
	t.Helper()
	var out []map[string]any
	for line := range bytes.SplitSeq(bytes.TrimSpace(data), []byte("\n")) {
		var m map[string]any
		if err := json.Unmarshal(line, &m); err != nil {
			t.Fatalf("bad line %s: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

// The recordings and expected transcripts are shared with the e2e stub agents.
func TestTranscriptMatchesRecordings(t *testing.T) {
	for _, a := range All {
		recs, _ := filepath.Glob(filepath.Join("../../e2e/testdata/recordings", a.Name, "*.transcript.jsonl"))
		if len(recs) == 0 {
			t.Fatalf("%s: no recordings", a.Name)
		}
		for _, want := range recs {
			rec := strings.TrimSuffix(want, ".transcript.jsonl") + ".jsonl"
			t.Run(a.Name+"/"+filepath.Base(rec), func(t *testing.T) {
				stream, err := os.ReadFile(rec)
				if err != nil {
					t.Fatal(err)
				}
				wantData, err := os.ReadFile(want)
				if err != nil {
					t.Fatal(err)
				}
				events, agentErr := a.Transcript("the prompt", stream, testSuite)
				if agentErr != "" {
					t.Fatalf("agent error %q", agentErr)
				}
				got := decodeLines(t, transcript.JSONL(events))
				wantEvents := append([]map[string]any{{"type": "message", "role": "user", "text": "the prompt"}}, decodeLines(t, wantData)...)
				if !reflect.DeepEqual(got, wantEvents) {
					t.Errorf("transcript mismatch\n got: %s\nwant: %s", transcript.JSONL(events), wantData)
				}
			})
		}
	}
}

func TestOpenCodeErrorEvent(t *testing.T) {
	// As OpenCode 2.2.7 printed it for an unknown model.
	out := `{"type":"error","timestamp":1794581916357,"sessionID":"ses_x","error":{"type":"provider.no-route","message":"Model unavailable: openrouter/nonexistent/model-x"}}`
	_, agentErr := Get("opencode").Transcript("p", []byte(out), testSuite)
	if agentErr != "provider.no-route: Model unavailable: openrouter/nonexistent/model-x" {
		t.Errorf("agentErr = %q", agentErr)
	}
}

// The real-*.jsonl recordings are unedited OpenCode 2.2.7 output from a real model.
func TestRealOpenCodeRecordings(t *testing.T) {
	s := &suite.Suite{Skills: []suite.Skill{{Name: "secret-word"}}, MCP: []suite.MCPServer{{Name: "time", Command: []string{"uvx"}}}}
	read := func(name string) []transcript.Event {
		data, err := os.ReadFile("../../e2e/testdata/recordings/opencode/real-" + name + ".jsonl")
		if err != nil {
			t.Fatal(err)
		}
		events, agentErr := Get("opencode").Transcript("p", data, s)
		if agentErr != "" {
			t.Fatalf("%s: agent error %q", name, agentErr)
		}
		if in, out := transcript.Tokens(events); in == nil || out == nil || *in == 0 {
			t.Errorf("%s: no token totals", name)
		}
		if transcript.FinalMessage(events) == "" {
			t.Errorf("%s: no final message", name)
		}
		return events
	}
	if !transcript.SkillLoaded(read("skill-load"), "secret-word") {
		t.Error("skill-load: secret-word not loaded")
	}
	if ev := read("mcp"); !transcript.MCPCalled(ev, "time", "get_current_time") || transcript.MCPCalled(ev, "time", "convert_time") {
		t.Errorf("mcp: wrong MCP calls in %s", transcript.JSONL(ev))
	}
	failed := false
	for _, e := range read("tool-error") {
		failed = failed || e.Type == transcript.ToolResult && e.IsError
	}
	if !failed {
		t.Error("tool-error: no failed tool result")
	}
}

func TestMCPLongestServerPrefix(t *testing.T) {
	m := mapper{s: &suite.Suite{MCP: []suite.MCPServer{{Name: "web"}, {Name: "web_search"}}}}
	if got := m.mcp("web_search_query", "", "_"); got == nil || got.Server != "web_search" || got.Tool != "query" {
		t.Errorf("got %+v", got)
	}
	if got := m.mcp("webfetch", "", "_"); got != nil {
		t.Errorf("builtin tool mapped to %+v", got)
	}
}

func TestHomeFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &suite.Suite{
		Skills: []suite.Skill{{Name: "csv-tools", Dir: dir}},
		MCP: []suite.MCPServer{
			{Name: "weather", Command: []string{"npx", "-y", "weather-mcp"}, Env: map[string]string{"KEY": "${WEATHER_KEY}"}},
			{Name: "remote", URL: "https://x/mcp", Headers: map[string]string{"Authorization": "Bearer ${T}"}},
		},
	}
	lookup := func(n string) string { return "<" + n + ">" }
	for _, a := range All {
		files, err := a.HomeFiles(s, lookup)
		if err != nil {
			t.Fatal(err)
		}
		paths := map[string]string{}
		for _, f := range files {
			paths[f.Path] = string(f.Data)
		}
		if _, ok := paths[a.skillsDir+"/csv-tools/SKILL.md"]; !ok {
			t.Errorf("%s: skill not installed: %v", a.Name, paths)
		}
		cfgPath, _ := a.config(nil, lookup)
		cfg := paths[cfgPath]
		for _, want := range []string{`"<WEATHER_KEY>"`, `"Bearer <T>"`, `"weather-mcp"`, `"https://x/mcp"`} {
			if !strings.Contains(cfg, want) {
				t.Errorf("%s config lacks %s:\n%s", a.Name, want, cfg)
			}
		}
	}
}
