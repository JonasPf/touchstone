package eval

import (
	"bytes"
	"context"
	"io"
	"slices"
	"sync"

	"touchstone/internal/agent"
	"touchstone/internal/suite"
)

// converse runs the agent as a conversation: it reads the agent's output as it comes and
// answers the agent's questions from the case's replies (see agent.Dialog). stdout and
// log get the agent's output plus a line for each reply sent. It returns when the agent
// exits, which it does once no reply answers it.
func (e *evaluation) converse(ctx context.Context, id string, a *agent.Agent, c suite.Case, cmd []string,
	stdout, stderr, log *bytes.Buffer) (int, error) {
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

	used := make([]bool, len(c.Replies))
	both := multi(stdout, log)
	onLine := func(line []byte) {
		sig := d.Read(line)
		send(sig.Write)
		switch {
		case sig.Ask != nil:
			// Answer every question, or none: a half-answered call is denied.
			tentative := slices.Clone(used)
			answers := make([]string, len(sig.Ask.Questions))
			for i, q := range sig.Ask.Questions {
				n := nextReply(c.Replies, tentative, q.Prompt())
				if n < 0 {
					send(sig.Ask.Deny())
					return
				}
				tentative[n] = true
				answers[i] = q.Pick(c.Replies[n].Say)
			}
			copy(used, tentative)
			send(sig.Ask.Answer(answers))
		case sig.TurnEnd:
			n := nextReply(c.Replies, used, sig.Text)
			if sig.Failed || n < 0 {
				endInput()
				return
			}
			used[n] = true
			_, _ = both.Write(agent.ReplyLine(c.Replies[n].Say))
			send(d.Reply(c.Replies[n].Say))
		}
	}

	send(d.Start(c.Prompt))
	out := &lineWriter{w: both, onLine: onLine}
	code, err := e.dc.Exec(ctx, id, cmd, pr, out, multi(stderr, log))
	_, _ = both.Write(out.buf) // a last line without its newline
	return code, err
}

// nextReply returns the index of the first reply not used yet that answers question, or -1.
func nextReply(replies []suite.Reply, used []bool, question string) int {
	for i, r := range replies {
		if !used[i] && r.Matches(question) {
			return i
		}
	}
	return -1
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
