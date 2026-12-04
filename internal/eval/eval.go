// Package eval implements touchstone validate and touchstone run.
package eval

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"touchstone/internal/agent"
	"touchstone/internal/docker"
	"touchstone/internal/judge"
	"touchstone/internal/redact"
	"touchstone/internal/report"
	"touchstone/internal/suite"
)

// Parallel is the number of runs at once.
const Parallel = 4

// Options configure a command.
type Options struct {
	SuitePath string
	Runs      int    // replaces the suite's runs when positive
	Case      string // runs only the case with this id when set
	Target    string // runs only the target with this agent:model when set
	Stdout    io.Writer
	Stderr    io.Writer
	LookupEnv func(string) (string, bool) // host env
	Home      string                      // host home folder, for login files
}

func (o Options) env(name string) string {
	v, _ := o.LookupEnv(name)
	return v
}

func load(o Options) (*suite.Suite, bool) {
	s, errs := suite.Load(o.SuitePath, agent.Names(), o.Runs)
	for _, e := range errs {
		if e.Line > 0 {
			fmt.Fprintf(o.Stderr, "%s:%d: %s\n", o.SuitePath, e.Line, e.Msg)
		} else {
			fmt.Fprintf(o.Stderr, "%s: %s\n", o.SuitePath, e.Msg)
		}
	}
	return s, len(errs) == 0
}

// Validate checks the suite file and returns the exit code.
func Validate(o Options) int {
	if _, ok := load(o); !ok {
		return 2
	}
	fmt.Fprintln(o.Stdout, "ok")
	return 0
}

// Run runs the eval and returns the exit code.
func Run(ctx context.Context, o Options) int {
	s, ok := load(o)
	if !ok {
		return 2
	}
	if o.Case != "" {
		i := slices.IndexFunc(s.Cases, func(c suite.Case) bool { return c.ID == o.Case })
		if i < 0 {
			fmt.Fprintf(o.Stderr, "touchstone: --case %q matches no case in %s\n", o.Case, o.SuitePath)
			return 2
		}
		s.Cases = s.Cases[i : i+1]
	}
	if o.Target != "" {
		i := slices.IndexFunc(s.Targets, func(t suite.Target) bool { return t.String() == o.Target })
		if i < 0 {
			fmt.Fprintf(o.Stderr, "touchstone: --target %q matches no target in %s\n", o.Target, o.SuitePath)
			return 2
		}
		s.Targets = s.Targets[i : i+1]
	}
	logins := map[string][]byte{}
	for _, a := range agentsOf(s) {
		logins[a.Name] = a.Login(o.Home)
	}
	if problems := preflight(s, o, logins); len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintln(o.Stderr, "touchstone: "+p)
		}
		return 2
	}
	dc, err := docker.New()
	if err == nil {
		err = dc.Ping(ctx)
	}
	if err != nil {
		fmt.Fprintf(o.Stderr, "touchstone: Docker is not reachable: %v\n", err)
		return 2
	}
	e := newEvaluation(s, o, dc, logins)
	defer func() {
		if err := dc.RemoveAll(e.id); err != nil {
			fmt.Fprintf(o.Stderr, "touchstone: removing containers: %v\n", err)
		}
	}()
	return e.run(ctx)
}

// preflight checks the host env before any container starts.
func preflight(s *suite.Suite, o Options, logins map[string][]byte) []string {
	var problems []string
	for _, name := range s.EnvRefs() {
		if _, ok := o.LookupEnv(name); !ok {
			problems = append(problems, fmt.Sprintf("env var %s is not set; the suite uses it as ${%s}", name, name))
		}
	}
	for _, a := range agentsOf(s) {
		if len(authEnv(a, o)) == 0 && logins[a.Name] == nil {
			problems = append(problems, fmt.Sprintf("%s has no auth: set one of %s, or log in so there is %s",
				a.Name, strings.Join(a.EnvVars, ", "), a.LoginSource()))
		}
	}
	if s.HasRubric() && o.env(judge.KeyEnv) == "" {
		problems = append(problems, fmt.Sprintf("the suite has rubric checks, which need %s", judge.KeyEnv))
	} else if s.HasReplies() && o.env(judge.KeyEnv) == "" {
		problems = append(problems, fmt.Sprintf("the suite has replies, which need %s", judge.KeyEnv))
	}
	return problems
}

// agentsOf returns the agents used by the suite's targets, once each.
func agentsOf(s *suite.Suite) []*agent.Agent {
	var out []*agent.Agent
	for _, a := range agent.All {
		for _, t := range s.Targets {
			if t.Agent == a.Name {
				out = append(out, a)
				break
			}
		}
	}
	return out
}

// authEnv returns NAME=value for the agent's auth env vars that are set on the host.
func authEnv(a *agent.Agent, o Options) []string {
	var env []string
	for _, name := range a.EnvVars {
		if v := o.env(name); v != "" {
			env = append(env, name+"="+v)
		}
	}
	return env
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:12]
}

type evaluation struct {
	s      *suite.Suite
	o      Options
	dc     *docker.Client
	id     string
	start  time.Time
	dir    string // results folder
	term   *report.Terminal
	red    *redact.Redactor
	judge  *judge.Judge
	images map[string]string // agent name -> image tag
	env    map[string][]string
	logins map[string][]byte // agent name -> stored login, or nil
	home   map[string][]byte // agent name -> tar for the home folder
	work   map[string][]byte // case id -> tar for the workspace
}

func newEvaluation(s *suite.Suite, o Options, dc *docker.Client, logins map[string][]byte) *evaluation {
	start := time.Now().UTC()
	e := &evaluation{
		s: s, o: o, dc: dc, start: start, logins: logins,
		id:     fmt.Sprintf("%s-%d", start.Format("20060102T150405Z"), os.Getpid()),
		dir:    filepath.Join(s.Dir, ".touchstone", "results", start.Format("20060102T150405Z")),
		images: map[string]string{}, env: map[string][]string{}, home: map[string][]byte{}, work: map[string][]byte{},
	}
	var caseIDs, targets []string
	for _, c := range s.Cases {
		caseIDs = append(caseIDs, c.ID)
	}
	for _, t := range s.Targets {
		targets = append(targets, t.String())
	}
	e.term = report.NewTerminal(o.Stdout, caseIDs, targets)
	url := o.env(judge.URLEnv)
	if url == "" {
		url = judge.DefaultURL
	}
	e.judge = &judge.Judge{URL: url, Key: o.env(judge.KeyEnv), Retry: 2 * time.Second}
	return e
}

// prepare computes container env, copied files, and secrets to redact.
func (e *evaluation) prepare() error {
	var secrets []redact.Secret
	addEnv := func(kv string) {
		name, v, _ := strings.Cut(kv, "=")
		secrets = append(secrets, redact.Secret{Name: name, Value: v})
	}
	if k := e.o.env(judge.KeyEnv); k != "" {
		addEnv(judge.KeyEnv + "=" + k)
	}
	var refs []string
	for _, name := range e.s.EnvRefs() {
		refs = append(refs, name+"="+e.o.env(name))
	}
	for _, a := range agentsOf(e.s) {
		e.env[a.Name] = append(authEnv(a, e.o), refs...)
		for _, kv := range e.env[a.Name] {
			addEnv(kv)
		}
		files, err := a.HomeFiles(e.s, e.o.env)
		if err != nil {
			return err
		}
		if login := e.logins[a.Name]; login != nil {
			secrets = append(secrets, redact.LoginFileSecrets(login)...)
			if a.LoginFile != "" {
				files = append(files, docker.File{Path: a.LoginFile, Mode: 0o600, Data: login})
			}
		}
		e.home[a.Name] = docker.Tar(files)
	}
	for _, c := range e.s.Cases {
		if c.Workspace == "" {
			continue
		}
		files, err := docker.DirFiles(c.Workspace, "")
		if err != nil {
			return err
		}
		e.work[c.ID] = docker.Tar(files)
	}
	e.red = redact.New(secrets)
	return nil
}

// buildImages builds one image per agent, plus the suite dockerfile layer on top. Docker's
// layer cache makes unchanged builds fast; runs use the resulting image IDs.
func (e *evaluation) buildImages(ctx context.Context) error {
	var suiteDF []byte
	if e.s.Dockerfile != "" {
		var err error
		if suiteDF, err = os.ReadFile(e.s.Dockerfile); err != nil {
			return err
		}
	}
	// A build that returns one of these IDs reused the cache and built nothing.
	before, err := e.dc.Images(ctx)
	if err != nil {
		return err
	}
	const name = "Dockerfile.touchstone"
	for _, a := range agentsOf(e.s) {
		df := a.Dockerfile()
		tag := "touchstone/" + a.Name + ":" + shortHash(df)
		what := fmt.Sprintf("%s image (%s)", a.Name, a.CLI)
		id, err := e.build(ctx, before, what, tag, docker.Tar([]docker.File{{Path: name, Mode: 0o644, Data: []byte(df)}}), name, nil)
		if err != nil {
			return fmt.Errorf("building %s image: %w", a.Name, err)
		}
		if suiteDF != nil {
			ctxTar, err := docker.ContextTar(e.s.Dir, docker.File{Path: name, Mode: 0o644, Data: suiteDF})
			if err != nil {
				return err
			}
			// One tag per suite folder, so suites don't retag each other's images.
			suiteTag := "touchstone/" + a.Name + "-suite:" + shortHash(e.s.Dir)
			// The base tag names the agent Dockerfile's content, so it always means this image.
			what := fmt.Sprintf("suite image on %s (%s)", a.Name, displayPath(e.s.Dockerfile))
			if id, err = e.build(ctx, before, what, suiteTag, ctxTar, name, map[string]*string{"BASE": &tag}); err != nil {
				return fmt.Errorf("building suite dockerfile on the %s image: %w", a.Name, err)
			}
		}
		e.images[a.Name] = id
	}
	return nil
}

// build builds one image and prints one line about it: "using cached <what>" when the
// result is in before, else "building <what>" 3 seconds in or at the end, whichever is first.
func (e *evaluation) build(ctx context.Context, before map[string]bool, what, tag string, ctxTar []byte, dockerfile string, args map[string]*string) (string, error) {
	var once sync.Once
	say := func(verb string) { once.Do(func() { e.term.Printf("%s %s", verb, what) }) }
	slow := time.AfterFunc(3*time.Second, func() { say("building") })
	defer slow.Stop()
	id, err := e.dc.Build(ctx, tag, ctxTar, dockerfile, args)
	if err != nil {
		return "", err
	}
	if before[id] {
		say("using cached")
	} else {
		say("building")
	}
	return id, nil
}

type job struct {
	c suite.Case
	t suite.Target
	n int
}

type cell struct{ caseID, target string }

func (e *evaluation) run(ctx context.Context) int {
	if err := e.prepare(); err != nil {
		fmt.Fprintf(e.o.Stderr, "touchstone: %v\n", err)
		return 2
	}
	if err := e.buildImages(ctx); err != nil {
		fmt.Fprintf(e.o.Stderr, "touchstone: %v\n", err)
		return 2
	}
	if err := e.makeDir(); err != nil {
		fmt.Fprintf(e.o.Stderr, "touchstone: %v\n", err)
		return 2
	}

	jobs := make(chan job)
	var mu sync.Mutex
	results := map[cell][]report.RunResult{}
	var wg sync.WaitGroup
	for range Parallel {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				r, finished := e.runOne(ctx, j)
				if !finished {
					continue
				}
				mu.Lock()
				k := cell{j.c.ID, j.t.String()}
				results[k] = append(results[k], r)
				mu.Unlock()
				e.term.Run(j.c.ID, j.t.String(), r)
			}
		}()
	}
dispatch:
	for _, c := range e.s.Cases {
		for _, t := range e.s.Targets {
			for n := 1; n <= e.s.Runs; n++ {
				select {
				case jobs <- job{c, t, n}:
				case <-ctx.Done():
					break dispatch
				}
			}
		}
	}
	close(jobs)
	wg.Wait()
	return e.finish(results, ctx.Err() != nil)
}

// finish aggregates, writes results.json and report.html, prints the summary, and returns the exit code.
func (e *evaluation) finish(results map[cell][]report.RunResult, interrupted bool) int {
	res := &report.Results{StartedAt: e.start.Format(time.RFC3339), FinishedAt: time.Now().UTC().Format(time.RFC3339), Passed: true}
	errored := false
	var targets []string
	for _, t := range e.s.Targets {
		targets = append(targets, t.String())
	}
	for _, c := range e.s.Cases {
		cr := report.CaseResult{ID: c.ID}
		for _, t := range targets {
			runs := results[cell{c.ID, t}]
			slices.SortFunc(runs, func(a, b report.RunResult) int { return a.N - b.N })
			tr := report.TargetResult{Target: t, Runs: e.s.Runs, MinPasses: e.s.MinPasses, Results: runs}
			if tr.Results == nil {
				tr.Results = []report.RunResult{}
			}
			for _, r := range runs {
				switch r.Status {
				case report.Pass:
					tr.Passes++
				case report.Error:
					errored = true
				}
			}
			tr.Passed = tr.Passes >= tr.MinPasses
			res.Passed = res.Passed && tr.Passed
			cr.Targets = append(cr.Targets, tr)
		}
		res.Cases = append(res.Cases, cr)
	}
	res.Passed = res.Passed && !interrupted
	reportPath := filepath.Join(e.dir, "report.html")
	e.write(filepath.Join(e.dir, "results.json"), report.JSON(res))
	e.write(reportPath, report.HTML(res, e.o.SuitePath, targets, time.Since(e.start).Milliseconds(), interrupted))
	e.term.Summary(res, targets, displayPath(reportPath), interrupted)
	switch {
	case interrupted || errored:
		return 2
	case !res.Passed:
		return 1
	}
	return 0
}

// makeDir creates the results folder, with a -2, -3, ... suffix if another eval of this
// suite started in the same second.
func (e *evaluation) makeDir() error {
	if err := os.MkdirAll(filepath.Dir(e.dir), 0o755); err != nil {
		return err
	}
	base := e.dir
	for i := 2; ; i++ {
		err := os.Mkdir(e.dir, 0o755)
		if !os.IsExist(err) {
			return err
		}
		e.dir = fmt.Sprintf("%s-%d", base, i)
	}
}

// write saves a result file, redacted.
func (e *evaluation) write(path string, data []byte) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
		err = os.WriteFile(path, e.red.Bytes(data), 0o644)
		if err == nil {
			return
		}
	}
	fmt.Fprintf(e.o.Stderr, "touchstone: cannot write %s\n", path)
}

// displayPath shows path relative to the working folder when that is shorter.
func displayPath(path string) string {
	if wd, err := os.Getwd(); err == nil {
		if rel, err := filepath.Rel(wd, path); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
	}
	return path
}
