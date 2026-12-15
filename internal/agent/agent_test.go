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
	if ev := read("mcp"); !transcript.MCPCalled(ev, "time", "get_current_time", nil) || transcript.MCPCalled(ev, "time", "convert_time", nil) {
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

func TestTranscriptPutsRepliesInPlace(t *testing.T) {
	q, pr := "which color", 0.9
	stream := `{"type":"assistant","message":{"content":[{"type":"text","text":"Which color?"}]}}
{"type":"result","result":"Which color?","usage":{"input_tokens":10,"output_tokens":2}}
` + string(ReplyLine(Sent{Text: "blue", Question: &q, P: &pr})) + `{"type":"assistant","message":{"content":[{"type":"text","text":"Blue it is."}]}}
{"type":"result","result":"Blue it is.","usage":{"input_tokens":20,"output_tokens":3}}
`
	events, agentErr := Get("claude-code").Transcript("start", []byte(stream), testSuite)
	if agentErr != "" {
		t.Fatal(agentErr)
	}
	var got []string
	for _, e := range events {
		if e.Type == transcript.Message {
			got = append(got, e.Role+": "+e.Text)
		}
	}
	want := []string{"user: start", "assistant: Which color?", "user: blue", "assistant: Blue it is."}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("messages = %q, want %q", got, want)
	}
	if in, out := transcript.Tokens(events); *in != 30 || *out != 5 {
		t.Errorf("tokens = %d, %d; want the sum over both turns, 30 and 5", *in, *out)
	}
	for _, e := range events {
		if e.Type == transcript.Message && e.Text == "blue" && (e.Reply == nil || *e.Reply.Question != q || *e.Reply.P != pr) {
			t.Errorf("reply ref = %+v", e.Reply)
		}
	}
}

func TestTranscriptPutsAskRepliesOnToolResult(t *testing.T) {
	q, pr := "which color", 0.8
	stream := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"AskUserQuestion","input":{}}]}}
` + string(ReplyLine(Sent{Text: "Blue", Question: &q, P: &pr, Ask: true})) +
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}}
`
	events, _ := Get("claude-code").Transcript("start", []byte(stream), testSuite)
	for _, e := range events {
		if e.Type == transcript.Message && e.Text == "Blue" {
			t.Error("an ask-tool reply must not be a user message")
		}
		if e.Type == transcript.ToolResult && (e.Reply == nil || *e.Reply.Question != q || *e.Reply.P != pr) {
			t.Errorf("tool_result reply = %+v", e.Reply)
		}
	}
}

func TestQuestionLabelAndDefault(t *testing.T) {
	q := Question{Text: "Store?", Options: []string{"SQLite", "Plain files (Recommended)"}}
	if got, ok := q.Label(" plain files (recommended) "); !ok || got != "Plain files (Recommended)" {
		t.Errorf("Label = %q, %v", got, ok)
	}
	if _, ok := q.Label("files"); ok {
		t.Error("Label matched part of a label")
	}
	if got := q.Default(); got != "Plain files (Recommended)" {
		t.Errorf("Default = %q", got)
	}
	if got := (Question{Options: []string{"SQLite", "Plain files"}}).Default(); got != "SQLite" {
		t.Errorf("Default without a recommendation = %q", got)
	}
}

func TestClaudeDialog(t *testing.T) {
	d := Get("claude-code").NewDialog()
	if s := d.Read([]byte(`{"type":"result","result":"Which color?"}`)); !s.TurnEnd || s.Text != "Which color?" || s.Failed {
		t.Errorf("result = %+v", s)
	}
	if s := d.Read([]byte(`{"type":"result","is_error":true,"result":"boom"}`)); !s.TurnEnd || !s.Failed {
		t.Errorf("error result = %+v", s)
	}
	if got := string(d.Reply("blue")); got != `{"message":{"content":"blue","role":"user"},"type":"user"}`+"\n" {
		t.Errorf("reply = %s", got)
	}

	// An ask-tool call carries the questions; answering allows it with the answers added.
	s := d.Read([]byte(`{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion",` +
		`"input":{"questions":[{"question":"Red or blue?","options":[{"label":"Red"},{"label":"Blue"}]}]}}}`))
	if s.Ask == nil || len(s.Ask.Questions) != 1 || s.Ask.Questions[0].Text != "Red or blue?" ||
		!reflect.DeepEqual(s.Ask.Questions[0].Options, []string{"Red", "Blue"}) {
		t.Fatalf("ask = %+v", s.Ask)
	}
	var resp struct {
		Response struct {
			RequestID string `json:"request_id"`
			Response  struct {
				Behavior     string `json:"behavior"`
				UpdatedInput struct {
					Answers map[string]string `json:"answers"`
				} `json:"updatedInput"`
			} `json:"response"`
		} `json:"response"`
	}
	if err := json.Unmarshal(s.Ask.Answer([]string{"Blue"}), &resp); err != nil {
		t.Fatal(err)
	}
	if r := resp.Response; r.RequestID != "r1" || r.Response.Behavior != "allow" || r.Response.UpdatedInput.Answers["Red or blue?"] != "Blue" {
		t.Errorf("answer = %+v", resp)
	}

	// Any other permission request is approved as is.
	s = d.Read([]byte(`{"type":"control_request","request_id":"r2","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"}}}`))
	if s.Ask != nil || !strings.Contains(string(s.Write), `"behavior":"allow"`) || !strings.Contains(string(s.Write), `"command":"ls"`) {
		t.Errorf("bash request = %+v", s)
	}
}

func TestOpenCodeDialog(t *testing.T) {
	d := Get("opencode").NewDialog()
	d.Read([]byte(`{"type":"text","part":{"text":"Which color?"}}`))
	if s := d.Read([]byte(openCodeTurnEnd)); !s.TurnEnd || s.Text != "Which color?" {
		t.Errorf("turn end = %+v", s)
	}
	if s := d.Read([]byte(openCodeTurnEnd)); s.Text != "" {
		t.Errorf("the next turn must start empty, got %q", s.Text)
	}
	if got := string(d.Reply("blue")); got != "Ymx1ZQ==\n" {
		t.Errorf("reply = %q", got)
	}
}

func TestCodexDialog(t *testing.T) {
	d := Get("codex").NewDialog()
	d.Read([]byte(`{"type":"item.completed","item":{"id":"i0","type":"agent_message","text":"Which color?"}}`))
	if s := d.Read([]byte(codexTurnEnd)); !s.TurnEnd || s.Text != "Which color?" {
		t.Errorf("turn end = %+v", s)
	}
	if s := d.Read([]byte(codexTurnEnd)); s.Text != "" {
		t.Errorf("text carried into the next turn: %+v", s)
	}
	if s := d.Read([]byte(`{"type":"turn.failed","error":{"message":"boom"}}`)); !s.TurnEnd || !s.Failed {
		t.Errorf("turn.failed = %+v", s)
	}
}

func TestCodexTurnFailed(t *testing.T) {
	out := `{"type":"error","message":"unknown model"}
{"type":"turn.failed","error":{"message":"unknown model"}}
`
	if _, agentErr := Get("codex").Transcript("p", []byte(out), testSuite); agentErr != "unknown model" {
		t.Errorf("agentErr = %q", agentErr)
	}
}
