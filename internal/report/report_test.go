package report

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"touchstone/internal/transcript"
)

func sample() *Results {
	return &Results{StartedAt: "2026-11-12T21:04:55Z", Passed: false, Cases: []CaseResult{
		{ID: "forecast", Targets: []TargetResult{
			{Target: "claude-code:sonnet", Passed: true, Passes: 2, Runs: 3, MinPasses: 2},
			{Target: "opencode:qwen3-coder", Passed: false, Passes: 1, Runs: 3, MinPasses: 2, Results: []RunResult{
				{N: 1, Status: Fail, Reason: "rubric: says </script>", Transcript: []transcript.Event{{Type: transcript.Message, Role: "user", Text: "<b>hi</b>"}}},
			}},
		}},
	}}
}

func TestTerminal(t *testing.T) {
	var b bytes.Buffer
	term := NewTerminal(&b, []string{"forecast", "no-trigger"}, []string{"claude-code:sonnet", "opencode:qwen3-coder"})
	term.Run("forecast", "claude-code:sonnet", RunResult{N: 2, Status: Pass, DurationMS: 41_000})
	term.Run("no-trigger", "opencode:qwen3-coder", RunResult{N: 1, Status: Error, DurationMS: 3_000, Reason: "agent exited 1: boom\nline"})
	term.Summary(sample(), []string{"claude-code:sonnet", "opencode:qwen3-coder"}, "r/report.html", false)
	want := `✓ forecast    claude-code:sonnet    #2  41s
! no-trigger  opencode:qwen3-coder  #1  3s  agent exited 1: boom
case      claude-code:sonnet  opencode:qwen3-coder
forecast  2/3 pass            1/3 FAIL

FAIL  1 of 2 failed  →  r/report.html
`
	if b.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", b.String(), want)
	}
}

func TestDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{41 * time.Second: "41s", 372 * time.Second: "6m 12s", 3720 * time.Second: "1h 2m"} {
		if got := Duration(d); got != want {
			t.Errorf("%v: got %s want %s", d, got, want)
		}
	}
}

func TestHTMLEmbedsDataSafely(t *testing.T) {
	page := string(HTML(sample(), "./touchstone.yaml", []string{"claude-code:sonnet", "opencode:qwen3-coder"}, 1000, false))
	if strings.Contains(page, "__TOUCHSTONE_DATA__") {
		t.Fatal("data placeholder not replaced")
	}
	if strings.Count(page, "</script>") != 1 {
		t.Error("data can end the script element")
	}
	for _, want := range []string{`"transcript":[{"type":"message","role":"user","text":"` + "\\u003cb\\u003ehi\\u003c/b\\u003e" + `"}]`, `"suite":"./touchstone.yaml"`} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	if strings.Contains(page, "http://") || strings.Contains(page, "https://") {
		t.Error("report must not load anything from the network")
	}
}
