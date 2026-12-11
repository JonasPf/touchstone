//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const oneCase = `targets: [claude-code:stub-model]
cases:
  - id: one
    prompt: say hi
    checks:
      - skill_not_loaded: csv-tools
`

// AC-SUITE-10: validate on a valid suite prints ok, exits 0, and starts no container.
// With DOCKER_HOST pointing nowhere, any Docker use would fail.
func TestValidateValidSuite(t *testing.T) {
	dir := newSuite(t, header+oneCase)
	e := env(t, "")
	e["DOCKER_HOST"] = "unix:///nonexistent/docker.sock"
	r := touchstone(t, dir, e, "validate")
	wantCode(t, r, 0)
	if strings.TrimSpace(r.stdout) != "ok" {
		t.Errorf("stdout = %q, want ok", r.stdout)
	}
	noContainers(t)
}

// AC-SUITE-2: an unknown field fails with exit code 2 and names the field and its line.
func TestUnknownField(t *testing.T) {
	dir := newSuite(t, header+oneCase+"colour: red\n")
	for _, cmd := range []string{"run", "validate"} {
		r := touchstone(t, dir, env(t, ""), cmd)
		wantCode(t, r, 2)
		contains(t, r.stderr, `touchstone.yaml:12: unknown field "colour"`, cmd+" stderr")
	}
}

// AC-SUITE-3, AC-SUITE-11: a suite with two errors reports both, with their lines.
func TestTwoErrors(t *testing.T) {
	dir := newSuite(t, header+`targets: [claude-code:stub-model]
runs: 0
cases:
  - id: one
    prompt: hi
    checks:
      - skill_loaded: missing-skill
`)
	for _, cmd := range []string{"run", "validate"} {
		r := touchstone(t, dir, env(t, ""), cmd)
		wantCode(t, r, 2)
		contains(t, r.stderr, "touchstone.yaml:7: runs must be", cmd+" stderr")
		contains(t, r.stderr, `touchstone.yaml:12: skill_loaded names skill "missing-skill"`, cmd+" stderr")
	}
}

// AC-SUITE-4: a suite with no skills and no MCP servers fails validation.
func TestNoSkillOrMCP(t *testing.T) {
	dir := newSuite(t, oneCase[:len(oneCase)-len("      - skill_not_loaded: csv-tools\n")]+"      - command: \"true\"\n")
	r := touchstone(t, dir, env(t, ""), "validate")
	wantCode(t, r, 2)
	contains(t, r.stderr, "at least one skill or one MCP server", "stderr")
}

// AC-SUITE-5: an MCP server with both command and url, or neither, fails validation.
func TestMCPCommandOrURL(t *testing.T) {
	for _, server := range []string{"{name: weather, command: [x], url: 'https://x/mcp'}", "{name: weather}"} {
		dir := newSuite(t, "mcp: ["+server+"]\n"+oneCase[:strings.Index(oneCase, "      - skill")]+"      - mcp_called: weather\n")
		r := touchstone(t, dir, env(t, ""), "validate")
		wantCode(t, r, 2)
		contains(t, r.stderr, `mcp server "weather" needs exactly one of "command" or "url"`, "stderr")
	}
}

// AC-SUITE-6: a check naming an undefined skill or MCP server fails validation.
func TestUndefinedSkillOrServer(t *testing.T) {
	dir := newSuite(t, header+`targets: [claude-code:stub-model]
cases:
  - id: one
    prompt: hi
    checks:
      - skill_loaded: pdf-tools
      - mcp_called: calendar.list
`)
	r := touchstone(t, dir, env(t, ""), "validate")
	wantCode(t, r, 2)
	contains(t, r.stderr, `skill "pdf-tools", which the suite does not define`, "stderr")
	contains(t, r.stderr, `MCP server "calendar", which the suite does not define`, "stderr")
}

// AC-AGENT-2: target gemini:pro fails validation naming the unknown agent.
func TestUnknownAgent(t *testing.T) {
	dir := newSuite(t, header+strings.Replace(oneCase, "claude-code:stub-model", "gemini:pro", 1))
	r := touchstone(t, dir, env(t, ""), "validate")
	wantCode(t, r, 2)
	contains(t, r.stderr, `unknown agent "gemini"`, "stderr")
}

const weatherKeySuite = `skills: [./my-skill]
mcp:
  - name: weather
    command: [npx, -y, weather-mcp]
    env: {WEATHER_KEY: "${WEATHER_KEY}"}
dockerfile: Dockerfile
` + oneCase

// AC-SUITE-12: validate on a suite using an unset ${WEATHER_KEY} exits 0.
func TestValidateIgnoresEnv(t *testing.T) {
	dir := newSuite(t, weatherKeySuite)
	r := touchstone(t, dir, env(t, ""), "validate")
	wantCode(t, r, 0)
}

// AC-SUITE-7: run with an unset ${WEATHER_KEY} exits 2 naming it, and no container starts.
func TestRunNeedsEnv(t *testing.T) {
	dir := newSuite(t, weatherKeySuite)
	r := touchstone(t, dir, env(t, ""), "run")
	wantCode(t, r, 2)
	contains(t, r.stderr, "WEATHER_KEY", "stderr")
	assertNothingStarted(t, dir, r)
}

// AC-CHECK-9: a rubric check without OPENROUTER_API_KEY exits 2 before any container starts.
func TestRubricNeedsKey(t *testing.T) {
	dir := newSuite(t, header+oneCase+"      - rubric: Says hi\n")
	e := env(t, "")
	delete(e, "OPENROUTER_API_KEY")
	r := touchstone(t, dir, e, "run")
	wantCode(t, r, 2)
	contains(t, r.stderr, "OPENROUTER_API_KEY", "stderr")
	assertNothingStarted(t, dir, r)
}

// AC-AGENT-3: an opencode target with none of its env vars and no stored OpenCode login
// fails setup with exit 2, naming all of them. Here opencode isn't on PATH at all; an
// installed opencode with no logins prints [], tested in TestOpenCodeNoStoredLogins.
func TestOpenCodeNoAuth(t *testing.T) {
	dir := newSuite(t, header+strings.Replace(oneCase, "claude-code:stub-model", openT, 1))
	e := env(t, "")
	delete(e, "ANTHROPIC_API_KEY")
	delete(e, "OPENROUTER_API_KEY")
	r := touchstone(t, dir, e, "run")
	wantCode(t, r, 2)
	for _, name := range []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "OPENROUTER_API_KEY", "opencode auth export"} {
		contains(t, r.stderr, name, "stderr")
	}
	assertNothingStarted(t, dir, r)
}

// AC-AGENT-3: an installed opencode with no stored logins counts as no login.
func TestOpenCodeNoStoredLogins(t *testing.T) {
	dir := newSuite(t, header+strings.Replace(oneCase, "claude-code:stub-model", openT, 1))
	e := env(t, "")
	delete(e, "ANTHROPIC_API_KEY")
	delete(e, "OPENROUTER_API_KEY")
	fakeOpenCode(t, e, "[]")
	r := touchstone(t, dir, e, "run")
	wantCode(t, r, 2)
	contains(t, r.stderr, "opencode has no auth", "stderr")
	assertNothingStarted(t, dir, r)
}

// AC-AGENT-18: a codex target with no CODEX_API_KEY and no ~/.codex/auth.json fails setup
// with exit 2, naming both.
func TestCodexNoAuth(t *testing.T) {
	dir := newSuite(t, header+strings.Replace(oneCase, "claude-code:stub-model", codexT, 1))
	e := env(t, "")
	delete(e, "CODEX_API_KEY")
	r := touchstone(t, dir, e, "run")
	wantCode(t, r, 2)
	for _, name := range []string{"CODEX_API_KEY", ".codex/auth.json"} {
		contains(t, r.stderr, name, "stderr")
	}
	assertNothingStarted(t, dir, r)
}

// AC-RUN-4: when Docker is not reachable, touchstone exits 2 with a message saying so.
func TestDockerUnreachable(t *testing.T) {
	dir := newSuite(t, header+oneCase)
	e := env(t, "")
	e["DOCKER_HOST"] = "unix:///nonexistent/docker.sock"
	r := touchstone(t, dir, e, "run")
	wantCode(t, r, 2)
	contains(t, r.stderr, "Docker is not reachable", "stderr")
}

// assertNothingStarted checks a run that failed setup: no run lines, no results, no containers.
func assertNothingStarted(t *testing.T, dir string, r result) {
	t.Helper()
	if r.stdout != "" {
		t.Errorf("stdout should be empty, got %q", r.stdout)
	}
	if _, err := os.Stat(filepath.Join(dir, ".touchstone")); !os.IsNotExist(err) {
		t.Errorf(".touchstone was created")
	}
	noContainers(t)
}

// AC-CHECK-13: a map-form MCP check with missing, empty, or unknown fields fails validation.
func TestBadMCPCheckInput(t *testing.T) {
	dir := newSuite(t, header+`targets: [claude-code:stub-model]
cases:
  - id: one
    prompt: say hi
    checks:
      - mcp_called: {input: {city: Oslo}}
      - mcp_not_called: {tool: weather.forecast}
      - mcp_called: {tool: weather, input: {city: Oslo}}
      - mcp_called: {tool: weather.forecast, input: {}}
      - mcp_called: {tool: weather.forecast, input: {city: Oslo}, args: x}
`)
	r := touchstone(t, dir, env(t, ""), "validate")
	wantCode(t, r, 2)
	contains(t, r.stderr, `touchstone.yaml:11: check is missing required field "tool"`, "stderr")
	contains(t, r.stderr, `touchstone.yaml:12: check is missing required field "input"`, "stderr")
	contains(t, r.stderr, `touchstone.yaml:13: tool must be "<server>.<tool>"`, "stderr")
	contains(t, r.stderr, `touchstone.yaml:14: input must have at least one key`, "stderr")
	contains(t, r.stderr, `touchstone.yaml:15: unknown field "args" in mcp_called`, "stderr")
	noContainers(t)
}
