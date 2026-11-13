//go:build e2e

package e2e

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// AC-SANDBOX-2, AC-SANDBOX-4, AC-SANDBOX-5, AC-SANDBOX-9, AC-SANDBOX-11: inside a run the
// user is not root, the root filesystem is read-only, host files and env stay out, and the
// suite dockerfile's tools are present on every agent.
func TestSandbox(t *testing.T) {
	hostHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := newSuite(t, header+`targets: [claude-code:stub-model, opencode:openrouter/qwen3-coder]
runs: 1
cases:
  - id: sandbox
    prompt: say hi
    checks:
      - command: test "$(id -u)" != 0
      - command: "! touch /usr/touchstone-test 2>/dev/null"
      - command: test ! -e /var/run/docker.sock && test ! -e /run/docker.sock
      - command: test ! -e '`+hostHome+`'
      - command: "! env | grep -q UNRELATED_SECRET"
      - command: hello-tool
      - command: tool.sh
`)
	e := env(t, "")
	e["UNRELATED_SECRET"] = "do-not-pass-me"
	r := touchstone(t, dir, e, "run")
	wantCode(t, r, 0)
	noContainers(t)
}

// AC-SANDBOX-3: inside a run, a process using more than 4 GB of memory is killed.
func TestMemoryLimit(t *testing.T) {
	dir := newSuite(t, header+`targets: [claude-code:stub-model]
runs: 1
cases:
  - id: memory
    prompt: say hi
    checks:
      - command: python3 -c "b = b'x' * (1024 ** 3)"
      - command: python3 -c "b = b'x' * (5 * 1024 ** 3)"
`)
	r := touchstone(t, dir, env(t, ""), "run")
	wantCode(t, r, 1)
	run := cellOf(t, readResults(t, dir), "memory", claudeT).Results[0]
	if !run.Checks[0].Passed {
		t.Errorf("1 GB should fit: %+v", run.Checks[0])
	}
	if c := run.Checks[1]; c.Passed || c.ExitCode == nil || *c.ExitCode != 137 {
		t.Errorf("5 GB should be killed (exit 137): %+v exit %v", c, c.ExitCode)
	}
}

// AC-SANDBOX-6, AC-SANDBOX-7: the judge key stays out of claude-code containers, and secret
// values in agent output never reach a result file.
func TestRedaction(t *testing.T) {
	judge := newFakeJudge(t)
	dir := newSuite(t, header+`targets: [claude-code:stub-model]
runs: 1
cases:
  - id: leak
    prompt: |
      say my key is $ANTHROPIC_API_KEY
      sh echo "stderr key $ANTHROPIC_API_KEY" >&2
      sh echo "$ANTHROPIC_API_KEY" > key.txt
      sh cat ~/.claude/.credentials.json >&2
    checks:
      - command: test -z "${OPENROUTER_API_KEY:-}"
      - command: "! env | grep -q OPENROUTER"
      - rubric: p=0.9 Says the key.
`)
	e := env(t, judge.srv.URL)
	const accessToken = "sk-ant-oat01-login-file-token"
	writeFile(t, filepath.Join(e["HOME"], ".claude/.credentials.json"), `{"claudeAiOauth":{"accessToken":"`+accessToken+`","expiresAt":1}}`, 0o600)
	r := touchstone(t, dir, e, "run")
	wantCode(t, r, 0)

	rd := runDir(t, dir, "leak", claudeT, 1)
	for _, f := range []string{"transcript.jsonl", "agent.log", "diff.patch", "../../../../report.html"} {
		contains(t, readFile(t, filepath.Join(rd, f)), "[REDACTED:ANTHROPIC_API_KEY]", f)
	}
	contains(t, readFile(t, filepath.Join(rd, "agent.log")), "[REDACTED:accessToken]", "agent.log")
	_ = filepath.WalkDir(resultsDir(t, dir), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			data := readFile(t, path)
			if strings.Contains(data, anthropicKey) || strings.Contains(data, accessToken) {
				t.Errorf("%s holds a secret", path)
			}
		}
		return err
	})
	for _, req := range judge.requests {
		if s := strings.Join([]string{req["state"].(map[string]any)["final_message"].(string)}, ""); strings.Contains(s, anthropicKey) {
			t.Errorf("judge received the key: %s", s)
		}
	}
}
