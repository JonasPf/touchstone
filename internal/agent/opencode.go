package agent

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"

	"touchstone/internal/suite"
	"touchstone/internal/transcript"
)

// openCode is OpenCode 2. OpenCode 1 is not supported.
var openCode = &Agent{
	Name:        "opencode",
	CLI:         "OpenCode " + openCodeVersion,
	EnvVars:     []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "OPENROUTER_API_KEY"},
	loginExport: []string{"opencode", "auth", "export"},
	loginImport: []string{"opencode", "auth", "import", "--standalone"},
	install: `RUN case "$(uname -m)" in \
      aarch64) asset=opencode-linux-arm64.tar.gz sum=` + openCodeSHA256ARM64 + ` ;; \
      x86_64) asset=opencode-linux-x64-baseline.tar.gz sum=` + openCodeSHA256X64 + ` ;; \
      *) echo "unsupported architecture $(uname -m)"; exit 1 ;; \
    esac \
 && curl -fsSL -o /tmp/opencode.tar.gz "https://github.com/anomalyco/opencode/releases/download/v` + openCodeVersion + `/$asset" \
 && echo "$sum  /tmp/opencode.tar.gz" | sha256sum -c - \
 && tar -xzf /tmp/opencode.tar.gz -C /usr/local/bin opencode \
 && rm /tmp/opencode.tar.gz
`,
	skillsDir: ".config/opencode/skills",
	config: func(servers []suite.MCPServer, lookup func(string) string) (string, []byte) {
		mcp := map[string]any{}
		for _, s := range servers {
			if s.URL != "" {
				mcp[s.Name] = map[string]any{"type": "remote", "url": s.URL, "headers": expandAll(s.Headers, lookup)}
			} else {
				mcp[s.Name] = map[string]any{"type": "local", "command": s.Command, "environment": expandAll(s.Env, lookup)}
			}
		}
		return ".config/opencode/opencode.json", jsonConfig(map[string]any{
			"$schema": "https://opencode.ai/config.json", "update": "disable", "share": "disabled",
			"mcp": map[string]any{"servers": mcp}})
	},
	command: func(model, prompt string, s *suite.Suite, replies bool) []string {
		return []string{"sh", "-c", openCodeRun, "opencode-run", model, prompt, strconv.Itoa(len(s.MCP)), strconv.FormatBool(replies)}
	},
	dialog: func() Dialog { return &openCodeDialog{} },
	parse:  parseOpenCode,
}

// openCodeTurnEnd is the line the run script prints when a turn ends and it waits for stdin.
const openCodeTurnEnd = `{"type":"touchstone_turn_end"}`

// openCodeDialog follows the run script: each turn is one opencode run, and after it the
// script prints openCodeTurnEnd and reads the next reply from stdin, base64 on one line,
// until stdin closes.
type openCodeDialog struct{ last string }

func (*openCodeDialog) Start(string) []byte { return nil } // the prompt is in the command line
func (*openCodeDialog) Reply(text string) []byte {
	return []byte(base64.StdEncoding.EncodeToString([]byte(text)) + "\n")
}

func (d *openCodeDialog) Read(line []byte) Signal {
	var ev openCodeEvent
	if json.Unmarshal(line, &ev) != nil {
		return Signal{}
	}
	switch ev.Type {
	case "text":
		d.last = ev.Part.Text
	case "touchstone_turn_end":
		text := d.last
		d.last = ""
		return Signal{TurnEnd: true, Text: text}
	case "error":
		return Signal{TurnEnd: true, Failed: true}
	}
	return Signal{}
}

// openCodeRun runs OpenCode on its own local server. OpenCode starts MCP servers in the
// background and doesn't wait for them before calling the model, so the script first
// waits (up to 2 minutes) until no MCP server is pending. Args: model, prompt, server count,
// and whether replies follow. With replies, after each turn it prints a turn-end line and
// reads the next reply (base64, one line) from stdin; each is a turn on the same session.
// It ends when stdin closes.
const openCodeRun = `set -e
OPENCODE_PASSWORD="$(head -c 24 /dev/urandom | base64)"
export OPENCODE_PASSWORD
url=http://127.0.0.1:4096
opencode serve --hostname 127.0.0.1 --port 4096 >/tmp/opencode-serve.log 2>&1 &
i=0
while :; do
  if status="$(opencode mcp list --server "$url" 2>/dev/null)"; then
    if [ "$3" = 0 ]; then break; fi
    case "$status" in *pending*|"No MCP servers configured"*) ;; *) echo "$status" >&2; break ;; esac
  fi
  i=$((i + 1))
  if [ "$i" -ge 240 ]; then echo "touchstone: MCP servers still pending after 2 minutes: $status" >&2; break; fi
  sleep 0.5
done
if [ "$4" != true ]; then
  exec opencode run --server "$url" --format json --auto --model "$1" "$2"
fi
# opencode run reads a piped stdin as part of the message and waits for its end, so it gets none.
opencode run --server "$url" --format json --auto --model "$1" "$2" </dev/null
while :; do
  echo '` + openCodeTurnEnd + `'
  IFS= read -r reply || break
  opencode run --server "$url" --format json --auto --continue --model "$1" "$(printf %s "$reply" | base64 -d)" </dev/null
done
`

type openCodeEvent struct {
	Type string `json:"type"`
	Part struct {
		Text  string `json:"text"`
		ID    string `json:"id"` // for a tool part: the call id
		Tool  string `json:"tool"`
		State struct {
			Status   string          `json:"status"`
			Input    json.RawMessage `json:"input"`
			Output   string          `json:"output"`
			Error    string          `json:"error"`
			Metadata struct {
				Metadata struct {
					// The MCP calls an execute (code mode) call made.
					ToolCalls []struct {
						Tool  string          `json:"tool"` // server.tool
						Input json.RawMessage `json:"input"`
					} `json:"toolCalls"`
				} `json:"metadata"`
			} `json:"metadata"`
		} `json:"state"`
		Tokens *struct {
			Input     int64 `json:"input"`
			Output    int64 `json:"output"`
			Reasoning int64 `json:"reasoning"`
			Cache     struct {
				Read  int64 `json:"read"`
				Write int64 `json:"write"`
			} `json:"cache"`
		} `json:"tokens"`
	} `json:"part"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// parseOpenCode converts the output of opencode run --format json. OpenCode runs MCP tools
// in code mode: the model calls one execute tool with code, and the event lists the MCP
// calls that code made. Each becomes its own tool call, with id <execute id>.<n>.
func parseOpenCode(out []byte, m mapper) (events []transcript.Event, agentErr string) {
	var in, outTok int64
	sawTokens := false
	lines(out, func(line []byte) {
		var ev openCodeEvent
		if json.Unmarshal(line, &ev) != nil {
			return
		}
		p := ev.Part
		switch ev.Type {
		case "text":
			events = append(events, transcript.Event{Type: transcript.Message, Role: "assistant", Text: p.Text})
		case "tool_use":
			events = append(events, transcript.Event{Type: transcript.ToolCall, ID: p.ID, Tool: p.Tool, Input: p.State.Input,
				Skill: openCodeSkill(p.Tool, p.State.Input, m)})
			for i, c := range p.State.Metadata.Metadata.ToolCalls {
				events = append(events, transcript.Event{Type: transcript.ToolCall, ID: fmt.Sprintf("%s.%d", p.ID, i+1),
					Tool: c.Tool, Input: c.Input, MCP: m.mcp(c.Tool, "", ".")})
			}
			switch p.State.Status {
			case "completed":
				events = append(events, transcript.Event{Type: transcript.ToolResult, ID: p.ID, Output: p.State.Output})
			case "error":
				events = append(events, transcript.Event{Type: transcript.ToolResult, ID: p.ID, Output: p.State.Error, IsError: true})
			}
		case "step_finish":
			if t := p.Tokens; t != nil {
				sawTokens = true
				in += t.Input + t.Cache.Read + t.Cache.Write
				outTok += t.Output + t.Reasoning
			}
		case "error":
			if ev.Error != nil {
				agentErr = ev.Error.Type + ": " + ev.Error.Message
			}
		}
	})
	if sawTokens {
		events = append(events, usage(in, outTok))
	}
	return events, agentErr
}

func openCodeSkill(tool string, input json.RawMessage, m mapper) *string {
	var in struct {
		ID   string `json:"id"`
		Path string `json:"path"`
	}
	_ = json.Unmarshal(input, &in)
	switch tool {
	case "skill":
		return m.skill(in.ID, "")
	case "read":
		return m.skill("", in.Path)
	}
	return nil
}
