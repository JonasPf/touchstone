package judge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGradeSendsOneNoulQuestion(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" {
			t.Errorf("auth header = %q", r.Header.Get("Authorization"))
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"id":"g","answers":{"rubric":{"type":"noul","noul":0.73}}}`))
	}))
	defer srv.Close()
	j := &Judge{URL: srv.URL, Key: "k"}
	p, err := j.Grade(context.Background(), State{Prompt: "p", FinalMessage: "f", WorkspaceDiff: "d"}, "Says hi")
	if err != nil || p != 0.73 {
		t.Fatalf("p=%v err=%v", p, err)
	}
	if got["model"] != Model {
		t.Errorf("model = %v", got["model"])
	}
	qs := got["questions"].(map[string]any)
	q := qs["rubric"].(map[string]any)
	if len(qs) != 1 || q["type"] != "noul" || q["instructions"] != "Says hi" {
		t.Errorf("questions = %v", qs)
	}
	st := got["state"].(map[string]any)
	if st["prompt"] != "p" || st["final_message"] != "f" || st["workspace_diff"] != "d" {
		t.Errorf("state = %v", st)
	}
}

func TestGradeRetriesTwiceThenFails(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Error(w, "down", http.StatusBadGateway)
	}))
	defer srv.Close()
	_, err := (&Judge{URL: srv.URL}).Grade(context.Background(), State{}, "x")
	if err == nil || calls != 3 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

func TestPickSendsOneChoiceQuestion(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"answers":{"pick":{"type":"choice","choice":"2","probabilities":{"1":0.1,"2":0.9}}}}`))
	}))
	defer srv.Close()
	i, p, err := (&Judge{URL: srv.URL, Key: "k"}).Pick(context.Background(), "Which color?", "Which description fits the question?", []string{"which color", "which size"})
	if err != nil || i != 1 || p != 0.9 {
		t.Fatalf("i=%d p=%v err=%v", i, p, err)
	}
	if got["model"] != Model || got["state"] != "Which color?" {
		t.Errorf("request = %v", got)
	}
	q := got["questions"].(map[string]any)["pick"].(map[string]any)
	crit := q["criteria"].(map[string]any)
	if q["type"] != "choice" || q["instructions"] != "Which description fits the question?" ||
		len(crit) != 2 || crit["1"] != "which color" || crit["2"] != "which size" {
		t.Errorf("question = %v", q)
	}
}

func TestPickRejectsAnUnknownChoice(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"answers":{"pick":{"type":"choice","choice":"9"}}}`))
	}))
	defer srv.Close()
	if _, _, err := (&Judge{URL: srv.URL}).Pick(context.Background(), "q", "i", []string{"a"}); err == nil {
		t.Fatal("want an error for a choice that is not an option")
	}
}
