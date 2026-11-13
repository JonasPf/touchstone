package eval

import (
	"fmt"
	"strings"
	"testing"
)

func TestExitReason(t *testing.T) {
	var stderr strings.Builder
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&stderr, "line-%d\n", i)
	}
	got := exitReason(1, stderr.String(), "")
	if !strings.HasPrefix(got, "agent exited 1: line-30\nline-11\n") || strings.Contains(got, "line-10\n") {
		t.Errorf("got %q", got)
	}
	if got := exitReason(1, "", "invalid x-api-key"); got != "agent exited 1: invalid x-api-key" {
		t.Errorf("got %q", got)
	}
	if got := exitReason(2, "", ""); got != "agent exited 2: no error output" {
		t.Errorf("got %q", got)
	}
}
