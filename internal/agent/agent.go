// Package agent holds one adapter per coding agent CLI: auth, install, command line,
// and conversion of the agent's JSON events into the common transcript.
package agent

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"touchstone/internal/docker"
	"touchstone/internal/suite"
	"touchstone/internal/transcript"
)

//go:embed base.Dockerfile
var baseDockerfile string

// Agent is one coding agent adapter.
type Agent struct {
	Name    string
	CLI     string   // the pinned CLI and its version, e.g. "Claude Code 2.1.323"
	EnvVars []string // auth env vars passed when set on the host
	// The stored login comes from exactly one of these.
	LoginFile   string   // a file copied into the same place in the container home
	loginExport []string // a host command that prints it; ImportCommand reads it in the container
	loginImport []string
	install     string                                                                       // Dockerfile lines that install the pinned CLI
	skillsDir   string                                                                       // user-level skills folder, relative to the home folder
	config      func(servers []suite.MCPServer, lookup func(string) string) (string, []byte) // config file path in the home folder, and its content
	command     func(model, prompt string, s *suite.Suite, replies bool) []string
	dialog      func() Dialog
	parse       func(out []byte, m mapper) ([]transcript.Event, string)
}

// All lists the supported agents.
var All = []*Agent{claudeCode, openCode, codex}

// Names returns the names of all agents.
func Names() []string {
	names := make([]string, len(All))
	for i, a := range All {
		names[i] = a.Name
	}
	return names
}

// Get returns the named agent, or nil.
func Get(name string) *Agent {
	for _, a := range All {
		if a.Name == name {
			return a
		}
	}
	return nil
}

// Dockerfile returns the agent's image Dockerfile.
func (a *Agent) Dockerfile() string { return baseDockerfile + a.install }

// Command returns the argv that runs the agent non-interactively on prompt. With replies,
// the agent stays open for a conversation (see Dialog) and reads its input from stdin.
func (a *Agent) Command(model, prompt string, s *suite.Suite, replies bool) []string {
	return a.command(model, prompt, s, replies)
}

// LoginSource says where the agent's stored login comes from, for messages.
func (a *Agent) LoginSource() string {
	if a.LoginFile != "" {
		return "~/" + a.LoginFile
	}
	return "a login shown by `" + strings.Join(a.loginExport, " ") + "`"
}

// Login returns the agent's stored login on the host, or nil if there is none.
func (a *Agent) Login(home string) []byte {
	if a.LoginFile != "" {
		path := filepath.Join(home, a.LoginFile)
		if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() {
			return nil
		}
		data, _ := os.ReadFile(path)
		return data
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, a.loginExport[0], a.loginExport[1:]...).Output()
	var creds []json.RawMessage
	if err != nil || json.Unmarshal(out, &creds) != nil || len(creds) == 0 {
		return nil // not installed, an old version without export, or no logins
	}
	return out
}

// ImportCommand returns the container command that reads the login on stdin, or nil
// when the login is a file placed in the home folder.
func (a *Agent) ImportCommand() []string { return a.loginImport }

// HomeFiles returns the files to place in the container user's home: the suite's
// skills and the agent's MCP config, with ${NAME} values expanded by lookup.
func (a *Agent) HomeFiles(s *suite.Suite, lookup func(string) string) ([]docker.File, error) {
	var files []docker.File
	for _, sk := range s.Skills {
		fs, err := docker.DirFiles(sk.Dir, path.Join(a.skillsDir, sk.Name))
		if err != nil {
			return nil, err
		}
		files = append(files, fs...)
	}
	name, data := a.config(s.MCP, lookup)
	return append(files, docker.File{Path: name, Mode: 0o600, Data: data}), nil
}

// jsonConfig returns the config file content for a JSON config.
func jsonConfig(cfg any) []byte {
	var data bytes.Buffer
	enc := json.NewEncoder(&data)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(cfg) // maps of strings and slices always encode
	return data.Bytes()
}

// mapper maps native tool calls to MCP servers and skills of the suite.
type mapper struct{ s *suite.Suite }

var unsafeChars = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// sanitize applies the agents' rule for MCP server names in tool names.
func sanitize(s string) string { return unsafeChars.ReplaceAllString(s, "_") }

// mcp returns the server and tool for a native tool name built as prefix+server+sep+tool,
// where server is the suite's server name, as is or sanitized. The longest match wins.
func (m mapper) mcp(name, prefix, sep string) *transcript.MCPRef {
	var best *transcript.MCPRef
	bestLen := 0
	for _, srv := range m.s.MCP {
		for _, server := range []string{srv.Name, sanitize(srv.Name)} {
			p := prefix + server + sep
			if strings.HasPrefix(name, p) && len(p) > bestLen && len(name) > len(p) {
				best, bestLen = &transcript.MCPRef{Server: srv.Name, Tool: name[len(p):]}, len(p)
			}
		}
	}
	return best
}

// skill returns the suite skill loaded by a skill-tool call naming it, or by a read of its SKILL.md.
func (m mapper) skill(skillName, readPath string) *string {
	for _, sk := range m.s.Skills {
		if skillName == sk.Name || strings.HasSuffix(readPath, "/"+sk.Name+"/SKILL.md") {
			name := sk.Name
			return &name
		}
	}
	return nil
}

// usage returns a usage event for the given totals.
func usage(in, out int64) transcript.Event {
	return transcript.Event{Type: transcript.Usage, InputTokens: &in, OutputTokens: &out}
}

// lines calls fn with each JSON object line of out; other lines are ignored.
func lines(out []byte, fn func(line []byte)) {
	for line := range strings.SplitSeq(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "{") {
			fn([]byte(line))
		}
	}
}
