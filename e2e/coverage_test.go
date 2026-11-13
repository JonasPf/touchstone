//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every acceptance criterion in specs/ is named by an e2e test, except the skill's
// AC-SKILL-* criteria: the skill is a separate product, checked by mise run skill:check.
func TestEveryACIsCovered(t *testing.T) {
	ids := map[string]bool{}
	_ = filepath.WalkDir("../specs", func(path string, d os.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, ".html") {
			for _, m := range regexp.MustCompile(`id="(AC-[A-Z]+-\d+)"`).FindAllStringSubmatch(readFile(t, path), -1) {
				ids[m[1]] = true
			}
		}
		return err
	})
	if len(ids) == 0 {
		t.Fatal("no acceptance criteria found in specs/")
	}
	var tests strings.Builder
	for _, pattern := range []string{"*_test.go", "playwright/*.spec.mjs"} {
		files, _ := filepath.Glob(pattern)
		for _, f := range files {
			if !strings.HasSuffix(f, "coverage_test.go") {
				tests.WriteString(readFile(t, f))
			}
		}
	}
	for id := range ids {
		if !strings.HasPrefix(id, "AC-SKILL-") && !regexp.MustCompile(regexp.QuoteMeta(id)+`\b`).MatchString(tests.String()) {
			t.Errorf("%s is not named by any e2e test", id)
		}
	}
}
