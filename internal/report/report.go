// Package report writes an eval's results: terminal output, results.json, and report.html.
package report

import (
	_ "embed"
	"encoding/json"
	"strings"

	"touchstone/internal/transcript"
)

// Run statuses.
const (
	Pass  = "pass"
	Fail  = "fail"
	Error = "error"
)

// Results is the content of results.json.
type Results struct {
	StartedAt  string       `json:"started_at"`
	FinishedAt string       `json:"finished_at"`
	Passed     bool         `json:"passed"`
	Cases      []CaseResult `json:"cases"`
}

// CaseResult holds one case's results per target.
type CaseResult struct {
	ID      string         `json:"id"`
	Targets []TargetResult `json:"targets"`
}

// TargetResult is one cell of the case x target matrix.
type TargetResult struct {
	Target    string      `json:"target"`
	Passed    bool        `json:"passed"`
	Passes    int         `json:"passes"`
	Runs      int         `json:"runs"`
	MinPasses int         `json:"min_passes"`
	Results   []RunResult `json:"results"`
}

// RunResult is one run of a case on a target.
type RunResult struct {
	N            int           `json:"n"`
	Status       string        `json:"status"`
	Reason       string        `json:"reason"`
	DurationMS   int64         `json:"duration_ms"`
	InputTokens  *int64        `json:"input_tokens"`
	OutputTokens *int64        `json:"output_tokens"`
	Checks       []CheckResult `json:"checks"`

	// For report.html only.
	Transcript []transcript.Event `json:"-"`
	Diff       string             `json:"-"`
}

// CheckResult is one check of a run.
type CheckResult struct {
	Type     string   `json:"type"`
	Value    string   `json:"value"`
	Passed   bool     `json:"passed"`
	ExitCode *int     `json:"exit_code,omitempty"`
	PPass    *float64 `json:"p_pass,omitempty"`
}

// Failed counts the cells that did not pass, and all cells.
func (r *Results) Failed() (failed, cells int) {
	for _, c := range r.Cases {
		for _, t := range c.Targets {
			cells++
			if !t.Passed {
				failed++
			}
		}
	}
	return failed, cells
}

// JSON returns results.json.
func JSON(r *Results) []byte {
	data, _ := json.MarshalIndent(r, "", "  ") // plain data always marshals
	return append(data, '\n')
}

//go:embed report.html
var page string

type htmlRun struct {
	RunResult
	Transcript []transcript.Event `json:"transcript"`
	Diff       string             `json:"diff"`
}

type htmlCell struct {
	TargetResult
	Results []htmlRun `json:"results"`
}

type htmlCase struct {
	ID      string     `json:"id"`
	Targets []htmlCell `json:"targets"`
}

type htmlData struct {
	Results
	Cases       []htmlCase `json:"cases"`
	Suite       string     `json:"suite"`
	TargetNames []string   `json:"target_names"`
	DurationMS  int64      `json:"duration_ms"`
	Interrupted bool       `json:"interrupted"`
}

// HTML returns the self-contained report page.
func HTML(r *Results, suitePath string, targets []string, durationMS int64, interrupted bool) []byte {
	d := htmlData{Results: *r, Suite: suitePath, TargetNames: targets, DurationMS: durationMS, Interrupted: interrupted}
	for _, c := range r.Cases {
		hc := htmlCase{ID: c.ID}
		for _, t := range c.Targets {
			cell := htmlCell{TargetResult: t, Results: []htmlRun{}}
			for _, run := range t.Results {
				cell.Results = append(cell.Results, htmlRun{RunResult: run, Transcript: run.Transcript, Diff: run.Diff})
			}
			hc.Targets = append(hc.Targets, cell)
		}
		d.Cases = append(d.Cases, hc)
	}
	// json.Marshal escapes <, > and &, so the data cannot end the script element.
	data, _ := json.Marshal(d)
	return []byte(strings.Replace(page, "__TOUCHSTONE_DATA__", string(data), 1))
}
