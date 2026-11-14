package agent

import (
	"bytes"
	"encoding/json"
	"strings"

	"touchstone/internal/suite"
	"touchstone/internal/transcript"
)

// A run whose case has replies is a conversation: touchstone keeps the agent process open
// and answers it from the host. A Dialog is the agent side of that conversation.
type Dialog interface {
	// Start returns what to write to the agent's stdin first, or nil.
	Start(prompt string) []byte
	// Read inspects one JSON line of the agent's stdout.
	Read(line []byte) Signal
	// Reply returns what to write to stdin to send text as the next user message.
	Reply(text string) []byte
}

// Signal is what one line of agent output means for the conversation.
type Signal struct {
	Write   []byte // to write to stdin at once, e.g. a permission approval
	TurnEnd bool   // the agent finished a turn
	Text    string // with TurnEnd: the agent's last message
	Failed  bool   // with TurnEnd: the agent reported an error, so the conversation ends
	Ask     *Ask   // the agent asks the user through its ask tool
}

// Ask is a call to the agent's ask tool, which waits for the answers.
type Ask struct {
	Questions []Question
	// Answer returns what to write to stdin to answer every question, in order.
	Answer func(answers []string) []byte
	// Deny returns what to write to stdin to refuse the call.
	Deny func() []byte
}

// Question is one question of an ask tool call.
type Question struct {
	Text    string
	Options []string // the option labels
}

// Prompt is the text a reply is matched against: the question and its option labels.
func (q Question) Prompt() string { return strings.Join(append([]string{q.Text}, q.Options...), "\n") }

// Pick returns the answer for a reply: the option whose label equals say, ignoring case,
// or else say as free text.
func (q Question) Pick(say string) string {
	for _, o := range q.Options {
		if strings.EqualFold(strings.TrimSpace(say), strings.TrimSpace(o)) {
			return o
		}
	}
	return say
}

// NewDialog returns a conversation with the agent.
func (a *Agent) NewDialog() Dialog { return a.dialog() }

// replyEvent is the line touchstone adds to the agent's output where it sent a reply, so
// the transcript shows the reply in place.
const replyEvent = "touchstone_reply"

// ReplyLine returns the output line that records a reply.
func ReplyLine(text string) []byte {
	line, _ := json.Marshal(map[string]string{"type": replyEvent, "text": text})
	return append(line, '\n')
}

// splitReplies cuts the agent's output at the reply lines: it returns the parts before,
// between, and after them, and the replies.
func splitReplies(out []byte) (parts [][]byte, replies []string) {
	var cur bytes.Buffer
	for line := range bytes.SplitSeq(out, []byte("\n")) {
		var ev struct{ Type, Text string }
		if bytes.HasPrefix(bytes.TrimSpace(line), []byte("{")) && json.Unmarshal(line, &ev) == nil && ev.Type == replyEvent {
			parts = append(parts, cur.Bytes())
			cur = bytes.Buffer{}
			replies = append(replies, ev.Text)
			continue
		}
		cur.Write(line)
		cur.WriteByte('\n')
	}
	return append(parts, cur.Bytes()), replies
}

// Transcript converts the agent's stdout into the common transcript, starting with the
// prompt as the user message. Replies the host sent are user messages in place. agentErr
// is set when the agent reported a failure.
func (a *Agent) Transcript(prompt string, stdout []byte, s *suite.Suite) (events []transcript.Event, agentErr string) {
	events = []transcript.Event{{Type: transcript.Message, Role: "user", Text: prompt}}
	parts, replies := splitReplies(stdout)
	for i, part := range parts {
		if i > 0 {
			events = append(events, transcript.Event{Type: transcript.Message, Role: "user", Text: replies[i-1]})
		}
		evs, err := a.parse(part, mapper{s: s})
		events = append(events, evs...)
		if agentErr == "" {
			agentErr = err
		}
	}
	return events, agentErr
}
