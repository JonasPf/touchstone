package eval

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"touchstone/internal/agent"
	"touchstone/internal/docker"
	"touchstone/internal/judge"
	"touchstone/internal/report"
	"touchstone/internal/suite"
	"touchstone/internal/transcript"
)

// CommandTimeout limits each command check.
const CommandTimeout = 60 * time.Second

// stderrLines is how many lines of agent stderr an error reason keeps.
const stderrLines = 20

// The workspace baseline lives outside the workspace, so the agent sees no extra repo.
const gitEnv = "export GIT_DIR=/tmp/.touchstone-git GIT_WORK_TREE=" + docker.Workspace + "; cd " + docker.Workspace + " && "

const baselineScript = gitEnv + "git init -q && git add -A && " +
	"git -c user.name=touchstone -c user.email=touchstone@localhost commit -q --allow-empty --no-verify -m baseline"

const diffScript = gitEnv + "git add -A && git diff --cached --no-color --no-ext-diff HEAD"

// runOne runs one job in its own container. finished is false when the eval was interrupted.
func (e *evaluation) runOne(ctx context.Context, j job) (r report.RunResult, finished bool) {
	start := time.Now()
	r = report.RunResult{N: j.n, Checks: []report.CheckResult{}}
	a := agent.Get(j.t.Agent)
	var events []transcript.Event
	var stdout, stderr, log bytes.Buffer
	var diff string
	defer func() {
		r.DurationMS = time.Since(start).Milliseconds()
		if !finished {
			return
		}
		dir := filepath.Join(e.dir, "runs", j.c.ID, strings.NewReplacer(":", "_", "/", "_").Replace(j.t.String()), fmt.Sprint(j.n))
		e.write(filepath.Join(dir, "transcript.jsonl"), transcript.JSONL(events))
		e.write(filepath.Join(dir, "agent.log"), log.Bytes())
		e.write(filepath.Join(dir, "diff.patch"), []byte(diff))
	}()
	setError := func(reason string) (report.RunResult, bool) {
		r.Status, r.Reason = report.Error, e.red.String(reason)
		return r, true
	}

	id, err := e.dc.Start(ctx, e.images[a.Name], e.env[a.Name], e.id)
	if ctx.Err() != nil {
		return r, false
	}
	if err != nil {
		return setError("starting container: " + err.Error())
	}
	removed := false
	remove := func() {
		if !removed {
			removed = true
			_ = e.dc.Remove(id)
		}
	}
	defer remove()

	// Copy files in and record the workspace baseline.
	if err := e.setup(ctx, id, a, j.c); err != nil {
		if ctx.Err() != nil {
			return r, false
		}
		return setError(err.Error())
	}

	// Run the agent.
	actx, cancel := context.WithTimeout(ctx, e.s.Timeout)
	cmd := a.Command(j.t.Model, j.c.Prompt, e.s, len(j.c.Replies) > 0)
	var code int
	if len(j.c.Replies) > 0 {
		code, err = e.converse(actx, id, a, j.c, cmd, &stdout, &stderr, &log)
	} else {
		code, err = e.dc.Exec(actx, id, cmd, nil, multi(&stdout, &log), multi(&stderr, &log))
	}
	timedOut := errors.Is(actx.Err(), context.DeadlineExceeded) && ctx.Err() == nil
	cancel()
	if ctx.Err() != nil {
		return r, false
	}
	if timedOut {
		e.killAll(id)
	}
	events, agentErr := a.Transcript(j.c.Prompt, stdout.Bytes(), e.s)
	r.Transcript = events
	r.InputTokens, r.OutputTokens = transcript.Tokens(events)
	var diffErr error
	diff, diffErr = e.diff(ctx, id)
	r.Diff = diff
	switch {
	case ctx.Err() != nil:
		return r, false
	case timedOut:
		r.Status, r.Reason = report.Fail, "timeout"
		return r, true
	case err != nil:
		return setError("running agent: " + err.Error())
	case code != 0:
		return setError(exitReason(code, stderr.String(), agentErr))
	case agentErr != "":
		return setError("agent reported an error: " + agentErr)
	case diffErr != nil:
		return setError("workspace diff: " + diffErr.Error())
	}

	// Checks: command checks in the container, then the rest on the host.
	checks := make([]report.CheckResult, len(j.c.Checks))
	for i, c := range j.c.Checks {
		checks[i] = report.CheckResult{Type: c.Type, Value: e.red.String(c.Shown())}
		if c.Type != suite.CheckCommand {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, CommandTimeout)
		code, err := e.dc.Exec(cctx, id, []string{"sh", "-c", c.Value}, nil, nil, nil)
		checkTimedOut := errors.Is(cctx.Err(), context.DeadlineExceeded) && ctx.Err() == nil
		cancel()
		switch {
		case ctx.Err() != nil:
			return r, false
		case checkTimedOut:
			e.killAll(id)
		case err != nil:
			return setError("command check: " + err.Error())
		default:
			checks[i].ExitCode = &code
			checks[i].Passed = code == 0
		}
	}
	remove()

	state := judge.State{Prompt: e.red.String(j.c.Prompt), FinalMessage: e.red.String(transcript.FinalMessage(events)),
		WorkspaceDiff: e.red.String(diff)}
	for i, c := range j.c.Checks {
		switch c.Type {
		case suite.CheckSkillLoaded, suite.CheckSkillNotLoaded:
			checks[i].Passed = transcript.SkillLoaded(events, c.Value) == (c.Type == suite.CheckSkillLoaded)
		case suite.CheckMCPCalled, suite.CheckMCPNotCalled:
			server, tool, _ := strings.Cut(c.Value, ".")
			checks[i].Passed = transcript.MCPCalled(events, server, tool, c.Input) == (c.Type == suite.CheckMCPCalled)
		case suite.CheckRubric:
			p, err := e.judge.Grade(ctx, state, c.Value)
			if ctx.Err() != nil {
				return r, false
			}
			if err != nil {
				return setError("judge: " + err.Error())
			}
			checks[i].PPass = &p
			checks[i].Passed = p >= 0.5
		}
	}
	r.Checks = checks
	r.Status = report.Pass
	for _, c := range checks {
		if !c.Passed {
			r.Status, r.Reason = report.Fail, c.Type+": "+c.Value
			break
		}
	}
	return r, true
}

// setup copies the workspace, skills, config, and login file in, and records the baseline.
func (e *evaluation) setup(ctx context.Context, id string, a *agent.Agent, c suite.Case) error {
	steps := []struct {
		what  string
		cmd   []string
		stdin []byte
	}{
		{"copying the workspace", []string{"tar", "-x", "-f", "-", "-C", docker.Workspace}, e.work[c.ID]},
		{"installing skills and MCP config", []string{"tar", "-x", "-f", "-", "-C", docker.Home}, e.home[a.Name]},
		{"importing the login", a.ImportCommand(), e.logins[a.Name]},
		{"recording the workspace baseline", []string{"sh", "-c", baselineScript}, nil},
	}
	for _, st := range steps {
		if st.cmd == nil || st.cmd[0] != "sh" && st.stdin == nil {
			continue // nothing to copy or import
		}
		var out bytes.Buffer
		var in io.Reader
		if st.stdin != nil {
			in = bytes.NewReader(st.stdin)
		}
		code, err := e.dc.Exec(ctx, id, st.cmd, in, &out, &out)
		if err == nil && code != 0 {
			err = fmt.Errorf("exit %d: %s", code, strings.TrimSpace(out.String()))
		}
		if err != nil {
			return fmt.Errorf("%s: %w", st.what, err)
		}
	}
	return nil
}

// diff returns the workspace changes since the baseline, including new files.
func (e *evaluation) diff(ctx context.Context, id string) (string, error) {
	var out, errOut bytes.Buffer
	code, err := e.dc.Exec(ctx, id, []string{"sh", "-c", diffScript}, nil, &out, &errOut)
	if err == nil && code != 0 {
		err = fmt.Errorf("exit %d: %s", code, strings.TrimSpace(errOut.String()))
	}
	return out.String(), err
}

// killAll stops every process of the run user except the container's init.
func (e *evaluation) killAll(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, _ = e.dc.Exec(ctx, id, []string{"kill", "-9", "-1"}, nil, nil, nil)
}

// exitReason describes a failed agent: the error it reported, or else its last stderr
// line, then the last lines of its stderr.
func exitReason(code int, stderr, agentErr string) string {
	var lines []string
	for l := range strings.SplitSeq(strings.TrimRight(stderr, "\n"), "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > stderrLines {
		lines = lines[len(lines)-stderrLines:]
	}
	summary := agentErr
	if summary == "" && len(lines) > 0 {
		summary = lines[len(lines)-1]
	}
	if summary == "" {
		summary = "no error output"
	}
	reason := fmt.Sprintf("agent exited %d: %s", code, summary)
	if len(lines) > 0 {
		reason += "\n" + strings.Join(lines, "\n")
	}
	return reason
}

type multiWriter []*bytes.Buffer

func (m multiWriter) Write(p []byte) (int, error) {
	for _, b := range m {
		b.Write(p)
	}
	return len(p), nil
}

func multi(bufs ...*bytes.Buffer) multiWriter { return bufs }
