//go:build e2e

package e2e

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"touchstone/internal/report"
)

// transcriptOf reads one run's transcript.jsonl as events.
func transcriptOf(t *testing.T, dir, caseID, target string) []map[string]any {
	t.Helper()
	var events []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(readFile(t, filepath.Join(runDir(t, dir, caseID, target, 1), "transcript.jsonl"))), "\n") {
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatal(err)
		}
		events = append(events, ev)
	}
	return events
}

// messages lists the transcript's messages as "role: text".
func messages(events []map[string]any) []string {
	var out []string
	for _, ev := range events {
		if ev["type"] == "message" {
			out = append(out, ev["role"].(string)+": "+ev["text"].(string))
		}
	}
	return out
}

// userReply returns the reply record of the first user message after the prompt.
func userReply(events []map[string]any) (map[string]any, bool) {
	first := true
	for _, ev := range events {
		if ev["type"] == "message" && ev["role"] == "user" {
			if first {
				first = false
				continue
			}
			r, ok := ev["reply"].(map[string]any)
			return r, ok
		}
	}
	return nil, false
}

// askResult returns the tool_result that follows the AskUserQuestion call.
func askResult(t *testing.T, events []map[string]any) map[string]any {
	t.Helper()
	asked := false
	for _, ev := range events {
		if ev["type"] == "tool_call" && ev["tool"] == "AskUserQuestion" {
			asked = true
		}
		if ev["type"] == "tool_result" && asked {
			return ev
		}
	}
	t.Fatalf("no AskUserQuestion result in %v", events)
	return nil
}

// AC-SUITE-13: a reply that is missing, empty, or ambiguous in its fields fails validation.
func TestBadReplies(t *testing.T) {
	dir := newSuite(t, header+`targets: [claude-code:stub-model]
cases:
  - id: one
    prompt: say hi
    replies:
      - answer: x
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
    checks:
      - skill_not_loaded: csv-tools
`)
	r := touchstone(t, dir, env(t, ""), "validate")
	wantCode(t, r, 2)
	contains(t, r.stderr, `touchstone.yaml:11: reply is missing required field "question"`, "stderr")
	contains(t, r.stderr, `touchstone.yaml:12: reply may have only one of "answer" and "stop"`, "stderr")
	contains(t, r.stderr, `touchstone.yaml:15: reply needs "answer" or "stop: true"`, "stderr")
	contains(t, r.stderr, `touchstone.yaml:17: stop must be true`, "stderr")
	contains(t, r.stderr, `touchstone.yaml:20: unknown field "then"`, "stderr")
	assertNothingStarted(t, dir, r)
}

// AC-SUITE-15: a case with replies and no stop reply fails validation.
func TestRepliesNeedStop(t *testing.T) {
	dir := newSuite(t, header+`targets: [claude-code:stub-model]
cases:
  - id: one
    prompt: say hi
    replies:
      - question: which color
        answer: blue
    checks:
      - skill_not_loaded: csv-tools
`)
	r := touchstone(t, dir, env(t, ""), "validate")
	wantCode(t, r, 2)
	contains(t, r.stderr, `touchstone.yaml:11: case "one" has replies but none with "stop: true"`, "stderr")
	assertNothingStarted(t, dir, r)
}

// AC-SUITE-14: replies without OPENROUTER_API_KEY exit 2 before any container starts.
func TestRepliesNeedKey(t *testing.T) {
	dir := newSuite(t, header+`targets: [claude-code:stub-model]
cases:
  - id: one
    prompt: say hi
    replies:
      - question: done
        stop: true
    checks:
      - skill_not_loaded: csv-tools
`)
	e := env(t, "")
	delete(e, "OPENROUTER_API_KEY")
	r := touchstone(t, dir, e, "run")
	wantCode(t, r, 2)
	contains(t, r.stderr, "OPENROUTER_API_KEY", "stderr")
	assertNothingStarted(t, dir, r)
}

// AC-AGENT-10, AC-AGENT-11, AC-AGENT-17: on each agent, the reply JEV picks is sent as the
// next user message and recorded with its description and probability. A stop reply, or
// "none of these", ends the run; a reply that was not picked is never sent. A case without
// replies runs as before and makes no JEV call.
func TestRepliesAtEndOfTurn(t *testing.T) {
	dir := newSuite(t, header+`targets: [`+claudeT+`, `+openT+`, `+codexT+`]
runs: 1
cases:
  - id: stopped
    prompt: say Which color?
    replies:
      - question: color
        answer: say Done. Want anything else?
      - question: size
        answer: say Not sent.
      - question: anything else
        stop: true
    checks:
      - skill_not_loaded: csv-tools
  - id: none
    prompt: say Which color?
    replies:
      - question: color
        answer: say You chose blue.
      - question: anything else
        stop: true
    checks:
      - skill_not_loaded: csv-tools
  - id: single
    prompt: say Which color?
    checks:
      - skill_not_loaded: csv-tools
`)
	fj := newFakeJudge(t)
	r := touchstone(t, dir, env(t, fj.srv.URL), "run")
	wantCode(t, r, 0)
	res := readResults(t, dir)
	for _, target := range []string{claudeT, openT, codexT} {
		for caseID, want := range map[string][]string{
			"stopped": {"user: say Which color?", "assistant: Which color?", "user: say Done. Want anything else?", "assistant: Done. Want anything else?"},
			"none":    {"user: say Which color?", "assistant: Which color?", "user: say You chose blue.", "assistant: You chose blue."},
			"single":  {"user: say Which color?", "assistant: Which color?"},
		} {
			if c := cellOf(t, res, caseID, target); !c.Passed || c.Results[0].Status != report.Pass {
				t.Errorf("%s %s did not pass: %+v", target, caseID, c.Results[0])
			}
			events := transcriptOf(t, dir, caseID, target)
			if got := messages(events); strings.Join(got, "|") != strings.Join(want, "|") {
				t.Errorf("%s %s: messages = %q, want %q", target, caseID, got, want)
			}
			if caseID == "single" {
				continue
			}
			reply, _ := userReply(events)
			if reply["question"] != "color" || reply["p"] != 0.9 {
				t.Errorf("%s %s: reply = %v", target, caseID, reply)
			}
		}
		// AC-AGENT-11: how the agent was started.
		log := readFile(t, filepath.Join(runDir(t, dir, "stopped", target, 1), "agent.log"))
		single := readFile(t, filepath.Join(runDir(t, dir, "single", target, 1), "agent.log"))
		if target == claudeT {
			contains(t, log, "--input-format", "agent.log with replies")
			contains(t, log, "--permission-prompt-tool", "agent.log with replies")
			if strings.Contains(single, "--input-format") {
				t.Error("a case without replies starts claude with --input-format")
			}
		}
	}
	// Per target: stopped makes 2 picks, none makes 2, single makes none.
	if n := len(fj.choiceRequests()); n != 12 {
		t.Errorf("JEV choice calls = %d, want 12", n)
	}
	noContainers(t)
}

// AC-AGENT-12, AC-AGENT-13, AC-AGENT-14: Claude Code's AskUserQuestion is always answered.
// The picked reply's answer is the option with that label; else JEV chooses among the
// labels. With no reply picked (or a stop reply), the "(Recommended)" option, or the first.
func TestRepliesAnswerAskTool(t *testing.T) {
	dir := newSuite(t, header+`targets: [`+claudeT+`]
runs: 1
cases:
  - id: label
    prompt: |
      ask Red or blue?|Red,Blue
      say Thanks.
    replies:
      - question: red or blue
        answer: blue
      - question: thanks
        stop: true
    checks:
      - skill_not_loaded: csv-tools
  - id: mapped
    prompt: |
      ask Which store?|SQLite,Plain files
      say Thanks.
    replies:
      - question: store
        answer: Whatever you recommend, pick=2
      - question: thanks
        stop: true
    checks:
      - skill_not_loaded: csv-tools
  - id: recommended
    prompt: |
      ask Which db?|SQLite,Plain files (Recommended)
      say Thanks.
    replies:
      - question: an unrelated topic
        answer: x
      - question: thanks
        stop: true
    checks:
      - skill_not_loaded: csv-tools
  - id: first
    prompt: |
      ask Which db?|SQLite,Plain files
      say Thanks.
    replies:
      - question: db
        stop: true
    checks:
      - skill_not_loaded: csv-tools
`)
	fj := newFakeJudge(t)
	r := touchstone(t, dir, env(t, fj.srv.URL), "run")
	wantCode(t, r, 0)
	for caseID, want := range map[string]string{
		"label":       `"Red or blue?"="Blue"`,
		"mapped":      `"Which store?"="Plain files"`,
		"recommended": `"Which db?"="Plain files (Recommended)"`,
		"first":       `"Which db?"="SQLite"`,
	} {
		res := askResult(t, transcriptOf(t, dir, caseID, claudeT))
		contains(t, res["output"].(string), want, caseID+" tool result")
		if res["is_error"].(bool) {
			t.Errorf("%s: the answered call is an error", caseID)
		}
		got := messages(transcriptOf(t, dir, caseID, claudeT))
		if last := got[len(got)-1]; last != "assistant: Thanks." {
			t.Errorf("%s: the run did not go on after the answer: %q", caseID, got)
		}
	}
	if reply := askResult(t, transcriptOf(t, dir, "label", claudeT))["reply"].(map[string]any); reply["question"] != "red or blue" || reply["p"].(float64) != 0.9 {
		t.Errorf("label: reply = %v", reply)
	}
	if reply := askResult(t, transcriptOf(t, dir, "recommended", claudeT))["reply"].(map[string]any); reply["question"] != nil || reply["p"] != nil {
		t.Errorf("recommended: reply = %v, want a default", reply)
	}
	// Choice calls: label 2 (ask + thanks), mapped 3 (ask, options, thanks), recommended 2, first 2.
	if n := len(fj.choiceRequests()); n != 9 {
		t.Errorf("JEV choice calls = %d, want 9", n)
	}
	noContainers(t)
}

// AC-AGENT-15: one reply answers several questions of a run, and the run ends after the
// 20th reply.
func TestRepliesReusedUpToACap(t *testing.T) {
	dir := newSuite(t, header+`targets: [`+claudeT+`]
runs: 1
cases:
  - id: loop
    prompt: say Which color?
    replies:
      - question: color
        answer: say Which color?
      - question: anything else
        stop: true
    checks:
      - skill_not_loaded: csv-tools
`)
	fj := newFakeJudge(t)
	r := touchstone(t, dir, env(t, fj.srv.URL), "run")
	wantCode(t, r, 0)
	users := 0
	for _, m := range messages(transcriptOf(t, dir, "loop", claudeT)) {
		if strings.HasPrefix(m, "user:") {
			users++
		}
	}
	if users != 21 { // the prompt and 20 replies
		t.Errorf("user messages = %d, want 21", users)
	}
	noContainers(t)
}

// AC-AGENT-16: a failing JEV call that picks a reply, 3 times in a row, gives status error.
func TestRepliesJudgeFails(t *testing.T) {
	dir := newSuite(t, header+`targets: [`+claudeT+`]
runs: 1
cases:
  - id: down
    prompt: say FAILJUDGE
    replies:
      - question: color
        answer: blue
      - question: done
        stop: true
    checks:
      - skill_not_loaded: csv-tools
`)
	fj := newFakeJudge(t)
	r := touchstone(t, dir, env(t, fj.srv.URL), "run")
	wantCode(t, r, 2)
	c := cellOf(t, readResults(t, dir), "down", claudeT)
	if res := c.Results[0]; res.Status != report.Error || !strings.Contains(res.Reason, "picking a reply") {
		t.Errorf("result = %+v", res)
	}
	noContainers(t)
}
