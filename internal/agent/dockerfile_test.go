package agent

import (
	"strings"
	"testing"
)

// The image Dockerfiles use the pins from versions.go.
func TestDockerfilesUsePins(t *testing.T) {
	for agent, want := range map[string][]string{
		"claude-code": {"@anthropic-ai/claude-code@" + claudeCodeVersion + "\n"},
		"opencode":    {"/v" + openCodeVersion + "/$asset", "sum=" + openCodeSHA256ARM64 + " ", "sum=" + openCodeSHA256X64 + " "},
	} {
		df := Get(agent).Dockerfile()
		for _, w := range want {
			if !strings.Contains(df, w) {
				t.Errorf("%s Dockerfile lacks %q:\n%s", agent, w, df)
			}
		}
	}
}
