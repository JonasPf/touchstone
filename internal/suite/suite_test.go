package suite

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

var agents = []string{"claude-code", "opencode"}

// write creates a suite folder with a skill "csv-tools" and the given touchstone.yaml.
func write(t *testing.T, yml string) string {
	t.Helper()
	dir := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(dir, "my-skill"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "my-skill", "SKILL.md"), []byte("---\nname: csv-tools\ndescription: x\n---\nbody\n"), 0o644))
	must(t, os.MkdirAll(filepath.Join(dir, "fixtures", "py"), 0o755))
	path := filepath.Join(dir, "touchstone.yaml")
	must(t, os.WriteFile(path, []byte(yml), 0o644))
	return path
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, yml string) (*Suite, []Error) {
	t.Helper()
	return Load(write(t, yml), agents, 0)
}

func wantErrs(t *testing.T, errs []Error, substrs ...string) {
	t.Helper()
	if len(errs) != len(substrs) {
		t.Fatalf("got %d errors %v, want %d", len(errs), errs, len(substrs))
	}
	for i, s := range substrs {
		if !strings.Contains(errs[i].Msg, s) {
			t.Errorf("error %d = %q, want it to contain %q", i, errs[i].Msg, s)
		}
	}
}

const minimal = `skills: [./my-skill]
targets: [claude-code:claude-sonnet-5-5]
cases:
  - id: one
    prompt: hi
    checks:
      - skill_loaded: csv-tools
`

func TestDefaults(t *testing.T) {
	s, errs := load(t, minimal)
	wantErrs(t, errs)
	if s.Runs != 3 || s.MinPasses != 2 || s.Timeout != 10*time.Minute {
		t.Errorf("runs=%d min_passes=%d timeout=%v", s.Runs, s.MinPasses, s.Timeout)
	}
	if s.Skills[0].Name != "csv-tools" {
		t.Errorf("skill name = %q", s.Skills[0].Name)
	}
	if s.Cases[0].Workspace != "" {
		t.Errorf("workspace = %q, want empty", s.Cases[0].Workspace)
	}
}

func TestMinPassesCappedAtRuns(t *testing.T) {
	s, errs := load(t, "runs: 3\nmin_passes: 5\n"+minimal)
	wantErrs(t, errs)
	if s.MinPasses != 3 {
		t.Errorf("min_passes = %d, want 3", s.MinPasses)
	}
}

func TestRunsOverride(t *testing.T) {
	for _, tc := range []struct {
		yml               string
		runs              int
		wantRuns, wantMin int
	}{
		{"runs: 3\nmin_passes: 2\n", 1, 1, 1}, // min_passes capped at the override
		{"runs: 1\n", 3, 3, 2},                // default min_passes capped at the override, not the file's runs
	} {
		s, errs := Load(write(t, tc.yml+minimal), agents, tc.runs)
		wantErrs(t, errs)
		if s.Runs != tc.wantRuns || s.MinPasses != tc.wantMin {
			t.Errorf("%q with runs %d: runs=%d min_passes=%d, want %d %d", tc.yml, tc.runs, s.Runs, s.MinPasses, tc.wantRuns, tc.wantMin)
		}
	}
}

func TestUnknownFieldNamesFieldAndLine(t *testing.T) {
	_, errs := load(t, minimal+"colour: red\n")
	wantErrs(t, errs, `unknown field "colour"`)
	if errs[0].Line != 8 {
		t.Errorf("line = %d, want 8", errs[0].Line)
	}
}

func TestReportsEveryError(t *testing.T) {
	_, errs := load(t, `skills: [./my-skill]
targets: [gemini:pro]
cases:
  - id: Bad_ID
    prompt: hi
    checks:
      - mcp_called: weather
`)
	wantErrs(t, errs, `unknown agent "gemini"`, `case id "Bad_ID"`, `MCP server "weather"`)
	if errs[0].Line != 2 || errs[1].Line != 4 || errs[2].Line != 7 {
		t.Errorf("lines = %d %d %d", errs[0].Line, errs[1].Line, errs[2].Line)
	}
}

func TestNeedsSkillOrMCP(t *testing.T) {
	_, errs := load(t, `targets: [claude-code:x]
cases:
  - id: one
    prompt: hi
    checks: [{command: "true"}]
`)
	wantErrs(t, errs, "at least one skill or one MCP server")
}

func TestMCPCommandXorURL(t *testing.T) {
	for _, server := range []string{
		"{name: weather, command: [x], url: http://x}",
		"{name: weather}",
	} {
		_, errs := load(t, "mcp: ["+server+"]\n"+minimal[len("skills: [./my-skill]\n"):]+"")
		// The minimal case names skill csv-tools, which this suite lacks: two errors.
		if len(errs) != 2 || !strings.Contains(errs[0].Msg, `exactly one of "command" or "url"`) {
			t.Errorf("%s: errors = %v", server, errs)
		}
	}
}

func TestEnvRefsAndExpand(t *testing.T) {
	s, errs := load(t, `mcp:
  - name: weather
    command: [npx, weather]
    env: {WEATHER_KEY: "${WEATHER_KEY}", B: "x-${OTHER}"}
  - name: remote
    url: https://example.com/mcp
    headers: {Authorization: "Bearer ${TOKEN}"}
targets: [opencode:openrouter/qwen3-coder]
cases:
  - id: forecast
    prompt: Oslo?
    workspace: fixtures/py
    checks:
      - mcp_called: weather.forecast
      - mcp_not_called: remote
`)
	wantErrs(t, errs)
	if got := strings.Join(s.EnvRefs(), ","); got != "OTHER,TOKEN,WEATHER_KEY" {
		t.Errorf("EnvRefs = %s", got)
	}
	got := Expand("x-${OTHER}-${OTHER}", func(n string) string { return strings.ToLower(n) })
	if got != "x-other-other" {
		t.Errorf("Expand = %s", got)
	}
	if s.Targets[0].Agent != "opencode" || s.Targets[0].Model != "openrouter/qwen3-coder" {
		t.Errorf("target = %+v", s.Targets[0])
	}
}

func TestPathsMustExist(t *testing.T) {
	_, errs := load(t, `skills: [./nope]
targets: [claude-code:x]
cases:
  - id: one
    prompt: hi
    workspace: fixtures/missing
    checks: [{command: "true"}]
`)
	wantErrs(t, errs, `skill "./nope" does not exist`, `workspace "fixtures/missing" does not exist`)
}

func TestDockerfileHeader(t *testing.T) {
	path := write(t, minimal+"dockerfile: Dockerfile\n")
	dir := filepath.Dir(path)
	must(t, os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM debian\n"), 0o644))
	_, errs := Load(path, agents, 0)
	wantErrs(t, errs, `must start with "ARG BASE"`)

	must(t, os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("# tools\nARG BASE\nFROM ${BASE}\nRUN true\n"), 0o644))
	_, errs = Load(path, agents, 0)
	wantErrs(t, errs)
}

const mcpCase = `mcp:
  - name: weather
    command: [npx, weather]
targets: [claude-code:x]
cases:
  - id: one
    prompt: hi
    checks:
`

func TestMCPCheckInput(t *testing.T) {
	s, errs := load(t, mcpCase+`      - mcp_called:
          tool: weather.forecast
          input: {city: Oslo, days: 1, opts: {units: c, 1: open, true: on}, since: 2024-01-01, id: 1234567890123456789, q: "a<b&c"}
      - mcp_not_called: {tool: weather.alerts, input: {region: "1"}}
`)
	wantErrs(t, errs)
	c := s.Cases[0].Checks
	want := map[string]any{"city": "Oslo", "days": json.Number("1"), "opts": map[string]any{"units": "c", "1": "open", "true": "on"},
		"since": "2024-01-01", "id": json.Number("1234567890123456789"), "q": "a<b&c"}
	if c[0].Value != "weather.forecast" || !reflect.DeepEqual(c[0].Input, want) {
		t.Errorf("check = %+v", c[0])
	}
	if got := c[0].Shown(); got != `weather.forecast {"city":"Oslo","days":1,"id":1234567890123456789,"opts":{"1":"open","true":"on","units":"c"},"q":"a<b&c","since":"2024-01-01"}` {
		t.Errorf("Shown = %s", got)
	}
	if c[1].Type != CheckMCPNotCalled || c[1].Shown() != `weather.alerts {"region":"1"}` {
		t.Errorf("check = %+v", c[1])
	}
}

func TestMCPCheckInputErrors(t *testing.T) {
	_, errs := load(t, mcpCase+`      - mcp_called: {input: {city: Oslo}}
      - mcp_called: {tool: weather.forecast}
      - mcp_called: {tool: weather, input: {city: Oslo}}
      - mcp_called: {tool: weather.forecast, input: {}}
      - mcp_called: {tool: weather.forecast, input: [city]}
      - mcp_called: {tool: weather.forecast, input: {city: Oslo}, args: x}
      - mcp_called: {tool: nope.forecast, input: {city: Oslo}}
      - skill_loaded: {tool: weather.forecast, input: {city: Oslo}}
      - mcp_called: [weather.forecast]
`)
	wantErrs(t, errs,
		`check is missing required field "tool"`,
		`check is missing required field "input"`,
		`tool must be "<server>.<tool>"`,
		`input must have at least one key`,
		`input must be a mapping`,
		`unknown field "args" in mcp_called`,
		`mcp_called names MCP server "nope"`,
		`skill_loaded must be a string`,
		`mcp_called must be a string or a map with "tool" and "input"`,
	)
}

func TestReplies(t *testing.T) {
	s, errs := load(t, minimal+`    replies:
      - question: which color
        answer: blue
      - question: the work is finished
        stop: true
`)
	wantErrs(t, errs)
	rs := s.Cases[0].Replies
	if len(rs) != 2 || rs[0].Question != "which color" || rs[0].Answer != "blue" || rs[0].Stop {
		t.Fatalf("replies = %+v", rs)
	}
	if rs[1].Question != "the work is finished" || !rs[1].Stop || rs[1].Answer != "" {
		t.Fatalf("stop reply = %+v", rs[1])
	}
}

func TestBadReplies(t *testing.T) { // AC-SUITE-13
	_, errs := load(t, minimal+`    replies:
      - answer: x
      - question: ""
        answer: x
      - question: q
        answer: ""
      - question: q
        answer: x
        stop: true
      - question: q
      - question: q
        stop: false
      - question: q
        answer: x
        then: y
      - question: done
        stop: true
`)
	wantErrs(t, errs,
		`missing required field "question"`,
		"question must not be empty",
		"answer must not be empty",
		`only one of "answer" and "stop"`,
		`needs "answer" or "stop: true"`,
		`stop must be true`,
		`unknown field "then"`)
	for i, line := range []int{9, 10, 13, 14, 17, 19, 22} {
		if errs[i].Line != line {
			t.Errorf("error %d at line %d, want %d", i, errs[i].Line, line)
		}
	}
}

func TestRepliesNeedStop(t *testing.T) { // AC-SUITE-15
	_, errs := load(t, minimal+`    replies:
      - question: which color
        answer: blue
`)
	wantErrs(t, errs, `case "one"`)
	if errs[0].Line != 9 || !strings.Contains(errs[0].Msg, "stop") {
		t.Errorf("error = %+v", errs[0])
	}
}

func TestHasReplies(t *testing.T) {
	s, _ := load(t, minimal+`    replies:
      - question: done
        stop: true
`)
	if !s.HasReplies() {
		t.Error("HasReplies = false")
	}
	s, _ = load(t, minimal)
	if s.HasReplies() {
		t.Error("HasReplies = true for a suite without replies")
	}
}
