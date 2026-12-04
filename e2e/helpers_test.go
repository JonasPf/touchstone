//go:build e2e

// Package e2e runs the real touchstone binary against real Docker, with stub agent
// CLIs that replay recorded transcripts and a fake OpenRouter judge.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/client"

	"touchstone/internal/docker"
	"touchstone/internal/report"
)

var (
	binary string
	dc     *docker.Client
)

const (
	claudeT = "claude-code:stub-model"
	openT   = "opencode:openrouter/qwen3-coder"
	codexT  = "codex:stub-model"
	// Fake keys; the stub agents never use them.
	anthropicKey  = "sk-ant-e2e-0123456789abcdef"
	openrouterKey = "sk-or-e2e-0123456789abcdef"
	codexKey      = "sk-codex-e2e-0123456789abcdef"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "touchstone-e2e-bin")
	if err != nil {
		panic(err)
	}
	binary = filepath.Join(dir, "touchstone")
	build := exec.Command("go", "build", "-o", binary, "../cmd/touchstone")
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		panic(err)
	}
	if dc, err = docker.New(); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// header is the start of most e2e suites: one skill, one MCP server, and the stub image layer.
const header = `skills: [./my-skill]
mcp:
  - name: weather
    command: [npx, -y, weather-mcp]
dockerfile: Dockerfile
`

// stubDockerfile replaces the agent CLIs with the stub, and installs two test tools.
const stubDockerfile = `ARG BASE
FROM $BASE
COPY stub/stub-agent /usr/local/bin/stub-agent
COPY stub/recordings /stub/recordings
RUN rm -f /usr/local/bin/claude /usr/local/bin/opencode /usr/local/bin/codex \
 && ln -s /usr/local/bin/stub-agent /usr/local/bin/claude \
 && ln -s /usr/local/bin/stub-agent /usr/local/bin/opencode \
 && ln -s /usr/local/bin/stub-agent /usr/local/bin/codex \
 && chmod 755 /usr/local/bin/stub-agent \
 && printf '#!/bin/sh\necho hello from hello-tool\n' > /usr/local/bin/hello-tool \
 && chmod 755 /usr/local/bin/hello-tool
COPY tool.sh /usr/local/bin/
`

// newSuite creates a suite folder with the stub, a skill named csv-tools, a fixture, and yml.
func newSuite(t *testing.T, yml string) string {
	t.Helper()
	dir := t.TempDir()
	copyDir(t, "testdata/stub", filepath.Join(dir, "stub"))
	copyDir(t, "testdata/recordings", filepath.Join(dir, "stub", "recordings"))
	writeFile(t, filepath.Join(dir, "tool.sh"), "#!/bin/sh\necho tool.sh ok\n", 0o755)
	writeFile(t, filepath.Join(dir, "my-skill", "SKILL.md"), "---\nname: csv-tools\ndescription: Convert CSV files to JSON.\n---\n# CSV tools\n", 0o644)
	writeFile(t, filepath.Join(dir, "fixtures", "py", "foo.py"), "print('hi')\n", 0o644)
	writeFile(t, filepath.Join(dir, "Dockerfile"), stubDockerfile, 0o644)
	writeFile(t, filepath.Join(dir, "touchstone.yaml"), yml, 0o644)
	return dir
}

func writeFile(t *testing.T, path, content string, mode fs.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func copyDir(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		info, _ := d.Info()
		writeFile(t, filepath.Join(dst, rel), string(data), info.Mode().Perm())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// env is the host env touchstone runs with. HOME is an empty temp folder and PATH holds
// only system folders, so no real login of the developer is used (not even through a real
// opencode CLI on the host).
func env(t *testing.T, judgeURL string) map[string]string {
	e := map[string]string{
		"PATH":                 "/usr/bin:/bin:/usr/sbin:/sbin",
		"HOME":                 t.TempDir(),
		"ANTHROPIC_API_KEY":    anthropicKey,
		"OPENROUTER_API_KEY":   openrouterKey,
		"CODEX_API_KEY":        codexKey,
		"TOUCHSTONE_JUDGE_URL": judgeURL,
	}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "DOCKER_") {
			k, v, _ := strings.Cut(kv, "=")
			e[k] = v
		}
	}
	return e
}

// fakeOpenCode puts a host opencode CLI on PATH whose `auth export` prints export.
func fakeOpenCode(t *testing.T, e map[string]string, export string) {
	t.Helper()
	bin := t.TempDir()
	writeFile(t, filepath.Join(bin, "opencode"), "#!/bin/sh\n[ \"$1 $2\" = \"auth export\" ] || exit 1\ncat <<'EOF'\n"+export+"\nEOF\n", 0o755)
	e["PATH"] = bin + ":" + e["PATH"]
}

type result struct {
	code   int
	stdout string
	stderr string
}

// command prepares touchstone with args in dir.
func command(dir string, envVars map[string]string, args ...string) *exec.Cmd {
	cmd := exec.Command(binary, args...)
	cmd.Dir = dir
	for k, v := range envVars {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	return cmd
}

// touchstone runs the binary to completion.
func touchstone(t *testing.T, dir string, envVars map[string]string, args ...string) result {
	t.Helper()
	return runCmd(t, command(dir, envVars, args...))
}

// runCmd runs a touchstone command to completion.
func runCmd(t *testing.T, cmd *exec.Cmd) result {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s → exit %d\nstdout:\n%s\nstderr:\n%s", strings.Join(cmd.Args, " "), code, out.String(), errOut.String())
	return result{code, out.String(), errOut.String()}
}

// resultsDir returns the eval's results folder; the suite folder must hold exactly one.
func resultsDir(t *testing.T, dir string) string {
	t.Helper()
	dirs, _ := filepath.Glob(filepath.Join(dir, ".touchstone", "results", "*"))
	if len(dirs) != 1 {
		t.Fatalf("want 1 results folder, got %v", dirs)
	}
	return dirs[0]
}

func readResults(t *testing.T, dir string) *report.Results {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(resultsDir(t, dir), "results.json"))
	if err != nil {
		t.Fatal(err)
	}
	var r report.Results
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	return &r
}

// cellOf returns the results of one case on one target.
func cellOf(t *testing.T, r *report.Results, caseID, target string) report.TargetResult {
	t.Helper()
	for _, c := range r.Cases {
		for _, tr := range c.Targets {
			if c.ID == caseID && tr.Target == target {
				return tr
			}
		}
	}
	t.Fatalf("no results for %s on %s", caseID, target)
	return report.TargetResult{}
}

// runDir is the folder of one run's files.
func runDir(t *testing.T, dir, caseID, target string, n int) string {
	return filepath.Join(resultsDir(t, dir), "runs", caseID, strings.NewReplacer(":", "_", "/", "_").Replace(target), strconv.Itoa(n))
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// containers lists touchstone run containers of any eval.
func containers(t *testing.T) []string {
	t.Helper()
	ids, err := dc.Containers(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

// images lists the IDs of all local images.
func images(t *testing.T) map[string]bool {
	t.Helper()
	api, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	list, err := api.ImageList(context.Background(), image.ListOptions{All: true})
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, img := range list {
		ids[img.ID] = true
	}
	return ids
}

func noContainers(t *testing.T) {
	t.Helper()
	if ids := containers(t); len(ids) != 0 {
		t.Errorf("touchstone containers remain: %v", ids)
	}
}

func wantCode(t *testing.T, r result, code int) {
	t.Helper()
	if r.code != code {
		t.Fatalf("exit code %d, want %d", r.code, code)
	}
}

func contains(t *testing.T, s, substr, what string) {
	t.Helper()
	if !strings.Contains(s, substr) {
		t.Errorf("%s does not contain %q:\n%s", what, substr, s)
	}
}

// fakeJudge is a local stand-in for OpenRouter's Decisions API. The rubric text decides the
// answer: "p=0.7" answers 0.7; "outcomes=pass,error,fail" gives each distinct run (told
// apart by its final message) the next outcome, where error answers HTTP 500.
type fakeJudge struct {
	srv      *httptest.Server
	mu       sync.Mutex
	requests []map[string]any
	assigned map[string]string // state key -> outcome
	next     map[string]int    // rubric -> next outcome index
	calls    map[string]int    // state key -> calls
}

var (
	pRule        = regexp.MustCompile(`p=([0-9.]+)`)
	outcomesRule = regexp.MustCompile(`outcomes=([a-z,]+)`)
	pickRule     = regexp.MustCompile(`pick=([0-9]+)`)
)

func newFakeJudge(t *testing.T) *fakeJudge {
	f := &fakeJudge{assigned: map[string]string{}, next: map[string]int{}, calls: map[string]int{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeJudge) serve(w http.ResponseWriter, r *http.Request) {
	var req map[string]any
	_ = json.NewDecoder(r.Body).Decode(&req)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, req)
	q, _ := req["questions"].(map[string]any)
	var id, rubric string
	var question map[string]any
	for k, v := range q {
		id = k
		question, _ = v.(map[string]any)
		rubric, _ = question["instructions"].(string)
	}
	if question["type"] == "choice" {
		f.choose(w, req, id, question)
		return
	}
	state, _ := req["state"].(map[string]any)
	key := rubric + "\x00" + fmt.Sprint(state["final_message"])
	f.calls[key]++
	p := 0.0
	if m := pRule.FindStringSubmatch(rubric); m != nil {
		p, _ = strconv.ParseFloat(m[1], 64)
	} else if m := outcomesRule.FindStringSubmatch(rubric); m != nil {
		outcome, ok := f.assigned[key]
		if !ok {
			list := strings.Split(m[1], ",")
			outcome = list[f.next[rubric]%len(list)]
			f.next[rubric]++
			f.assigned[key] = outcome
		}
		switch outcome {
		case "error":
			http.Error(w, "fake judge error", http.StatusInternalServerError)
			return
		case "pass":
			p = 0.9
		default:
			p = 0.1
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"id": "gen-fake", "model": "typesafe/jev-1.14",
		"answers": map[string]any{id: map[string]any{"type": "noul", "noul": p}}})
}

// choose answers a choice question: with "pick=N" in the instructions it picks option N;
// otherwise it picks the first option whose description appears in the state (ignoring
// case), or the option described "none of these". A state with "FAILJUDGE" gets HTTP 500.
func (f *fakeJudge) choose(w http.ResponseWriter, req map[string]any, id string, question map[string]any) {
	state, _ := req["state"].(string)
	if strings.Contains(state, "FAILJUDGE") {
		http.Error(w, "fake judge error", http.StatusInternalServerError)
		return
	}
	crit, _ := question["criteria"].(map[string]any)
	instructions, _ := question["instructions"].(string)
	var keys []string
	for i := 1; i <= len(crit); i++ {
		keys = append(keys, strconv.Itoa(i))
	}
	pick := ""
	if m := pickRule.FindStringSubmatch(instructions); m != nil {
		pick = m[1]
	}
	for _, k := range keys {
		desc, _ := crit[k].(string)
		if pick == "" && desc != "none of these" && strings.Contains(strings.ToLower(state), strings.ToLower(desc)) {
			pick = k
		}
	}
	for _, k := range keys {
		if desc, _ := crit[k].(string); pick == "" && desc == "none of these" {
			pick = k
		}
	}
	if pick == "" {
		pick = "1"
	}
	probs := map[string]float64{}
	for _, k := range keys {
		probs[k] = 0.1 / float64(max(len(keys)-1, 1))
	}
	probs[pick] = 0.9
	_ = json.NewEncoder(w).Encode(map[string]any{"id": "gen-fake", "model": "typesafe/jev-1.14",
		"answers": map[string]any{id: map[string]any{"type": "choice", "choice": pick, "probabilities": probs}}})
}

// choiceRequests returns the requests with a choice question.
func (f *fakeJudge) choiceRequests() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for _, r := range f.requests {
		for _, v := range r["questions"].(map[string]any) {
			if v.(map[string]any)["type"] == "choice" {
				out = append(out, r)
			}
		}
	}
	return out
}

// waitFor polls cond until it holds or the timeout ends.
func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
