// Package judge grades rubric checks with JEV through OpenRouter's Decisions API.
package judge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Model is the pinned JEV version.
const Model = "typesafe/jev-1.14"

// DefaultURL is OpenRouter's Decisions endpoint.
const DefaultURL = "https://openrouter.ai/api/alpha/decisions"

// KeyEnv names the host env var holding the OpenRouter key.
const KeyEnv = "OPENROUTER_API_KEY"

// URLEnv names the host env var that overrides DefaultURL (used by e2e tests).
const URLEnv = "TOUCHSTONE_JUDGE_URL"

// Attempts is how often a call is tried before the run errors.
const Attempts = 3

// Judge calls the Decisions API.
type Judge struct {
	URL   string
	Key   string
	Retry time.Duration // pause before each retry
}

// State is what the judge sees of a run.
type State struct {
	Prompt        string `json:"prompt"`
	FinalMessage  string `json:"final_message"`
	WorkspaceDiff string `json:"workspace_diff"`
}

type question struct {
	Type         string `json:"type"`
	Instructions string `json:"instructions"`
}

type request struct {
	Model     string              `json:"model"`
	State     State               `json:"state"`
	Questions map[string]question `json:"questions"`
}

// questionID is the id of the one question in each request.
const questionID = "rubric"

// Grade returns p_pass: the probability JEV gives that the run meets rubric.
func (j *Judge) Grade(ctx context.Context, state State, rubric string) (float64, error) {
	body, err := json.Marshal(request{Model: Model, State: state,
		Questions: map[string]question{questionID: {Type: "noul", Instructions: rubric}}})
	if err != nil {
		return 0, err
	}
	var lastErr error
	for attempt := range Attempts {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-time.After(j.Retry * time.Duration(attempt)):
			}
		}
		p, err := j.call(ctx, body)
		if err == nil {
			return p, nil
		}
		lastErr = err
	}
	return 0, fmt.Errorf("judge failed %d times: %w", Attempts, lastErr)
}

func (j *Judge) call(ctx context.Context, body []byte) (float64, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, j.URL, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+j.Key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, err
	}
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("HTTP %d: %s", resp.StatusCode, bytes.TrimSpace(data))
	}
	var out struct {
		Answers map[string]struct {
			Type string   `json:"type"`
			Noul *float64 `json:"noul"`
		} `json:"answers"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return 0, fmt.Errorf("bad response: %w", err)
	}
	a, ok := out.Answers[questionID]
	if !ok || a.Type != "noul" || a.Noul == nil {
		return 0, fmt.Errorf("response has no noul answer: %s", bytes.TrimSpace(data))
	}
	return *a.Noul, nil
}
