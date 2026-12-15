// Package suite loads and validates touchstone.yaml files.
package suite

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Defaults for optional top-level fields.
const (
	DefaultRuns      = 3
	DefaultMinPasses = 2
	DefaultTimeout   = 10 * time.Minute
)

// Check types.
const (
	CheckCommand        = "command"
	CheckSkillLoaded    = "skill_loaded"
	CheckSkillNotLoaded = "skill_not_loaded"
	CheckMCPCalled      = "mcp_called"
	CheckMCPNotCalled   = "mcp_not_called"
	CheckRubric         = "rubric"
)

var checkTypes = []string{CheckCommand, CheckSkillLoaded, CheckSkillNotLoaded, CheckMCPCalled, CheckMCPNotCalled, CheckRubric}

// Suite is a validated touchstone.yaml.
type Suite struct {
	Path       string // as given by the user
	Dir        string // absolute folder holding the suite file
	Skills     []Skill
	MCP        []MCPServer
	Targets    []Target
	Runs       int
	MinPasses  int // already capped at Runs
	Timeout    time.Duration
	Dockerfile string // absolute path, or "" for none
	Cases      []Case
}

// Skill is a skill folder under test.
type Skill struct {
	Name string // from SKILL.md
	Dir  string // absolute
}

// MCPServer is an MCP server under test. Exactly one of Command and URL is set.
type MCPServer struct {
	Name    string
	Command []string
	URL     string
	Env     map[string]string // values may hold ${NAME}
	Headers map[string]string // values may hold ${NAME}
}

// Target is one agent and model pair.
type Target struct {
	Agent string
	Model string
}

func (t Target) String() string { return t.Agent + ":" + t.Model }

// Case is one task.
type Case struct {
	ID        string
	Prompt    string
	Workspace string // absolute path, or "" for an empty workspace
	Replies   []Reply
	Checks    []Check
}

// Reply answers, or ends the run on, a question the agent asks the user.
type Reply struct {
	Question string // describes the kind of question, read by meaning
	Answer   string // sent to the agent; empty for a stop reply
	Stop     bool   // end the run instead of answering
}

// Check is one pass/fail test.
type Check struct {
	Type  string
	Value string
	Input map[string]any // MCP checks only: arguments the call must have, as decoded JSON; nil for none
}

func (c Check) String() string { return c.Type + ": " + c.Shown() }

// Shown is the check's value as results show it: an MCP check with Input adds it as JSON.
func (c Check) Shown() string {
	if c.Input == nil {
		return c.Value
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b) // sorts keys
	enc.SetEscapeHTML(false)
	_ = enc.Encode(c.Input)
	return c.Value + " " + strings.TrimSuffix(b.String(), "\n")
}

// HasReplies reports whether any case has replies.
func (s *Suite) HasReplies() bool {
	for _, c := range s.Cases {
		if len(c.Replies) > 0 {
			return true
		}
	}
	return false
}

// HasRubric reports whether any case has a rubric check.
func (s *Suite) HasRubric() bool {
	for _, c := range s.Cases {
		for _, ch := range c.Checks {
			if ch.Type == CheckRubric {
				return true
			}
		}
	}
	return false
}

// EnvRefs returns the sorted names used as ${NAME} in MCP env and header values.
func (s *Suite) EnvRefs() []string {
	seen := map[string]bool{}
	for _, m := range s.MCP {
		for _, vals := range []map[string]string{m.Env, m.Headers} {
			for _, v := range vals {
				for _, sub := range envRef.FindAllStringSubmatch(v, -1) {
					seen[sub[1]] = true
				}
			}
		}
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Expand replaces each ${NAME} in v with lookup(NAME).
func Expand(v string, lookup func(string) string) string {
	return envRef.ReplaceAllStringFunc(v, func(m string) string {
		return lookup(envRef.FindStringSubmatch(m)[1])
	})
}

var (
	envRef = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)
	caseID = regexp.MustCompile(`^[a-z0-9-]+$`)
)

// Error is one validation error at a YAML line (0 when no line applies).
type Error struct {
	Line int
	Msg  string
}

// Load reads and validates the suite at path. agents lists the known agent names.
// runs, when positive, replaces the suite's runs (touchstone run --runs).
// It returns every error found, not just the first.
func Load(path string, agents []string, runs int) (*Suite, []Error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, []Error{{Msg: err.Error()}}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, []Error{{Msg: err.Error()}}
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, []Error{{Msg: err.Error()}}
	}
	if len(root.Content) == 0 {
		return nil, []Error{{Line: 1, Msg: "suite is empty"}}
	}
	p := &parser{s: &Suite{Path: path, Dir: filepath.Dir(abs)}, agents: agents, runs: runs}
	p.top(root.Content[0])
	sort.SliceStable(p.errs, func(i, j int) bool { return p.errs[i].Line < p.errs[j].Line })
	if len(p.errs) > 0 {
		return nil, p.errs
	}
	return p.s, nil
}

type parser struct {
	s      *Suite
	agents []string
	runs   int // override from --runs, or 0
	errs   []Error
}

func (p *parser) errf(n *yaml.Node, format string, args ...any) {
	line := 0
	if n != nil {
		line = n.Line
	}
	p.errs = append(p.errs, Error{Line: line, Msg: fmt.Sprintf(format, args...)})
}

// fields checks n is a mapping with only allowed keys and returns its values by key.
func (p *parser) fields(n *yaml.Node, where string, allowed ...string) map[string]*yaml.Node {
	if n.Kind != yaml.MappingNode {
		p.errf(n, "%s must be a mapping", where)
		return nil
	}
	out := map[string]*yaml.Node{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if !slices.Contains(allowed, k.Value) {
			p.errf(k, "unknown field %q in %s", k.Value, where)
			continue
		}
		if _, dup := out[k.Value]; dup {
			p.errf(k, "duplicate field %q in %s", k.Value, where)
			continue
		}
		out[k.Value] = v
	}
	return out
}

func (p *parser) str(n *yaml.Node, what string) (string, bool) {
	if n.Kind != yaml.ScalarNode || n.Tag == "!!null" {
		p.errf(n, "%s must be a string", what)
		return "", false
	}
	if strings.TrimSpace(n.Value) == "" {
		p.errf(n, "%s must not be empty", what)
		return "", false
	}
	return n.Value, true
}

func (p *parser) seq(n *yaml.Node, what string) []*yaml.Node {
	if n.Kind != yaml.SequenceNode {
		p.errf(n, "%s must be a list", what)
		return nil
	}
	return n.Content
}

func (p *parser) strMap(n *yaml.Node, what string) map[string]string {
	if n.Kind != yaml.MappingNode {
		p.errf(n, "%s must be a mapping", what)
		return nil
	}
	out := map[string]string{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if v.Kind != yaml.ScalarNode {
			p.errf(v, "%s.%s must be a string", what, k.Value)
			continue
		}
		out[k.Value] = v.Value
	}
	return out
}

func (p *parser) positiveInt(n *yaml.Node, what string) (int, bool) {
	var v int
	if n.Kind != yaml.ScalarNode || n.Tag != "!!int" || n.Decode(&v) != nil || v < 1 {
		p.errf(n, "%s must be a whole number of at least 1", what)
		return 0, false
	}
	return v, true
}

// path resolves a path relative to the suite folder and checks it exists.
func (p *parser) path(n *yaml.Node, what string, wantDir bool) (string, bool) {
	v, ok := p.str(n, what)
	if !ok {
		return "", false
	}
	abs := v
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(p.s.Dir, v)
	}
	fi, err := os.Stat(abs)
	switch {
	case err != nil:
		p.errf(n, "%s %q does not exist", what, v)
		return "", false
	case wantDir && !fi.IsDir():
		p.errf(n, "%s %q is not a folder", what, v)
		return "", false
	case !wantDir && fi.IsDir():
		p.errf(n, "%s %q is a folder, not a file", what, v)
		return "", false
	}
	return abs, true
}

func (p *parser) top(n *yaml.Node) {
	f := p.fields(n, "suite", "skills", "mcp", "targets", "runs", "min_passes", "timeout", "dockerfile", "cases")
	if f == nil {
		return
	}
	s := p.s
	s.Runs, s.MinPasses, s.Timeout = DefaultRuns, DefaultMinPasses, DefaultTimeout

	if v := f["skills"]; v != nil {
		p.skills(v)
	}
	if v := f["mcp"]; v != nil {
		p.mcp(v)
	}
	if v := f["targets"]; v != nil {
		p.targets(v)
	} else {
		p.errf(n, "missing required field \"targets\"")
	}
	if v := f["runs"]; v != nil {
		if r, ok := p.positiveInt(v, "runs"); ok {
			s.Runs = r
		}
	}
	if v := f["min_passes"]; v != nil {
		if m, ok := p.positiveInt(v, "min_passes"); ok {
			s.MinPasses = m
		}
	}
	if p.runs > 0 {
		s.Runs = p.runs
	}
	s.MinPasses = min(s.MinPasses, s.Runs)
	if v := f["timeout"]; v != nil {
		if t, ok := p.str(v, "timeout"); ok {
			d, err := time.ParseDuration(t)
			if err != nil || d <= 0 {
				p.errf(v, "timeout %q must be a positive Go duration such as 10m", t)
			} else {
				s.Timeout = d
			}
		}
	}
	if v := f["dockerfile"]; v != nil {
		if path, ok := p.path(v, "dockerfile", false); ok {
			s.Dockerfile = path
			p.dockerfileHeader(v, path)
		}
	}
	if v := f["cases"]; v != nil {
		p.cases(v)
	} else {
		p.errf(n, "missing required field \"cases\"")
	}
	if items(f["skills"])+items(f["mcp"]) == 0 {
		p.errf(n, "suite needs at least one skill or one MCP server")
	}
}

// items counts the entries of a list node; nil or non-list counts as 0.
func items(n *yaml.Node) int {
	if n == nil || n.Kind != yaml.SequenceNode {
		return 0
	}
	return len(n.Content)
}

func (p *parser) skills(n *yaml.Node) {
	names := map[string]bool{}
	for _, item := range p.seq(n, "skills") {
		dir, ok := p.path(item, "skill", true)
		if !ok {
			continue
		}
		name, err := skillName(dir)
		if err != nil {
			p.errf(item, "skill %q: %v", item.Value, err)
			continue
		}
		if names[name] {
			p.errf(item, "skill name %q is used twice", name)
			continue
		}
		names[name] = true
		p.s.Skills = append(p.s.Skills, Skill{Name: name, Dir: dir})
	}
}

// skillName reads the name field from the YAML front matter of dir/SKILL.md.
func skillName(dir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		return "", fmt.Errorf("no SKILL.md")
	}
	rest, ok := bytes.CutPrefix(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")), []byte("---\n"))
	if !ok {
		return "", fmt.Errorf("SKILL.md has no front matter")
	}
	front, _, ok := bytes.Cut(rest, []byte("\n---"))
	if !ok {
		return "", fmt.Errorf("SKILL.md front matter is not closed")
	}
	var meta struct {
		Name string `yaml:"name"`
	}
	if err := yaml.Unmarshal(front, &meta); err != nil || strings.TrimSpace(meta.Name) == "" {
		return "", fmt.Errorf("SKILL.md front matter has no name")
	}
	return strings.TrimSpace(meta.Name), nil
}

func (p *parser) mcp(n *yaml.Node) {
	names := map[string]bool{}
	for _, item := range p.seq(n, "mcp") {
		f := p.fields(item, "mcp server", "name", "command", "url", "env", "headers")
		if f == nil {
			continue
		}
		var m MCPServer
		if v := f["name"]; v != nil {
			if name, ok := p.str(v, "mcp server name"); ok {
				if names[name] {
					p.errf(v, "mcp server name %q is used twice", name)
				}
				names[name] = true
				m.Name = name
			}
		} else {
			p.errf(item, "mcp server is missing required field \"name\"")
		}
		label := fmt.Sprintf("mcp server %q", m.Name)
		cmd, url := f["command"], f["url"]
		if (cmd == nil) == (url == nil) {
			p.errf(item, "%s needs exactly one of \"command\" or \"url\"", label)
		}
		if cmd != nil {
			for _, a := range p.seq(cmd, label+" command") {
				if s, ok := p.str(a, label+" command item"); ok {
					m.Command = append(m.Command, s)
				}
			}
			if cmd.Kind == yaml.SequenceNode && len(cmd.Content) == 0 {
				p.errf(cmd, "%s command must not be empty", label)
			}
		}
		if url != nil {
			m.URL, _ = p.str(url, label+" url")
		}
		if v := f["env"]; v != nil {
			if cmd == nil {
				p.errf(v, "%s: env is only for command servers", label)
			}
			m.Env = p.strMap(v, "env")
		}
		if v := f["headers"]; v != nil {
			if url == nil {
				p.errf(v, "%s: headers are only for url servers", label)
			}
			m.Headers = p.strMap(v, "headers")
		}
		p.s.MCP = append(p.s.MCP, m)
	}
}

func (p *parser) targets(n *yaml.Node) {
	items := p.seq(n, "targets")
	if n.Kind == yaml.SequenceNode && len(items) == 0 {
		p.errf(n, "targets needs at least one agent:model")
	}
	seen := map[string]bool{}
	for _, item := range items {
		v, ok := p.str(item, "target")
		if !ok {
			continue
		}
		agent, model, found := strings.Cut(v, ":")
		switch {
		case !found || agent == "" || model == "":
			p.errf(item, "target %q must be agent:model", v)
		case !slices.Contains(p.agents, agent):
			p.errf(item, "unknown agent %q in target %q (agents: %s)", agent, v, strings.Join(p.agents, ", "))
		case seen[v]:
			p.errf(item, "target %q is listed twice", v)
		default:
			seen[v] = true
			p.s.Targets = append(p.s.Targets, Target{Agent: agent, Model: model})
		}
	}
}

func (p *parser) cases(n *yaml.Node) {
	items := p.seq(n, "cases")
	if n.Kind == yaml.SequenceNode && len(items) == 0 {
		p.errf(n, "cases needs at least one case")
	}
	ids := map[string]bool{}
	for _, item := range items {
		f := p.fields(item, "case", "id", "prompt", "workspace", "replies", "checks")
		if f == nil {
			continue
		}
		var c Case
		if v := f["id"]; v != nil {
			if id, ok := p.str(v, "case id"); ok {
				switch {
				case !caseID.MatchString(id):
					p.errf(v, "case id %q may only use lowercase letters, digits, and -", id)
				case ids[id]:
					p.errf(v, "case id %q is used twice", id)
				}
				ids[id] = true
				c.ID = id
			}
		} else {
			p.errf(item, "case is missing required field \"id\"")
		}
		if v := f["prompt"]; v != nil {
			c.Prompt, _ = p.str(v, "prompt")
		} else {
			p.errf(item, "case %q is missing required field \"prompt\"", c.ID)
		}
		if v := f["workspace"]; v != nil {
			c.Workspace, _ = p.path(v, "workspace", true)
		}
		if v := f["replies"]; v != nil {
			c.Replies = p.replies(v, c.ID)
		}
		if v := f["checks"]; v != nil {
			checks := p.seq(v, "checks")
			if v.Kind == yaml.SequenceNode && len(checks) == 0 {
				p.errf(v, "case %q needs at least one check", c.ID)
			}
			for _, ch := range checks {
				if check, ok := p.check(ch); ok {
					c.Checks = append(c.Checks, check)
				}
			}
		} else {
			p.errf(item, "case %q is missing required field \"checks\"", c.ID)
		}
		p.s.Cases = append(p.s.Cases, c)
	}
}

func (p *parser) replies(n *yaml.Node, caseID string) []Reply {
	var out []Reply
	sawStop := false
	for _, item := range p.seq(n, "replies") {
		f := p.fields(item, "reply", "question", "answer", "stop")
		if f == nil {
			continue
		}
		var r Reply
		ok := true
		if v := f["question"]; v != nil {
			var good bool
			r.Question, good = p.str(v, "question")
			ok = ok && good
		} else {
			p.errf(item, "reply is missing required field \"question\"")
			ok = false
		}
		if v := f["answer"]; v != nil {
			var good bool
			r.Answer, good = p.str(v, "answer")
			ok = ok && good
		}
		if v := f["stop"]; v != nil {
			sawStop = true
			if v.Tag == "!!bool" && v.Value == "true" {
				r.Stop = true
			} else {
				p.errf(v, "stop must be true")
				ok = false
			}
		}
		switch {
		case f["answer"] != nil && f["stop"] != nil:
			p.errf(item, "reply may have only one of \"answer\" and \"stop\"")
			ok = false
		case f["answer"] == nil && f["stop"] == nil:
			p.errf(item, "reply needs \"answer\" or \"stop: true\"")
			ok = false
		}
		if ok {
			out = append(out, r)
		}
	}
	if n.Kind == yaml.SequenceNode && !sawStop {
		p.errf(n, "case %q has replies but none with \"stop: true\"; add one that describes the agent being finished", caseID)
	}
	return out
}

func (p *parser) check(n *yaml.Node) (Check, bool) {
	if n.Kind != yaml.MappingNode || len(n.Content) != 2 {
		p.errf(n, "a check must be a one-key map such as \"command: test -f out.txt\"")
		return Check{}, false
	}
	k, v := n.Content[0], n.Content[1]
	if !slices.Contains(checkTypes, k.Value) {
		p.errf(k, "unknown check %q (checks: %s)", k.Value, strings.Join(checkTypes, ", "))
		return Check{}, false
	}
	if k.Value == CheckMCPCalled || k.Value == CheckMCPNotCalled {
		switch v.Kind {
		case yaml.MappingNode:
			return p.mcpInputCheck(k.Value, v)
		case yaml.SequenceNode, yaml.AliasNode:
			p.errf(v, "%s must be a string or a map with \"tool\" and \"input\"", k.Value)
			return Check{}, false
		}
	}
	val, ok := p.str(v, k.Value)
	if !ok {
		return Check{}, false
	}
	switch k.Value {
	case CheckSkillLoaded, CheckSkillNotLoaded:
		if !p.hasSkill(val) {
			p.errf(v, "%s names skill %q, which the suite does not define", k.Value, val)
			return Check{}, false
		}
	case CheckMCPCalled, CheckMCPNotCalled:
		server, _, _ := strings.Cut(val, ".")
		if !p.hasServer(server) {
			p.errf(v, "%s names MCP server %q, which the suite does not define", k.Value, server)
			return Check{}, false
		}
	}
	return Check{Type: k.Value, Value: val}, true
}

// mcpInputCheck parses the map form of an MCP check: {tool: <server>.<tool>, input: {...}}.
func (p *parser) mcpInputCheck(typ string, n *yaml.Node) (Check, bool) {
	f := p.fields(n, typ, "tool", "input")
	ok := true
	for _, name := range []string{"tool", "input"} {
		if f[name] == nil {
			p.errf(n, "check is missing required field %q", name)
			ok = false
		}
	}
	if !ok {
		return Check{}, false
	}
	c := Check{Type: typ}
	c.Value, ok = p.str(f["tool"], "tool")
	if server, tool, _ := strings.Cut(c.Value, "."); ok && tool == "" {
		p.errf(f["tool"], "tool must be \"<server>.<tool>\", such as \"weather.forecast\"")
		ok = false
	} else if ok && !p.hasServer(server) {
		p.errf(f["tool"], "%s names MCP server %q, which the suite does not define", typ, server)
		ok = false
	}
	in := f["input"]
	switch {
	case in.Kind != yaml.MappingNode:
		p.errf(in, "input must be a mapping")
		return Check{}, false
	case len(in.Content) == 0:
		p.errf(in, "input must have at least one key")
		return Check{}, false
	}
	// Decode through JSON, so values compare as the call's JSON input does.
	jsonTags(in)
	var raw any
	var b []byte
	err := in.Decode(&raw)
	if err == nil {
		b, err = json.Marshal(raw)
	}
	if err == nil {
		d := json.NewDecoder(bytes.NewReader(b))
		d.UseNumber() // keeps long IDs exact
		err = d.Decode(&c.Input)
	}
	if err != nil {
		p.errf(in, "input must hold only JSON values: %v", err)
		return Check{}, false
	}
	return c, ok
}

// jsonTags makes YAML decode as JSON would: map keys and unquoted dates such as 2024-01-01
// become strings, since JSON has only string keys and no dates.
func jsonTags(n *yaml.Node) {
	if n.Tag == "!!timestamp" {
		n.Tag = "!!str"
	}
	for i, c := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 && c.Kind == yaml.ScalarNode {
			c.Tag = "!!str"
		}
		jsonTags(c)
	}
}

func (p *parser) hasSkill(name string) bool {
	for _, s := range p.s.Skills {
		if s.Name == name {
			return true
		}
	}
	return false
}

func (p *parser) hasServer(name string) bool {
	for _, m := range p.s.MCP {
		if m.Name == name {
			return true
		}
	}
	return false
}

// dockerfileHeader checks that the suite dockerfile starts with ARG BASE and FROM $BASE.
func (p *parser) dockerfileHeader(n *yaml.Node, path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		p.errf(n, "dockerfile: %v", err)
		return
	}
	var instr []string
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() && len(instr) < 2 {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		instr = append(instr, strings.Join(strings.Fields(line), " "))
	}
	if len(instr) < 2 || !strings.EqualFold(instr[0], "ARG BASE") ||
		!strings.EqualFold(instr[1], "FROM $BASE") && !strings.EqualFold(instr[1], "FROM ${BASE}") {
		p.errf(n, "dockerfile must start with \"ARG BASE\" and \"FROM $BASE\"")
	}
}
