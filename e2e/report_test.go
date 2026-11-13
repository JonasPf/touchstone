//go:build e2e

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// AC-RESULT-7, AC-RESULT-8, AC-RESULT-9: Playwright checks a report written by a real eval
// (see playwright/report.spec.mjs).
func TestReport(t *testing.T) {
	judge := newFakeJudge(t)
	dir := newSuite(t, header+`targets: [claude-code:stub-model, opencode:openrouter/qwen3-coder]
runs: 2
cases:
  - id: forecast
    prompt: replay weather-forecast
    checks:
      - mcp_called: weather.forecast
      - rubric: p=0.3 The answer gives the temperature in °F.
  - id: files
    prompt: |
      sh echo 'print("bye")' > bar.py
      say created bar.py
    workspace: fixtures/py
    checks:
      - command: test -f bar.py
`)
	wantCode(t, touchstone(t, dir, env(t, judge.srv.URL), "run"), 1)
	reportPath, err := filepath.Abs(filepath.Join(resultsDir(t, dir), "report.html"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("npx", "playwright", "test", "--config", "playwright.config.mjs", "report.spec.mjs")
	cmd.Dir = "playwright"
	cmd.Env = append(os.Environ(), "REPORT_HTML="+reportPath)
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("playwright: %v", err)
	}
}
