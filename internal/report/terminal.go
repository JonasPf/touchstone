package report

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

// Terminal prints run lines and the final summary.
type Terminal struct {
	mu      sync.Mutex
	w       io.Writer
	color   bool
	caseW   int
	targetW int
}

// NewTerminal prints to w, with colors only when w is a terminal.
func NewTerminal(w io.Writer, caseIDs, targets []string) *Terminal {
	t := &Terminal{w: w, color: isTerminal(w)}
	for _, c := range caseIDs {
		t.caseW = max(t.caseW, len(c))
	}
	for _, tg := range targets {
		t.targetW = max(t.targetW, len(tg))
	}
	return t
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

const (
	green  = "32"
	red    = "31"
	yellow = "33"
)

func (t *Terminal) paint(code, s string) string {
	if !t.color {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

// Printf prints a plain line.
func (t *Terminal) Printf(format string, args ...any) {
	t.mu.Lock()
	defer t.mu.Unlock()
	fmt.Fprintf(t.w, format+"\n", args...)
}

// Run prints the line for one finished run.
func (t *Terminal) Run(caseID, target string, r RunResult) {
	mark := map[string]string{Pass: t.paint(green, "✓"), Fail: t.paint(red, "✗"), Error: t.paint(yellow, "!")}[r.Status]
	line := fmt.Sprintf("%s %-*s  %-*s  #%d  %s", mark, t.caseW, caseID, t.targetW, target, r.N, Duration(time.Duration(r.DurationMS)*time.Millisecond))
	if r.Reason != "" {
		first, _, _ := strings.Cut(r.Reason, "\n")
		line += "  " + first
	}
	t.Printf("%s", line)
}

// Summary prints the case x target table and the final line.
func (t *Terminal) Summary(r *Results, targets []string, reportPath string, interrupted bool) {
	rows := [][]string{append([]string{"case"}, targets...)}
	for _, c := range r.Cases {
		row := []string{c.ID}
		for _, tr := range c.Targets {
			row = append(row, fmt.Sprintf("%d/%d %s", tr.Passes, tr.Runs, map[bool]string{true: "pass", false: "FAIL"}[tr.Passed]))
		}
		rows = append(rows, row)
	}
	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for i, cell := range row {
			widths[i] = max(widths[i], len([]rune(cell)))
		}
	}
	var b strings.Builder
	for ri, row := range rows {
		for i, cell := range row {
			pad := strings.Repeat(" ", widths[i]-len([]rune(cell)))
			if ri > 0 && i > 0 {
				cell = t.paint(map[bool]string{true: green, false: red}[strings.HasSuffix(cell, "pass")], cell)
			}
			if i < len(row)-1 {
				cell += pad + "  "
			}
			b.WriteString(cell)
		}
		b.WriteString("\n")
	}
	failed, cells := r.Failed()
	var last string
	switch {
	case interrupted:
		last = t.paint(yellow, "STOPPED") + fmt.Sprintf("  interrupted; results for finished runs  →  %s", reportPath)
	case r.Passed:
		last = t.paint(green, "PASS") + fmt.Sprintf("  %d of %d passed  →  %s", cells, cells, reportPath)
	default:
		last = t.paint(red, "FAIL") + fmt.Sprintf("  %d of %d failed  →  %s", failed, cells, reportPath)
	}
	t.Printf("%s\n%s", b.String(), last)
}

// Duration formats d as 41s, 6m 12s, or 1h 3m.
func Duration(d time.Duration) string {
	s := int(d.Round(time.Second).Seconds())
	switch {
	case s >= 3600:
		return fmt.Sprintf("%dh %dm", s/3600, s%3600/60)
	case s >= 60:
		return fmt.Sprintf("%dm %ds", s/60, s%60)
	default:
		return fmt.Sprintf("%ds", s)
	}
}
