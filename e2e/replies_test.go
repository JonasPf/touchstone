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

// AC-SUITE-13: a reply without say, with an unknown field, or with a bad when fails validation.
func TestBadReplies(t *testing.T) {
	dir := newSuite(t, header+`targets: [claude-code:stub-model]
cases:
  - id: one
    prompt: say hi
    replies:
      - when: "("
        say: x
      - when: color
      - say: x
        then: y
    checks:
      - skill_not_loaded: csv-tools
`)
	r := touchstone(t, dir, env(t, ""), "validate")
	wantCode(t, r, 2)
	contains(t, r.stderr, "touchstone.yaml:11: when", "stderr")
	contains(t, r.stderr, `touchstone.yaml:13: reply is missing required field "say"`, "stderr")
	contains(t, r.stderr, `touchstone.yaml:15: unknown field "then"`, "stderr")
}

// AC-AGENT-10, AC-AGENT-11: on each agent, a reply that matches the question is sent as the
// next user message and shows in the transcript; a message no unused reply matches ends the
// run; unused replies are never sent. A case without replies runs as before.
func TestRepliesAtEndOfTurn(t *testing.T) {
	dir := newSuite(t, header+`targets: [`+claudeT+`, `+openT+`]
runs: 1
cases:
  - id: talk
    prompt: say Which color?
    replies:
      - when: COLOR
        say: say You chose blue.
      - when: never
        say: say Not sent.
    checks:
      - skill_not_loaded: csv-tools
  - id: single
    prompt: say Which color?
    checks:
      - skill_not_loaded: csv-tools
`)
	r := touchstone(t, dir, env(t, ""), "run")
	wantCode(t, r, 0)
	res := readResults(t, dir)
	for _, target := range []string{claudeT, openT} {
		if c := cellOf(t, res, "talk", target); !c.Passed || c.Results[0].Status != report.Pass {
			t.Errorf("%s: talk did not pass: %+v", target, c.Results[0])
		}
		got := messages(transcriptOf(t, dir, "talk", target))
		want := []string{"user: say Which color?", "assistant: Which color?", "user: say You chose blue.", "assistant: You chose blue."}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%s: messages = %q, want %q", target, got, want)
		}
		if n := len(messages(transcriptOf(t, dir, "single", target))); n != 2 {
			t.Errorf("%s: a case without replies has %d messages, want 2", target, n)
		}
		// AC-AGENT-11 (and AC-AGENT-12's start): how the agent was started.
		log := readFile(t, filepath.Join(runDir(t, dir, "talk", target, 1), "agent.log"))
		single := readFile(t, filepath.Join(runDir(t, dir, "single", target, 1), "agent.log"))
		if target == claudeT {
			contains(t, log, "--input-format", "agent.log with replies")
			contains(t, log, "--permission-prompt-tool", "agent.log with replies")
			if strings.Contains(single, "--input-format") {
				t.Error("a case without replies starts claude with --input-format")
			}
		}
	}
	noContainers(t)
}

// AC-AGENT-12, AC-AGENT-13: Claude Code's AskUserQuestion is answered from the replies: a
// reply matching an option label picks that option, and a call no reply matches is denied
// while the run goes on.
func TestRepliesAnswerAskTool(t *testing.T) {
	dir := newSuite(t, header+`targets: [`+claudeT+`]
runs: 1
cases:
  - id: answered
    prompt: |
      ask Red or blue?|Red,Blue
      say Thanks.
    replies:
      - when: red or blue
        say: blue
    checks:
      - skill_not_loaded: csv-tools
  - id: denied
    prompt: |
      ask Red or blue?|Red,Blue
      say Thanks anyway.
    replies:
      - when: something else
        say: blue
    checks:
      - skill_not_loaded: csv-tools
`)
	r := touchstone(t, dir, env(t, ""), "run")
	wantCode(t, r, 0)
	result := func(caseID string) (output string, isError bool) {
		events := transcriptOf(t, dir, caseID, claudeT)
		var asked bool
		for _, ev := range events {
			if ev["type"] == "tool_call" && ev["tool"] == "AskUserQuestion" {
				asked = true
			}
			if ev["type"] == "tool_result" && asked {
				return ev["output"].(string), ev["is_error"].(bool)
			}
		}
		t.Fatalf("%s: no AskUserQuestion result in %v", caseID, events)
		return
	}
	out, isErr := result("answered")
	contains(t, out, `"Red or blue?"="Blue"`, "answered tool result")
	if isErr {
		t.Error("the answered call is an error")
	}
	out, isErr = result("denied")
	contains(t, out, "No answer is available.", "denied tool result")
	if !isErr {
		t.Error("the denied call is not an error")
	}
	got := messages(transcriptOf(t, dir, "denied", claudeT))
	if last := got[len(got)-1]; last != "assistant: Thanks anyway." {
		t.Errorf("the run did not go on after the denial: %q", got)
	}
}
