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
}

// Question is one question of an ask tool call.
type Question struct {
	Text    string
	Options []string // the option labels
}

// Label returns the option whose label equals answer, ignoring case.
func (q Question) Label(answer string) (string, bool) {
	for _, o := range q.Options {
		if strings.EqualFold(strings.TrimSpace(answer), strings.TrimSpace(o)) {
			return o, true
		}
	}
	return "", false
}

// Default returns the option whose label ends in "(Recommended)", or else the first option.
func (q Question) Default() string {
	for _, o := range q.Options {
		if strings.HasSuffix(strings.TrimSpace(o), "(Recommended)") {
			return o
		}
	}
	return q.Options[0]
}

// NewDialog returns a conversation with the agent.
func (a *Agent) NewDialog() Dialog { return a.dialog() }

// Sent is a reply touchstone sent to the agent: Text is what was sent. Question and P say
// which reply was picked (see transcript.ReplyRef). Ask is set when it answered an ask-tool
// call, not a turn.
type Sent struct {
	Text     string
	Question *string
	P        *float64
	Ask      bool
}

// replyEvent is the line touchstone adds to the agent's output where it sent a reply, so
// the transcript shows the reply in place.
const replyEvent = "touchstone_reply"

type replyLine struct {
	Type     string   `json:"type"`
	Text     string   `json:"text"`
	Question *string  `json:"question"`
	P        *float64 `json:"p"`
	Ask      bool     `json:"ask"`
}

// ReplyLine returns the output line that records a reply.
func ReplyLine(r Sent) []byte {
	line, _ := json.Marshal(replyLine{replyEvent, r.Text, r.Question, r.P, r.Ask})
	return append(line, '\n')
}

// splitReplies cuts the agent's output at the reply lines: it returns the parts before,
// between, and after them, and the replies.
func splitReplies(out []byte) (parts [][]byte, replies []replyLine) {
	var cur bytes.Buffer
	for line := range bytes.SplitSeq(out, []byte("\n")) {
		var ev replyLine
		if bytes.HasPrefix(bytes.TrimSpace(line), []byte("{")) && json.Unmarshal(line, &ev) == nil && ev.Type == replyEvent {
			parts = append(parts, cur.Bytes())
			cur = bytes.Buffer{}
			replies = append(replies, ev)
			continue
		}
		cur.Write(line)
		cur.WriteByte('\n')
	}
	return append(parts, cur.Bytes()), replies
}

// Transcript converts the agent's stdout into the common transcript, starting with the
// prompt as the user message. A reply sent at the end of a turn is a user message in place;
// one that answered an ask-tool call is recorded on that call's result. agentErr is set when
// the agent reported a failure.
func (a *Agent) Transcript(prompt string, stdout []byte, s *suite.Suite) (events []transcript.Event, agentErr string) {
	events = []transcript.Event{{Type: transcript.Message, Role: "user", Text: prompt}}
	parts, replies := splitReplies(stdout)
	var pending *transcript.ReplyRef // an ask-tool reply waiting for its tool_result
	for i, part := range parts {
		var ref *transcript.ReplyRef
		if i > 0 {
			r := replies[i-1]
			ref = &transcript.ReplyRef{Question: r.Question, P: r.P}
			if r.Ask {
				pending = ref
			} else {
				events = append(events, transcript.Event{Type: transcript.Message, Role: "user", Text: r.Text, Reply: ref})
			}
		}
		evs, err := a.parse(part, mapper{s: s})
		for j := range evs {
			if pending != nil && evs[j].Type == transcript.ToolResult {
				evs[j].Reply, pending = pending, nil
			}
		}
		events = append(events, evs...)
		if agentErr == "" {
			agentErr = err
		}
	}
	return events, agentErr
}
