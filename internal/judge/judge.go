// Package judge grades rubric checks with JEV through OpenRouter's Decisions API.
package judge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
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
	Type         string            `json:"type"`
	Instructions string            `json:"instructions"`
	Criteria     map[string]string `json:"criteria,omitempty"` // choice only: option id -> description
}

type request struct {
	Model     string              `json:"model"`
	State     any                 `json:"state"`
	Questions map[string]question `json:"questions"`
}

type answer struct {
	Type          string             `json:"type"`
	Noul          *float64           `json:"noul"`
	Choice        string             `json:"choice"`
	Probabilities map[string]float64 `json:"probabilities"`
}

// ask sends one question, retrying failed calls, and returns its answer.
func (j *Judge) ask(ctx context.Context, state any, id string, q question) (answer, error) {
	body, err := json.Marshal(request{Model: Model, State: state, Questions: map[string]question{id: q}})
	if err != nil {
		return answer{}, err
	}
	var lastErr error
	for attempt := range Attempts {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return answer{}, ctx.Err()
			case <-time.After(j.Retry * time.Duration(attempt)):
			}
		}
		a, err := j.call(ctx, body, id)
		if err == nil {
			return a, nil
		}
		lastErr = err
	}
	return answer{}, fmt.Errorf("judge failed %d times: %w", Attempts, lastErr)
}

// Grade returns p_pass: the probability JEV gives that the run meets rubric.
func (j *Judge) Grade(ctx context.Context, state State, rubric string) (float64, error) {
	a, err := j.ask(ctx, state, "rubric", question{Type: "noul", Instructions: rubric})
	if err != nil {
		return 0, err
	}
	if a.Type != "noul" || a.Noul == nil {
		return 0, fmt.Errorf("judge failed: response has no noul answer")
	}
	return *a.Noul, nil
}

// Pick returns the index of the option JEV picks for state, and its probability. Each option
// describes one choice; instructions is the question.
func (j *Judge) Pick(ctx context.Context, state, instructions string, options []string) (int, float64, error) {
	crit := make(map[string]string, len(options))
	for i, o := range options {
		crit[strconv.Itoa(i+1)] = o
	}
	a, err := j.ask(ctx, state, "pick", question{Type: "choice", Instructions: instructions, Criteria: crit})
	if err != nil {
		return 0, 0, err
	}
	i, convErr := strconv.Atoi(a.Choice)
	if a.Type != "choice" || convErr != nil || i < 1 || i > len(options) {
		return 0, 0, fmt.Errorf("judge failed: response has no valid choice (%q)", a.Choice)
	}
	return i - 1, a.Probabilities[a.Choice], nil
}

func (j *Judge) call(ctx context.Context, body []byte, id string) (answer, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, j.URL, bytes.NewReader(body))
	if err != nil {
		return answer{}, err
	}
	req.Header.Set("Authorization", "Bearer "+j.Key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return answer{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return answer{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return answer{}, fmt.Errorf("HTTP %d: %s", resp.StatusCode, bytes.TrimSpace(data))
	}
	var out struct {
		Answers map[string]answer `json:"answers"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return answer{}, fmt.Errorf("bad response: %w", err)
	}
	a, ok := out.Answers[id]
	if !ok {
		return answer{}, fmt.Errorf("response has no answer %q: %s", id, bytes.TrimSpace(data))
	}
	return a, nil
}
