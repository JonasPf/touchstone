//go:build e2e

package e2e

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"touchstone/internal/report"
)

// runLine matches a terminal run line: status, case, target, run number, duration.
var runLine = regexp.MustCompile(`^([✓✗!]) (\S+)\s+(\S+)\s+#(\d+)\s+(\d+[smh][^ ]*)`)

// AC-SUITE-1, AC-RUN-1, AC-RUN-2, AC-RUN-3, AC-RESULT-1, AC-RESULT-3, AC-RESULT-4, AC-RUN-7, AC-SANDBOX-1:
// a suite with defaults, 2 cases and 3 targets starts 18 runs, at most 4 at once, and
// writes every result file.
func TestMatrix(t *testing.T) {
	targets := []string{"claude-code:model-a", "claude-code:model-b", openT}
	dir := newSuite(t, header+`targets: [`+strings.Join(targets, ", ")+`]
cases:
  - id: first
    prompt: |
      sleep 1
      say done
    checks:
      - skill_not_loaded: csv-tools
  - id: second
    prompt: say done
    checks:
      - mcp_not_called: weather
`)
	var mu sync.Mutex
	maxSeen := 0
	stop := make(chan struct{})
	polled := make(chan struct{})
	go func() {
		defer close(polled)
		for {
			select {
			case <-stop:
				return
			case <-time.After(100 * time.Millisecond):
			}
			n := len(containers(t))
			mu.Lock()
			maxSeen = max(maxSeen, n)
			mu.Unlock()
		}
	}()

	// Stdout goes to a file, as when piped to a file in CI.
	outPath := filepath.Join(t.TempDir(), "out.txt")
	out, err := os.Create(outPath)
	if err != nil {
		t.Fatal(err)
	}
	cmd := command(dir, env(t, ""), "run") // no path: ./touchstone.yaml
	cmd.Stdout, cmd.Stderr = out, out
	runErr := cmd.Run()
	out.Close()
	close(stop)
	<-polled
	stdout := readFile(t, outPath)
	t.Log(stdout)
	if runErr != nil {
		t.Fatalf("exit: %v", runErr) // AC-RUN-7: 0 when every case passes
	}

	if strings.Contains(stdout, "\x1b") {
		t.Error("output piped to a file has ANSI codes")
	}
	lines := 0
	for l := range strings.SplitSeq(stdout, "\n") {
		if m := runLine.FindStringSubmatch(l); m != nil && m[1] == "✓" {
			lines++
		}
	}
	if lines != 18 {
		t.Errorf("got %d run lines, want 18", lines)
	}
	if maxSeen > 4 || maxSeen < 2 {
		t.Errorf("at most %d containers at once, want 2 to 4", maxSeen)
	}

	res := readResults(t, dir)
	for _, c := range []string{"first", "second"} {
		for _, tg := range targets {
			cell := cellOf(t, res, c, tg)
			if cell.Runs != 3 || cell.MinPasses != 2 || len(cell.Results) != 3 || cell.Passes != 3 {
				t.Errorf("%s %s: runs=%d min_passes=%d results=%d passes=%d", c, tg, cell.Runs, cell.MinPasses, len(cell.Results), cell.Passes)
			}
			for n := 1; n <= 3; n++ {
				for _, f := range []string{"transcript.jsonl", "agent.log", "diff.patch"} {
					if _, err := os.Stat(filepath.Join(runDir(t, dir, c, tg, n), f)); err != nil {
						t.Error(err)
					}
				}
			}
		}
	}
	for _, f := range []string{"results.json", "report.html"} {
		if _, err := os.Stat(filepath.Join(resultsDir(t, dir), f)); err != nil {
			t.Error(err)
		}
	}
	contains(t, stdout, "PASS  6 of 6 passed  →  .touchstone/results/", "last line")
	noContainers(t)
}

// AC-RUN-6, AC-RESULT-2, AC-CHECK-7, AC-CHECK-10, AC-AGENT-9, AC-RUN-7, AC-RESULT-1:
// pass rules, judge thresholds, judge failures, and agent crashes.
func TestPassRules(t *testing.T) {
	judge := newFakeJudge(t)
	dir := newSuite(t, header+`targets: [claude-code:stub-model]
runs: 3
min_passes: 2
cases:
  - id: two-of-three
    prompt: say answer from {host}
    checks:
      - rubric: outcomes=pass,pass,fail
  - id: pass-error-fail
    prompt: say answer from {host}
    checks:
      - rubric: outcomes=pass,error,fail
  - id: at-half
    prompt: say answer
    checks:
      - rubric: p=0.5
  - id: below-half
    prompt: say answer
    checks:
      - rubric: p=0.49
  - id: crash
    prompt: |
      sh for i in $(seq 1 30); do echo stderr-line-$i >&2; done
      exit 1
    checks:
      - skill_not_loaded: csv-tools
`)
	r := touchstone(t, dir, env(t, judge.srv.URL), "run")
	wantCode(t, r, 2) // AC-RUN-7: a run errored
	res := readResults(t, dir)

	statuses := func(cell report.TargetResult) string {
		var s []string
		for _, run := range cell.Results {
			s = append(s, run.Status)
		}
		return strings.Join(sortStrings(s), ",")
	}
	if c := cellOf(t, res, "two-of-three", claudeT); !c.Passed || c.Passes != 2 || statuses(c) != "fail,pass,pass" {
		t.Errorf("two-of-three: passed=%v %s", c.Passed, statuses(c))
	}
	if !regexp.MustCompile(`(?m)^two-of-three\s+2/3 pass`).MatchString(r.stdout) {
		t.Error("table does not show 2/3 for two-of-three")
	}
	c := cellOf(t, res, "pass-error-fail", claudeT)
	if c.Passed || statuses(c) != "error,fail,pass" {
		t.Errorf("pass-error-fail: passed=%v %s", c.Passed, statuses(c))
	}
	for _, run := range c.Results {
		if run.Status == report.Error {
			contains(t, run.Reason, "judge", "judge error reason")
		}
	}
	judge.mu.Lock()
	for key, outcome := range judge.assigned {
		if outcome == "error" && judge.calls[key] != 3 {
			t.Errorf("judge called %d times for the erroring run, want 3", judge.calls[key])
		}
	}
	judge.mu.Unlock()

	at := cellOf(t, res, "at-half", claudeT)
	below := cellOf(t, res, "below-half", claudeT)
	if !at.Passed || *at.Results[0].Checks[0].PPass != 0.5 || !at.Results[0].Checks[0].Passed {
		t.Errorf("p_pass 0.5 should pass: %+v", at.Results[0])
	}
	if below.Passes != 0 || below.Results[0].Checks[0].Passed {
		t.Errorf("p_pass 0.49 should fail: %+v", below.Results[0])
	}

	crash := cellOf(t, res, "crash", claudeT).Results[0]
	if crash.Status != report.Error || len(crash.Checks) != 0 {
		t.Errorf("crash: status %s, %d checks", crash.Status, len(crash.Checks))
	}
	contains(t, crash.Reason, "agent exited 1", "crash reason")
	contains(t, crash.Reason, "stderr-line-11\n", "crash reason")
	contains(t, crash.Reason, "stderr-line-30", "crash reason")
	if strings.Contains(crash.Reason, "stderr-line-10\n") {
		t.Error("crash reason keeps more than 20 stderr lines")
	}
	if !regexp.MustCompile(`(?m)^! crash\s+claude-code:stub-model\s+#\d\s+\d+s\s+agent exited 1`).MatchString(r.stdout) {
		t.Error("no error line for crash")
	}
	noContainers(t)
}

// AC-RUN-7, AC-CHECK-11: one failing check and two passing checks fail the run; a failed
// case without errors exits 1.
func TestFailingCheckExitsOne(t *testing.T) {
	dir := newSuite(t, header+`targets: [claude-code:stub-model]
runs: 1
cases:
  - id: mixed
    prompt: say hi
    checks:
      - command: "true"
      - command: "false"
      - skill_not_loaded: csv-tools
`)
	r := touchstone(t, dir, env(t, ""), "run")
	wantCode(t, r, 1)
	run := cellOf(t, readResults(t, dir), "mixed", claudeT).Results[0]
	if run.Status != report.Fail || run.Reason != "command: false" {
		t.Errorf("status %s reason %q", run.Status, run.Reason)
	}
	contains(t, r.stdout, "FAIL  1 of 1 failed", "last line")
}

// AC-RUN-5, AC-SANDBOX-1: a run over its timeout is stopped and fails with reason timeout.
func TestTimeout(t *testing.T) {
	dir := newSuite(t, header+`targets: [claude-code:stub-model]
runs: 1
timeout: 3s
cases:
  - id: slow
    prompt: sleep 120
    checks:
      - command: "true"
`)
	start := time.Now()
	r := touchstone(t, dir, env(t, ""), "run")
	wantCode(t, r, 1)
	if time.Since(start) > 90*time.Second {
		t.Errorf("took %v; the run was not stopped", time.Since(start))
	}
	run := cellOf(t, readResults(t, dir), "slow", claudeT).Results[0]
	if run.Status != report.Fail || run.Reason != "timeout" || len(run.Checks) != 0 {
		t.Errorf("status %s reason %q checks %d", run.Status, run.Reason, len(run.Checks))
	}
	noContainers(t)
}

// AC-RUN-8, AC-SANDBOX-1: Ctrl-C removes all containers, writes results for finished runs,
// and exits 2.
func TestInterrupt(t *testing.T) {
	dir := newSuite(t, header+`targets: [claude-code:stub-model]
runs: 2
cases:
  - id: quick
    prompt: say quick
    checks:
      - skill_not_loaded: csv-tools
  - id: slow
    prompt: sleep 600
    checks:
      - skill_not_loaded: csv-tools
`)
	cmd := command(dir, env(t, ""), "run")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	quick := 0
	sc := bufio.NewScanner(stdout)
	var rest strings.Builder
	for quick < 2 && sc.Scan() {
		if m := runLine.FindStringSubmatch(sc.Text()); m != nil && m[2] == "quick" {
			quick++
		}
	}
	// Both slow runs are in progress now.
	waitFor(t, time.Minute, "2 slow containers", func() bool { return len(containers(t)) == 2 })
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	for sc.Scan() {
		rest.WriteString(sc.Text() + "\n")
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var waitErr error
	select {
	case waitErr = <-done:
	case <-time.After(2 * time.Minute):
		_ = cmd.Process.Kill()
		t.Fatal("touchstone did not exit after Ctrl-C")
	}
	if _, isExit := waitErr.(*exec.ExitError); waitErr != nil && !isExit {
		t.Fatal(waitErr)
	}
	t.Log(rest.String())
	if code := cmd.ProcessState.ExitCode(); code != 2 {
		t.Errorf("exit code %d, want 2", code)
	}
	noContainers(t)
	res := readResults(t, dir)
	if n := len(cellOf(t, res, "quick", claudeT).Results); n != 2 {
		t.Errorf("results for %d quick runs, want 2", n)
	}
	if n := len(cellOf(t, res, "slow", claudeT).Results); n != 0 {
		t.Errorf("results for %d unfinished runs, want 0", n)
	}
}

// AC-SANDBOX-10: a second eval with unchanged Dockerfiles and files creates no new images.
func TestImagesReused(t *testing.T) {
	dir := newSuite(t, header+`targets: [claude-code:stub-model, `+openT+`]
runs: 1
cases:
  - id: one
    prompt: say hi
    checks:
      - skill_not_loaded: csv-tools
`)
	wantCode(t, touchstone(t, dir, env(t, ""), "run"), 0)
	before := images(t)
	r := touchstone(t, dir, env(t, ""), "run")
	wantCode(t, r, 0)
	for id := range images(t) {
		if !before[id] {
			t.Errorf("second eval created image %s", id)
		}
	}
}

// AC-SANDBOX-13: each image build prints a building or a using cached line naming the image.
func TestBuildLine(t *testing.T) {
	dir := newSuite(t, header+`targets: [claude-code:stub-model]
runs: 1
cases:
  - id: one
    prompt: say hi
    checks:
      - skill_not_loaded: csv-tools
`)
	// A slow step no earlier eval ran, so the cache can't skip it. It comes before
	// COPY tool.sh, so a changed tool.sh alone rebuilds fast.
	slow := "RUN sleep 4 && echo " + strconv.FormatInt(time.Now().UnixNano(), 10) + "\nCOPY tool.sh"
	writeFile(t, filepath.Join(dir, "Dockerfile"), strings.Replace(stubDockerfile, "COPY tool.sh", slow, 1), 0o644)
	building := "building suite image on claude-code (Dockerfile)\n"
	r := touchstone(t, dir, env(t, ""), "run")
	wantCode(t, r, 0)
	if i := strings.Index(r.stdout, building); i < 0 || i > strings.Index(r.stdout, "✓ one") {
		t.Errorf("slow build: want %q before the first run line", building)
	}

	r = touchstone(t, dir, env(t, ""), "run")
	wantCode(t, r, 0)
	contains(t, r.stdout, "using cached suite image on claude-code (Dockerfile)\n", "cached build")
	if strings.Contains(r.stdout, "building ") {
		t.Error("a cached build printed a building line")
	}

	writeFile(t, filepath.Join(dir, "tool.sh"), "#!/bin/sh\necho changed\n", 0o755)
	r = touchstone(t, dir, env(t, ""), "run")
	wantCode(t, r, 0)
	contains(t, r.stdout, building, "fast rebuild")
}

// AC-SANDBOX-12: a changed file that the suite dockerfile copies reaches the next eval.
func TestCopiedFileChangeRebuilds(t *testing.T) {
	yml := header + `targets: [claude-code:stub-model]
runs: 1
cases:
  - id: tool
    prompt: say hi
    checks:
      - command: tool.sh | grep -q VERSION
`
	dir := newSuite(t, strings.Replace(yml, "VERSION", "first", 1))
	writeFile(t, filepath.Join(dir, "tool.sh"), "#!/bin/sh\necho first\n", 0o755)
	wantCode(t, touchstone(t, dir, env(t, ""), "run"), 0)

	writeFile(t, filepath.Join(dir, "touchstone.yaml"), strings.Replace(yml, "VERSION", "second", 1), 0o644)
	writeFile(t, filepath.Join(dir, "tool.sh"), "#!/bin/sh\necho second\n", 0o755)
	wantCode(t, touchstone(t, dir, env(t, ""), "run"), 0)
}

func sortStrings(s []string) []string {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
	return s
}

// AC-SUITE-9: min_passes 5 with runs 3 needs 3 passes.
func TestMinPassesCapped(t *testing.T) {
	judge := newFakeJudge(t)
	dir := newSuite(t, header+`targets: [claude-code:stub-model]
runs: 3
min_passes: 5
cases:
  - id: all-pass
    prompt: say hi
    checks:
      - skill_not_loaded: csv-tools
  - id: two-pass
    prompt: say answer from {host}
    checks:
      - rubric: outcomes=pass,pass,fail
`)
	r := touchstone(t, dir, env(t, judge.srv.URL), "run")
	wantCode(t, r, 1)
	res := readResults(t, dir)
	if c := cellOf(t, res, "all-pass", claudeT); c.MinPasses != 3 || !c.Passed {
		t.Errorf("all-pass: min_passes %d passed %v", c.MinPasses, c.Passed)
	}
	if c := cellOf(t, res, "two-pass", claudeT); c.MinPasses != 3 || c.Passes != 2 || c.Passed {
		t.Errorf("two-pass: min_passes %d passes %d passed %v", c.MinPasses, c.Passes, c.Passed)
	}
}

// AC-RUN-9: --runs 1 replaces runs: 3, and min_passes is capped at 1.
func TestRunsFlag(t *testing.T) {
	dir := newSuite(t, header+`targets: [claude-code:stub-model]
runs: 3
min_passes: 2
cases:
  - id: one
    prompt: say hi
    checks:
      - skill_not_loaded: csv-tools
`)
	r := touchstone(t, dir, env(t, ""), "run", "touchstone.yaml", "--runs", "1")
	wantCode(t, r, 0)
	c := cellOf(t, readResults(t, dir), "one", claudeT)
	if c.Runs != 1 || c.MinPasses != 1 || len(c.Results) != 1 || c.Passes != 1 || !c.Passed {
		t.Errorf("runs=%d min_passes=%d results=%d passes=%d passed=%v", c.Runs, c.MinPasses, len(c.Results), c.Passes, c.Passed)
	}
	noContainers(t)
}

// AC-RUN-10: --runs 0 exits 2 naming --runs, and no container starts.
func TestRunsFlagInvalid(t *testing.T) {
	dir := newSuite(t, header+oneCase)
	r := touchstone(t, dir, env(t, ""), "run", "--runs", "0")
	wantCode(t, r, 2)
	contains(t, r.stderr, "--runs", "stderr")
	if _, err := os.Stat(filepath.Join(dir, ".touchstone")); err == nil {
		t.Error("results folder written")
	}
	noContainers(t)
}

// AC-RUN-11: --case two runs only case two.
func TestCaseFlag(t *testing.T) {
	dir := newSuite(t, header+`targets: [claude-code:stub-model]
runs: 1
cases:
  - id: one
    prompt: say hi
    checks:
      - skill_not_loaded: csv-tools
  - id: two
    prompt: say hi
    checks:
      - skill_not_loaded: csv-tools
`)
	r := touchstone(t, dir, env(t, ""), "run", "--case", "two")
	wantCode(t, r, 0)
	res := readResults(t, dir)
	cellOf(t, res, "two", claudeT)
	if len(res.Cases) != 1 {
		t.Errorf("cases = %d, want 1", len(res.Cases))
	}
	noContainers(t)
}

// AC-RUN-12: an unknown --case exits 2 naming the flag and the id, and no container starts.
func TestCaseFlagUnknown(t *testing.T) {
	dir := newSuite(t, header+oneCase)
	r := touchstone(t, dir, env(t, ""), "run", "--case", "nope")
	wantCode(t, r, 2)
	contains(t, r.stderr, "--case", "stderr")
	contains(t, r.stderr, "nope", "stderr")
	if _, err := os.Stat(filepath.Join(dir, ".touchstone")); err == nil {
		t.Error("results folder written")
	}
	noContainers(t)
}

// AC-RUN-13: an empty --case exits 2 naming the flag, and no container starts.
func TestCaseFlagEmpty(t *testing.T) {
	dir := newSuite(t, header+oneCase)
	r := touchstone(t, dir, env(t, ""), "run", "--case", "")
	wantCode(t, r, 2)
	contains(t, r.stderr, "--case", "stderr")
	if _, err := os.Stat(filepath.Join(dir, ".touchstone")); err == nil {
		t.Error("results folder written")
	}
	noContainers(t)
}

// AC-RUN-14: --target codex:stub-model runs every case only on that target, and needs no
// key or login for the suite's other targets.
func TestTargetFlag(t *testing.T) {
	dir := newSuite(t, header+`targets: [`+claudeT+`, `+codexT+`]
runs: 1
cases:
  - id: one
    prompt: say hi
    checks:
      - skill_not_loaded: csv-tools
  - id: two
    prompt: say hi
    checks:
      - skill_not_loaded: csv-tools
`)
	e := env(t, "")
	delete(e, "ANTHROPIC_API_KEY")
	r := touchstone(t, dir, e, "run", "--target", codexT)
	wantCode(t, r, 0)
	res := readResults(t, dir)
	if len(res.Cases) != 2 {
		t.Errorf("cases = %d, want 2", len(res.Cases))
	}
	for _, c := range res.Cases {
		if len(c.Targets) != 1 || c.Targets[0].Target != codexT {
			t.Errorf("case %s ran on %+v, want only %s", c.ID, c.Targets, codexT)
		}
	}
	noContainers(t)
}

// AC-RUN-15: a --target the suite does not list exits 2 naming the flag and the value, and
// no container starts.
func TestTargetFlagUnknown(t *testing.T) {
	dir := newSuite(t, header+oneCase)
	r := touchstone(t, dir, env(t, ""), "run", "--target", "claude-code:other")
	wantCode(t, r, 2)
	contains(t, r.stderr, "--target", "stderr")
	contains(t, r.stderr, "claude-code:other", "stderr")
	if _, err := os.Stat(filepath.Join(dir, ".touchstone")); err == nil {
		t.Error("results folder written")
	}
	noContainers(t)
}

// AC-RUN-16: an empty --target exits 2 naming the flag, and no container starts.
func TestTargetFlagEmpty(t *testing.T) {
	dir := newSuite(t, header+oneCase)
	r := touchstone(t, dir, env(t, ""), "run", "--target", "")
	wantCode(t, r, 2)
	contains(t, r.stderr, "--target", "stderr")
	if _, err := os.Stat(filepath.Join(dir, ".touchstone")); err == nil {
		t.Error("results folder written")
	}
	noContainers(t)
}
