package agent

import (
	"encoding/json"
	"strings"

	"touchstone/internal/suite"
	"touchstone/internal/transcript"
)

var claudeCode = &Agent{
	Name:      "claude-code",
	CLI:       "Claude Code " + claudeCodeVersion,
	EnvVars:   []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN"},
	LoginFile: ".claude/.credentials.json",
	install:   "RUN npm install -g @anthropic-ai/claude-code@" + claudeCodeVersion + "\n",
	skillsDir: ".claude/skills",
	config: func(servers []suite.MCPServer, lookup func(string) string) (string, any) {
		mcp := map[string]any{}
		for _, s := range servers {
			if s.URL != "" {
				mcp[s.Name] = map[string]any{"type": "http", "url": s.URL, "headers": expandAll(s.Headers, lookup)}
			} else {
				mcp[s.Name] = map[string]any{"type": "stdio", "command": s.Command[0], "args": s.Command[1:], "env": expandAll(s.Env, lookup)}
			}
		}
		return ".claude.json", map[string]any{"hasCompletedOnboarding": true, "mcpServers": mcp}
	},
	command: func(model, prompt string, _ *suite.Suite, replies bool) []string {
		if replies {
			// stream-json input keeps the process open for more messages, and the stdio
			// permission prompt tool is what makes AskUserQuestion available.
			return []string{"claude", "--print", "--model", model, "--input-format", "stream-json", "--output-format", "stream-json",
				"--verbose", "--dangerously-skip-permissions", "--permission-prompt-tool", "stdio"}
		}
		return []string{"claude", "--print", "--model", model, "--output-format", "stream-json", "--verbose",
			"--dangerously-skip-permissions", prompt}
	},
	dialog: func() Dialog { return claudeDialog{} },
	parse:  parseClaude,
}

// claudeDialog talks to Claude Code over its stream-json protocol.
type claudeDialog struct{}

func (claudeDialog) Start(prompt string) []byte { return claudeUser(prompt) }
func (claudeDialog) Reply(text string) []byte   { return claudeUser(text) }

func claudeUser(text string) []byte {
	return jsonLine(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": text}})
}

func jsonLine(v any) []byte {
	line, _ := json.Marshal(v)
	return append(line, '\n')
}

func (claudeDialog) Read(line []byte) Signal {
	var ev struct {
		claudeEvent
		RequestID string `json:"request_id"`
		Request   struct {
			Subtype  string          `json:"subtype"`
			ToolName string          `json:"tool_name"`
			Input    json.RawMessage `json:"input"`
		} `json:"request"`
	}
	if json.Unmarshal(line, &ev) != nil {
		return Signal{}
	}
	switch ev.Type {
	case "result":
		return Signal{TurnEnd: true, Text: ev.Result, Failed: ev.IsError}
	case "control_request":
		if ev.Request.Subtype != "can_use_tool" {
			return Signal{}
		}
		respond := func(body map[string]any) []byte {
			return jsonLine(map[string]any{"type": "control_response", "response": map[string]any{
				"subtype": "success", "request_id": ev.RequestID, "response": body}})
		}
		in := ev.Request.Input
		if ev.Request.ToolName != "AskUserQuestion" {
			return Signal{Write: respond(map[string]any{"behavior": "allow", "updatedInput": in})}
		}
		var input struct {
			Questions []struct {
				Question string `json:"question"`
				Options  []struct {
					Label string `json:"label"`
				} `json:"options"`
			} `json:"questions"`
		}
		_ = json.Unmarshal(in, &input)
		ask := &Ask{Deny: func() []byte {
			return respond(map[string]any{"behavior": "deny", "message": "No answer is available."})
		}}
		for _, q := range input.Questions {
			question := Question{Text: q.Question}
			for _, o := range q.Options {
				question.Options = append(question.Options, o.Label)
			}
			ask.Questions = append(ask.Questions, question)
		}
		ask.Answer = func(answers []string) []byte {
			updated := map[string]any{}
			_ = json.Unmarshal(in, &updated)
			m := map[string]string{}
			for i, q := range ask.Questions {
				m[q.Text] = answers[i]
			}
			updated["answers"] = m
			return respond(map[string]any{"behavior": "allow", "updatedInput": updated})
		}
		return Signal{Ask: ask}
	}
	return Signal{}
}

type claudeBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

type claudeEvent struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	IsError bool   `json:"is_error"`
	Result  string `json:"result"`
	Usage   *struct {
		Input         int64 `json:"input_tokens"`
		Output        int64 `json:"output_tokens"`
		CacheCreation int64 `json:"cache_creation_input_tokens"`
		CacheRead     int64 `json:"cache_read_input_tokens"`
	} `json:"usage"`
}

// parseClaude converts Claude Code's stream-json output.
func parseClaude(out []byte, m mapper) (events []transcript.Event, agentErr string) {
	lines(out, func(line []byte) {
		var ev claudeEvent
		if json.Unmarshal(line, &ev) != nil {
			return
		}
		switch ev.Type {
		case "assistant":
			for _, b := range claudeBlocks(ev.Message.Content) {
				switch b.Type {
				case "text":
					events = append(events, transcript.Event{Type: transcript.Message, Role: "assistant", Text: b.Text})
				case "tool_use":
					events = append(events, transcript.Event{Type: transcript.ToolCall, ID: b.ID, Tool: b.Name, Input: b.Input,
						MCP: m.mcp(b.Name, "mcp__", "__"), Skill: claudeSkill(b, m)})
				}
			}
		case "user":
			for _, b := range claudeBlocks(ev.Message.Content) {
				switch b.Type {
				case "text":
					events = append(events, transcript.Event{Type: transcript.Message, Role: "user", Text: b.Text})
				case "tool_result":
					events = append(events, transcript.Event{Type: transcript.ToolResult, ID: b.ToolUseID,
						Output: claudeText(b.Content), IsError: b.IsError})
				}
			}
		case "result":
			if ev.IsError {
				agentErr = ev.Result
				if agentErr == "" {
					agentErr = ev.Subtype
				}
			}
			if u := ev.Usage; u != nil {
				events = append(events, usage(u.Input+u.CacheCreation+u.CacheRead, u.Output))
			}
		}
	})
	return events, agentErr
}

// claudeBlocks reads message content, which is either a string or a list of blocks.
func claudeBlocks(raw json.RawMessage) []claudeBlock {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return []claudeBlock{{Type: "text", Text: s}}
	}
	var blocks []claudeBlock
	_ = json.Unmarshal(raw, &blocks)
	return blocks
}

// claudeText joins the text of tool result content (a string or text blocks).
func claudeText(raw json.RawMessage) string {
	var parts []string
	for _, b := range claudeBlocks(raw) {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func claudeSkill(b claudeBlock, m mapper) *string {
	var in struct {
		Skill    string `json:"skill"`
		FilePath string `json:"file_path"`
	}
	_ = json.Unmarshal(b.Input, &in)
	switch b.Name {
	case "Skill":
		return m.skill(in.Skill, "")
	case "Read":
		return m.skill("", in.FilePath)
	}
	return nil
}

func expandAll(vals map[string]string, lookup func(string) string) map[string]string {
	out := map[string]string{}
	for k, v := range vals {
		out[k] = suite.Expand(v, lookup)
	}
	return out
}
