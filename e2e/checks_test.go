//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// checksSuite runs on both agents. Each case lists checks with the result they must have.
const checksSuite = header + `targets: [claude-code:stub-model, opencode:openrouter/qwen3-coder, codex:stub-model]
runs: 1
min_passes: 1
cases:
  - id: forecast
    prompt: replay weather-forecast
    checks:
      - mcp_called: weather.forecast      # true
      - mcp_not_called: weather.forecast  # false
      - mcp_called: weather               # true
      - skill_loaded: csv-tools           # false
      - skill_not_loaded: csv-tools       # true
  - id: forecast-input
    prompt: replay weather-forecast
    checks:
      - mcp_called: {tool: weather.forecast, input: {city: Oslo}}           # true
      - mcp_called: {tool: weather.forecast, input: {city: Oslo, days: 1}}  # true
      - mcp_called: {tool: weather.forecast, input: {city: Bergen}}         # false
      - mcp_called: {tool: weather.forecast, input: {days: "1"}}            # false
      - mcp_not_called: {tool: weather.forecast, input: {city: Oslo}}       # false
      - mcp_not_called: {tool: weather.forecast, input: {city: Bergen}}     # true
  - id: alerts
    prompt: replay weather-alerts
    checks:
      - mcp_called: weather.forecast      # false
      - mcp_not_called: weather.forecast  # true
      - mcp_called: weather               # true
      - mcp_not_called: weather           # false
  - id: skill-load
    prompt: replay skill-load
    checks:
      - skill_loaded: csv-tools           # true
      - skill_not_loaded: csv-tools       # false
  - id: skill-read
    prompt: replay skill-read
    checks:
      - skill_loaded: csv-tools           # true
  - id: no-tools
    prompt: replay no-tools
    checks:
      - skill_loaded: csv-tools           # false
      - skill_not_loaded: csv-tools       # true
      - mcp_called: weather               # false
  - id: files
    prompt: |
      sh echo 'print("bye")' > bar.py
      say created bar.py
    workspace: fixtures/py
    checks:
      - command: test -f bar.py           # true
      - command: test -f nothing.py       # false
  - id: empty-workspace
    prompt: say nothing to do
    checks:
      - command: test -z "$(ls -A)"       # true
  - id: slow-check
    prompt: say hi
    checks:
      - command: sleep 70                 # false
`

// wantChecks holds the expected result of each check, per case, in order.
var wantChecks = map[string][]bool{
	"forecast":        {true, false, true, false, true},
	"forecast-input":  {true, true, false, false, false, true},
	"alerts":          {false, true, true, false},
	"skill-load":      {true, false},
	"skill-read":      {true},
	"no-tools":        {false, true, false},
	"files":           {true, false},
	"empty-workspace": {true},
	"slow-check":      {false},
}

// AC-CHECK-1, AC-CHECK-2, AC-CHECK-3, AC-CHECK-4, AC-CHECK-5, AC-CHECK-6, AC-CHECK-12, AC-SUITE-8,
// AC-AGENT-6, AC-AGENT-7, AC-AGENT-8, AC-RESULT-5, AC-RESULT-6:
// every check type on recorded transcripts of both agents.
func TestChecks(t *testing.T) {
	dir := newSuite(t, checksSuite)
	r := touchstone(t, dir, env(t, ""), "run")
	wantCode(t, r, 1)
	res := readResults(t, dir)
	for _, target := range []string{claudeT, openT, codexT} {
		agent, _, _ := strings.Cut(target, ":")
		for caseID, want := range wantChecks {
			run := cellOf(t, res, caseID, target).Results[0]
			if len(run.Checks) != len(want) {
				t.Errorf("%s %s: %d checks, want %d (status %s %q)", caseID, target, len(run.Checks), len(want), run.Status, run.Reason)
				continue
			}
			for i, w := range want {
				if run.Checks[i].Passed != w {
					t.Errorf("%s %s: check %s: %s passed=%v, want %v", caseID, target, run.Checks[i].Type, run.Checks[i].Value, run.Checks[i].Passed, w)
				}
			}
		}

		// AC-AGENT-6, 7, 8: recorded streams convert to the expected transcripts.
		for _, rec := range []string{"weather-forecast", "weather-alerts", "skill-load", "skill-read", "no-tools"} {
			caseID := strings.TrimPrefix(rec, "weather-")
			got := lines(t, readFile(t, filepath.Join(runDir(t, dir, caseID, target, 1), "transcript.jsonl")))
			want := append([]map[string]any{{"type": "message", "role": "user", "text": "replay " + rec}},
				lines(t, readFile(t, filepath.Join("testdata/recordings", agent, rec+".transcript.jsonl")))...)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s %s transcript:\n got %v\nwant %v", agent, rec, got, want)
			}
		}

		// AC-RESULT-5: a created file appears in diff.patch.
		diff := readFile(t, filepath.Join(runDir(t, dir, "files", target, 1), "diff.patch"))
		contains(t, diff, "+++ b/bar.py", "diff.patch")
		contains(t, diff, `+print("bye")`, "diff.patch")

		// AC-RESULT-6: results.json fields.
		run := cellOf(t, res, "files", target).Results[0]
		if run.Checks[0].ExitCode == nil || *run.Checks[0].ExitCode != 0 || run.Checks[1].ExitCode == nil || *run.Checks[1].ExitCode != 1 {
			t.Errorf("command exit codes missing: %+v", run.Checks)
		}
		if fi := cellOf(t, res, "forecast-input", target).Results[0]; fi.Reason != `mcp_called: weather.forecast {"city":"Bergen"}` {
			t.Errorf("forecast-input reason = %q", fi.Reason)
		}
		fc := cellOf(t, res, "forecast", target).Results[0]
		if fc.InputTokens == nil || fc.OutputTokens == nil || fc.DurationMS <= 0 {
			t.Errorf("forecast tokens/duration: %+v", fc)
		}
		if nt := cellOf(t, res, "files", target).Results[0]; nt.InputTokens != nil {
			t.Errorf("tokens should be null when the agent reports none: %v", *nt.InputTokens)
		}
	}
	assertResultsJSONFields(t, dir)
	noContainers(t)
}

// AC-RESULT-6: results.json holds every listed field, and p_pass for each rubric check.
func TestResultsJSONRubric(t *testing.T) {
	judge := newFakeJudge(t)
	dir := newSuite(t, header+`targets: [claude-code:stub-model]
runs: 1
cases:
  - id: forecast
    prompt: replay weather-forecast
    checks:
      - command: "true"
      - rubric: p=0.8 The answer gives the temperature in °C.
`)
	wantCode(t, touchstone(t, dir, env(t, judge.srv.URL), "run"), 0)
	assertResultsJSONFields(t, dir)
	run := cellOf(t, readResults(t, dir), "forecast", claudeT).Results[0]
	if run.Checks[1].PPass == nil || *run.Checks[1].PPass != 0.8 {
		t.Errorf("rubric p_pass: %+v", run.Checks[1])
	}

	// AC-CHECK-8: the judge request.
	if len(judge.requests) != 1 {
		t.Fatalf("%d judge requests, want 1", len(judge.requests))
	}
	req := judge.requests[0]
	state := req["state"].(map[string]any)
	qs := req["questions"].(map[string]any)
	if req["model"] != "typesafe/jev-1.14" || state["prompt"] != "replay weather-forecast" ||
		state["final_message"] != "It's 5°C and overcast in Oslo." || state["workspace_diff"] != "" || len(qs) != 1 {
		t.Errorf("judge request: %v", req)
	}
	for _, q := range qs {
		q := q.(map[string]any)
		if q["type"] != "noul" || q["instructions"] != "p=0.8 The answer gives the temperature in °C." {
			t.Errorf("question: %v", q)
		}
	}
}

// assertResultsJSONFields checks the raw results.json keys, so null and false values count.
func assertResultsJSONFields(t *testing.T, dir string) {
	t.Helper()
	var raw map[string]any
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(resultsDir(t, dir), "results.json"))), &raw); err != nil {
		t.Fatal(err)
	}
	has := func(m map[string]any, keys ...string) {
		for _, k := range keys {
			if _, ok := m[k]; !ok {
				t.Errorf("results.json lacks %s in %v", k, m)
			}
		}
	}
	has(raw, "started_at", "finished_at", "passed", "cases")
	for _, c := range raw["cases"].([]any) {
		c := c.(map[string]any)
		has(c, "id", "targets")
		for _, tg := range c["targets"].([]any) {
			tg := tg.(map[string]any)
			has(tg, "target", "passed", "passes", "runs", "min_passes", "results")
			for _, run := range tg["results"].([]any) {
				run := run.(map[string]any)
				has(run, "n", "status", "reason", "duration_ms", "input_tokens", "output_tokens", "checks")
				for _, ch := range run["checks"].([]any) {
					ch := ch.(map[string]any)
					has(ch, "type", "value", "passed")
					switch ch["type"] {
					case "command":
						if _, ok := ch["exit_code"]; !ok && ch["passed"] == true {
							t.Errorf("command check without exit_code: %v", ch)
						}
					case "rubric":
						has(ch, "p_pass")
					}
				}
			}
		}
	}
}

// AC-AGENT-1, AC-AGENT-4: an opencode target whose only auth is a stored OpenCode login
// runs with the login imported, and with the model as is.
func TestOpenCodeStoredLogin(t *testing.T) {
	dir := newSuite(t, header+`targets: [opencode:openrouter/qwen3-coder]
runs: 1
cases:
  - id: one
    prompt: say hi
    checks:
      - command: grep -q sk-or-v1-from-opencode-login ~/.local/share/opencode/imported-auth.json
      - command: test "$(stat -c %a ~/.local/share/opencode/imported-auth.json)" = 600
`)
	e := env(t, "")
	delete(e, "ANTHROPIC_API_KEY")
	delete(e, "OPENROUTER_API_KEY")
	fakeOpenCode(t, e, `[{"id":"cred_1","integrationID":"openrouter","label":"OpenRouter","active":true,"value":{"type":"key","key":"sk-or-v1-from-opencode-login"}}]`)
	r := touchstone(t, dir, e, "run")
	wantCode(t, r, 0)
	log := readFile(t, filepath.Join(runDir(t, dir, "one", openT, 1), "agent.log"))
	contains(t, log, `stub argv: ["opencode", "run"`, "agent.log")
	contains(t, log, `"--model", "openrouter/qwen3-coder"`, "agent.log")
}

// AC-AGENT-18: a codex target whose only auth is ~/.codex/auth.json runs with the file in
// its container, readable only by the container user.
func TestCodexStoredLogin(t *testing.T) {
	dir := newSuite(t, header+`targets: [`+codexT+`]
runs: 1
cases:
  - id: one
    prompt: say hi
    checks:
      - command: grep -q from-codex-login ~/.codex/auth.json
      - command: test "$(stat -c %a ~/.codex/auth.json)" = 600
`)
	e := env(t, "")
	delete(e, "CODEX_API_KEY")
	writeFile(t, filepath.Join(e["HOME"], ".codex", "auth.json"), `{"OPENAI_API_KEY":"sk-from-codex-login"}`, 0o600)
	wantCode(t, touchstone(t, dir, e, "run"), 0)
	log := readFile(t, filepath.Join(runDir(t, dir, "one", codexT, 1), "agent.log"))
	contains(t, log, `stub argv: ["codex", "exec", "--json", "--model", "stub-model"`, "agent.log")
}

// AC-AGENT-5, AC-SANDBOX-8: on each agent, the suite's skills and MCP servers are installed;
// npx and uvx stdio servers start (the stub image layer adds neither); a run that changes
// nothing has an empty diff.
func TestSkillsAndMCPServersAvailable(t *testing.T) {
	dir := newSuite(t, `skills: [./my-skill]
mcp:
  - name: memory
    command: [npx, -y, "@modelcontextprotocol/server-memory@2.1.1"]
  - name: time
    command: [uvx, "mcp-server-time==2026.11.11"]
  - name: remote
    url: https://example.com/mcp
    headers: {Authorization: "Bearer ${REMOTE_TOKEN}"}
dockerfile: Dockerfile
targets: [claude-code:stub-model, opencode:openrouter/qwen3-coder, codex:stub-model]
runs: 1
cases:
  - id: config
    prompt: check-config csv-tools memory,time,remote
    workspace: fixtures/py
    checks:
      - skill_not_loaded: csv-tools
`)
	e := env(t, "")
	e["REMOTE_TOKEN"] = "remote-token-value"
	r := touchstone(t, dir, e, "run")
	wantCode(t, r, 0)
	for _, target := range []string{claudeT, openT, codexT} {
		rd := runDir(t, dir, "config", target, 1)
		contains(t, readFile(t, filepath.Join(rd, "transcript.jsonl")), "config ok: skills csv-tools; mcp memory=", "transcript")
		if diff := readFile(t, filepath.Join(rd, "diff.patch")); diff != "" {
			t.Errorf("%s: diff of a run that changed nothing: %s", target, diff)
		}
	}
}

func lines(t *testing.T, s string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for l := range bytes.SplitSeq(bytes.TrimSpace([]byte(s)), []byte("\n")) {
		var m map[string]any
		if err := json.Unmarshal(l, &m); err != nil {
			t.Fatalf("bad JSON line %s: %v", l, err)
		}
		out = append(out, m)
	}
	return out
}
