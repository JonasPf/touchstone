package agent

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"sort"
	"strings"

	"touchstone/internal/suite"
	"touchstone/internal/transcript"
)

// codex is the OpenAI Codex CLI.
var codex = &Agent{
	Name:      "codex",
	CLI:       "Codex " + codexVersion,
	EnvVars:   []string{"CODEX_API_KEY"},
	LoginFile: ".codex/auth.json",
	install:   "RUN npm install -g @openai/codex@" + codexVersion + "\n",
	skillsDir: ".agents/skills",
	config: func(servers []suite.MCPServer, lookup func(string) string) (string, []byte) {
		var b strings.Builder
		b.WriteString("check_for_update_on_startup = false\n")
		for _, s := range servers {
			// npx and uvx may have to download the server, which takes longer than the default 10 seconds.
			b.WriteString("\n[mcp_servers." + tomlString(sanitize(s.Name)) + "]\nstartup_timeout_sec = 120\n")
			if s.URL != "" {
				b.WriteString("url = " + tomlString(s.URL) + "\n")
				tomlTable(&b, "http_headers", expandAll(s.Headers, lookup), s.Name)
			} else {
				args := make([]string, len(s.Command)-1)
				for i, a := range s.Command[1:] {
					args[i] = tomlString(a)
				}
				b.WriteString("command = " + tomlString(s.Command[0]) + "\nargs = [" + strings.Join(args, ", ") + "]\n")
				tomlTable(&b, "env", expandAll(s.Env, lookup), s.Name)
			}
		}
		return ".codex/config.toml", []byte(b.String())
	},
	command: func(model, prompt string, _ *suite.Suite, replies bool) []string {
		if replies {
			return []string{"sh", "-c", codexRun, "codex-run", model, prompt}
		}
		return append([]string{"codex", "exec"}, append(codexFlags(model), prompt)...)
	},
	dialog: func() Dialog { return &codexDialog{} },
	parse:  parseCodex,
}

// codexFlags are the flags of every codex exec call. The container is the sandbox.
func codexFlags(model string) []string {
	return []string{"--json", "--model", model, "--dangerously-bypass-approvals-and-sandbox", "--skip-git-repo-check"}
}

// tomlString quotes s as a TOML basic string; JSON's escapes are valid in TOML.
func tomlString(s string) string {
	var q bytes.Buffer
	enc := json.NewEncoder(&q)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(q.String(), "\n")
}

// tomlTable writes the string map vals as the table [mcp_servers.<server>.<name>], if it has entries.
func tomlTable(b *strings.Builder, name string, vals map[string]string, server string) {
	if len(vals) == 0 {
		return
	}
	keys := make([]string, 0, len(vals))
	for k := range vals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	b.WriteString("\n[mcp_servers." + tomlString(sanitize(server)) + "." + name + "]\n")
	for _, k := range keys {
		b.WriteString(tomlString(k) + " = " + tomlString(vals[k]) + "\n")
	}
}

// codexTurnEnd is the line the run script prints when a turn ends and it waits for stdin.
const codexTurnEnd = `{"type":"touchstone_turn_end"}`

// codexRun runs a conversation. Args: model, prompt. After each turn it prints a turn-end
// line and reads the next reply (base64, one line) from stdin; each is a turn on the same
// session. It ends when stdin closes. codex exec reads a piped stdin as part of the
// prompt, so it gets none.
const codexRun = `set -e
codex exec --json --model "$1" --dangerously-bypass-approvals-and-sandbox --skip-git-repo-check "$2" </dev/null
while :; do
  echo '` + codexTurnEnd + `'
  IFS= read -r reply || break
  codex exec resume --last --json --model "$1" --dangerously-bypass-approvals-and-sandbox --skip-git-repo-check "$(printf %s "$reply" | base64 -d)" </dev/null
done
`

// codexDialog follows the run script, like openCodeDialog.
type codexDialog struct{ last string }

func (*codexDialog) Start(string) []byte { return nil } // the prompt is in the command line
func (*codexDialog) Reply(text string) []byte {
	return []byte(base64.StdEncoding.EncodeToString([]byte(text)) + "\n")
}

func (d *codexDialog) Read(line []byte) Signal {
	var ev codexEvent
	if json.Unmarshal(line, &ev) != nil {
		return Signal{}
	}
	switch {
	case ev.Type == "item.completed" && ev.Item.Type == "agent_message":
		d.last = ev.Item.Text
	case ev.Type == "touchstone_turn_end":
		text := d.last
		d.last = ""
		return Signal{TurnEnd: true, Text: text}
	case ev.Type == "turn.failed":
		return Signal{TurnEnd: true, Failed: true}
	}
	return Signal{}
}

type codexEvent struct {
	Type    string `json:"type"`
	Message string `json:"message"` // of an error event
	Error   *struct {
		Message string `json:"message"`
	} `json:"error"` // of a turn.failed event
	Usage *struct {
		Input  int64 `json:"input_tokens"`
		Output int64 `json:"output_tokens"`
	} `json:"usage"`
	Item struct {
		ID        string          `json:"id"`
		Type      string          `json:"type"`
		Text      string          `json:"text"`
		Command   string          `json:"command"`
		Output    string          `json:"aggregated_output"`
		ExitCode  *int            `json:"exit_code"`
		Server    string          `json:"server"`
		Tool      string          `json:"tool"`
		Arguments json.RawMessage `json:"arguments"`
		Result    *struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	} `json:"item"`
}

// parseCodex converts the output of codex exec --json. Commands and MCP calls are items
// that start (item.started) and complete (item.completed).
func parseCodex(out []byte, m mapper) (events []transcript.Event, agentErr string) {
	var in, outTok int64
	sawUsage := false
	called := map[string]bool{}
	lines(out, func(line []byte) {
		var ev codexEvent
		if json.Unmarshal(line, &ev) != nil {
			return
		}
		it := ev.Item
		switch ev.Type {
		case "item.started", "item.completed":
			var call transcript.Event
			switch it.Type {
			case "agent_message":
				if ev.Type == "item.completed" {
					events = append(events, transcript.Event{Type: transcript.Message, Role: "assistant", Text: it.Text})
				}
				return
			case "command_execution":
				input, _ := json.Marshal(map[string]string{"command": it.Command})
				call = transcript.Event{Type: transcript.ToolCall, ID: it.ID, Tool: "command_execution", Input: input, Skill: codexSkill(it.Command, m)}
			case "mcp_tool_call":
				name := it.Server + "." + it.Tool
				call = transcript.Event{Type: transcript.ToolCall, ID: it.ID, Tool: name, Input: it.Arguments, MCP: m.mcp(name, "", ".")}
			default:
				return
			}
			if !called[it.ID] {
				called[it.ID] = true
				events = append(events, call)
			}
			if ev.Type != "item.completed" {
				return
			}
			res := transcript.Event{Type: transcript.ToolResult, ID: it.ID}
			if it.Type == "command_execution" {
				res.Output = it.Output
				res.IsError = it.ExitCode != nil && *it.ExitCode != 0
			} else if it.Error != nil {
				res.Output, res.IsError = it.Error.Message, true
			} else if it.Result != nil {
				var parts []string
				for _, c := range it.Result.Content {
					parts = append(parts, c.Text)
				}
				res.Output = strings.Join(parts, "\n")
			}
			events = append(events, res)
		case "turn.completed":
			if u := ev.Usage; u != nil {
				sawUsage = true
				in += u.Input
				outTok += u.Output
			}
		case "turn.failed":
			if ev.Error != nil {
				agentErr = ev.Error.Message
			}
			if agentErr == "" {
				agentErr = "turn failed"
			}
		case "error":
			if agentErr == "" {
				agentErr = ev.Message
			}
		}
	})
	if sawUsage {
		events = append(events, usage(in, outTok))
	}
	return events, agentErr
}

// codexSkill returns the suite skill whose SKILL.md the command names.
func codexSkill(command string, m mapper) *string {
	for _, word := range strings.Fields(command) {
		if sk := m.skill("", strings.Trim(word, `'";&|()`)); sk != nil {
			return sk
		}
	}
	return nil
}
