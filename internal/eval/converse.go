package eval

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"sync"

	"touchstone/internal/agent"
	"touchstone/internal/suite"
)

// MaxReplies is how many replies a run sends before it ends.
const MaxReplies = 20

// noneOfThese is the option JEV picks when no reply describes the question.
const noneOfThese = "none of these"

// converse runs the agent as a conversation: it reads the agent's output as it comes and
// answers the agent's questions with the case's replies, which JEV picks (see agent.Dialog).
// stdout and log get the agent's output plus a line for each reply sent. It returns when the
// agent exits, which it does once no reply answers it, or with the error of a failed pick.
func (e *evaluation) converse(ctx context.Context, id string, a *agent.Agent, c suite.Case, cmd []string,
	stdout, stderr, log *bytes.Buffer) (int, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	d := a.NewDialog()
	toAgent := make(chan []byte, 64) // written to the agent's stdin in order
	pr, pw := io.Pipe()
	go func() {
		for b := range toAgent {
			if _, err := pw.Write(b); err != nil {
				break
			}
		}
		_ = pw.Close()
	}()
	var closeOnce sync.Once
	endInput := func() { closeOnce.Do(func() { close(toAgent) }) }
	defer endInput()
	defer pr.Close()
	send := func(b []byte) {
		if len(b) > 0 {
			toAgent <- b
		}
	}

	both := multi(stdout, log)
	sent := 0
	var pickErr error
	fail := func(err error) {
		pickErr = err
		endInput()
		cancel()
	}
	// pick returns the reply JEV picks for state and its probability, or nil for none.
	pick := func(state string) (*suite.Reply, float64, error) {
		options := make([]string, 0, len(c.Replies)+1)
		for _, r := range c.Replies {
			options = append(options, r.Question)
		}
		options = append(options, noneOfThese)
		i, p, err := e.judge.Pick(ctx, e.red.String(state), "Which description fits what the agent asked or said?", options)
		if err != nil || i == len(c.Replies) {
			return nil, 0, err
		}
		return &c.Replies[i], p, nil
	}
	record := func(text string, r *suite.Reply, p float64, ask bool) {
		sentReply := agent.Sent{Text: text, Ask: ask}
		if r != nil {
			sentReply.Question, sentReply.P = &r.Question, &p
		}
		_, _ = both.Write(agent.ReplyLine(sentReply))
		sent++
	}
	onLine := func(line []byte) {
		sig := d.Read(line)
		send(sig.Write)
		switch {
		case sig.Ask != nil:
			if sent >= MaxReplies {
				endInput()
				return
			}
			answers := make([]string, len(sig.Ask.Questions))
			var first *suite.Reply
			var firstP float64
			for i, q := range sig.Ask.Questions {
				r, p, err := pick(strings.Join(append([]string{q.Text}, q.Options...), "\n"))
				if err != nil {
					fail(err)
					return
				}
				if r != nil && r.Stop {
					r = nil // a tool call can't end the run
				}
				if i == 0 {
					first, firstP = r, p
				}
				if answers[i], err = e.chooseOption(ctx, q, r); err != nil {
					fail(err)
					return
				}
			}
			record(strings.Join(answers, "; "), first, firstP, true)
			send(sig.Ask.Answer(answers))
		case sig.TurnEnd:
			if sig.Failed || sig.Text == "" || sent >= MaxReplies {
				endInput()
				return
			}
			r, p, err := pick(sig.Text)
			if err != nil {
				fail(err)
				return
			}
			if r == nil || r.Stop {
				endInput()
				return
			}
			record(r.Answer, r, p, false)
			send(d.Reply(r.Answer))
		}
	}

	send(d.Start(c.Prompt))
	out := &lineWriter{w: both, onLine: onLine}
	code, err := e.dc.Exec(ctx, id, cmd, pr, out, multi(stderr, log))
	_, _ = both.Write(out.buf) // a last line without its newline
	if pickErr != nil {
		return code, fmt.Errorf("picking a reply: %w", pickErr)
	}
	return code, err
}

// chooseOption returns the option of q that reply r's answer means: the option with that
// label, else the one JEV picks for it. Without a reply it is the default option.
func (e *evaluation) chooseOption(ctx context.Context, q agent.Question, r *suite.Reply) (string, error) {
	if r == nil {
		return q.Default(), nil
	}
	if label, ok := q.Label(r.Answer); ok {
		return label, nil
	}
	i, _, err := e.judge.Pick(ctx, e.red.String(q.Text), "Which option does this answer choose? Answer: "+r.Answer, q.Options)
	if err != nil {
		return "", err
	}
	return q.Options[i], nil
}

// lineWriter passes complete lines to w, then to onLine. A partial line waits for its end.
type lineWriter struct {
	w      io.Writer
	onLine func(line []byte)
	buf    []byte
}

func (l *lineWriter) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		line := l.buf[:i+1]
		_, _ = l.w.Write(line)
		l.onLine(bytes.TrimSpace(line))
		l.buf = l.buf[i+1:]
	}
}
