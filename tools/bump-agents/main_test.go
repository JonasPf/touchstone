package main

import (
	"encoding/json"
	"go/format"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var releases = []release{
	{Tag: "v3.0.0"}, // a new major: not supported until touchstone moves to it
	{Tag: "process-daemon-v0.5.2"},
	{Tag: "v2.12.0", Draft: true},
	{Tag: "v2.11.0", Prerelease: true},
	{Tag: "v2.9.9"},
	{Tag: "v2.10.1"},
}

func TestNewestOpenCode2(t *testing.T) {
	got, err := newestOpenCode2(releases)
	if err != nil || got != "2.10.1" {
		t.Errorf("got %q, %v; want 2.10.1", got, err)
	}
	if _, err := newestOpenCode2([]release{{Tag: "v3.0.0"}}); err == nil {
		t.Error("want an error when there is no OpenCode 2 release")
	}
}

func TestLatest(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/@openai/codex/latest", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"name":"@openai/codex","version":"0.170.0"}`))
	})
	mux.HandleFunc("/@anthropic-ai/claude-code/latest", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"name":"@anthropic-ai/claude-code","version":"2.2.0"}`))
	})
	mux.HandleFunc("/repos/anomalyco/opencode/releases", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(releases)
	})
	mux.HandleFunc("/anomalyco/opencode/releases/download/v2.10.1/SHA256SUMS", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("aaa  opencode-darwin-arm64.zip\nbbb  opencode-linux-arm64.tar.gz\nccc  opencode-linux-x64-baseline.tar.gz\nddd  opencode-linux-x64.tar.gz\n"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	got, err := latest(sources{npm: srv.URL, githubAPI: srv.URL, github: srv.URL})
	want := pins{ClaudeCode: "2.2.0", Codex: "0.170.0", OpenCode: "2.10.1", OpenCodeSHA256ARM64: "bbb", OpenCodeSHA256X64: "ccc"}
	if err != nil || got != want {
		t.Errorf("got %+v, %v; want %+v", got, err, want)
	}
}

func TestRender(t *testing.T) {
	p := pins{ClaudeCode: "2.2.0", Codex: "0.170.0", OpenCode: "2.10.1", OpenCodeSHA256ARM64: "bbb", OpenCodeSHA256X64: "ccc"}
	src := render(p)
	formatted, err := format.Source(src)
	if err != nil || string(formatted) != string(src) {
		t.Fatalf("not gofmt'ed Go (%v):\n%s", err, src)
	}
	if got := parsePins(src); got != p {
		t.Errorf("parsePins(render(p)) = %+v, want %+v", got, p)
	}
	if !strings.Contains(string(src), "DO NOT EDIT") {
		t.Error("missing the generated-code marker")
	}
}
