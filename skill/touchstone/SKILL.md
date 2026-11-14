---
name: touchstone
description: Write a touchstone eval suite (touchstone.yaml and fixture folders) that tests an agent skill or an MCP server with real coding agents. Use when the user asks to write, add, improve, or run evals or tests for a skill or an MCP server, or mentions touchstone.yaml.
---

# Write touchstone evals

touchstone runs each case of a suite on real coding agents (Claude Code, OpenCode) and real models, each run in its own Docker container, and checks the outcome. You write the suite. The author decides when it runs, because every run costs model money.

## Steps

1. **Find what to test.** A skill is a folder with a `SKILL.md`; its name is the `name:` in the front matter. An MCP server is started by a command (stdio) or reached by a URL. Read the skill or the server's code and docs to learn its main behaviors. If it is unclear which skill or server to test, ask.
2. **Pick targets.** A target is `agent:model`; agents are `claude-code` and `opencode` (opencode models are `provider/model`, e.g. `openrouter/qwen/qwen3-coder`). If the author named none, propose `claude-code:claude-sonnet-5-5`, write the suite with it, and ask the author to confirm or change `targets`.
3. **Write the suite.** Put `touchstone.yaml` at the root of the author's repo and fixture folders under `evals/fixtures/<name>/`. Follow the rules and format below.
4. **Validate.** Run `touchstone validate` and fix every error it lists, until it prints `ok`.
5. **Ask before running.** Unless the author's request already asked you to run the eval, ask: "Run the eval now? It starts real model runs and costs money." Then stop and wait.
6. **Run on yes.** Run `touchstone run`. Read the newest `.touchstone/results/*/results.json`.
7. **Report.** For each failing case, say which checks failed and whether the case or the author's skill or server looks wrong; the run's `transcript.jsonl` and `diff.patch` show what the agent did. If `touchstone run` exits before any run (exit code 2, e.g. Docker or a key is missing), quote its error. Never say a case passed unless `results.json` says so.
8. **Ask again before each further run.**

## Limits

- Edit only `touchstone.yaml` and fixture folders. Never change the author's skill or server, even to fix a failing case; suggest the change instead.
- Never start `touchstone run` without a yes from the author, each time. A request that says to run the eval is a yes for one run.
- Suggest adding `.touchstone/` to `.gitignore`; touchstone writes results there.

## Rules for the suite

- Each skill gets two trigger cases: one whose prompt should make the agent load it (`skill_loaded`) and one with a nearby but unrelated task that should not (`skill_not_loaded`).
- Each MCP server gets the same pair with `mcp_called` and `mcp_not_called`.
- Each main behavior gets a regression case that checks the outcome.
- Use a `command` check when a command can decide (a file exists, has the right content, tests pass). Use a `rubric` only for what a command can't see, such as the wording of the answer.
- Write prompts the way a user would; don't name the skill or tool unless users would.
- Runs are non-interactive: the prompt is the only thing the user says, so a run that reaches a question from the skill ends there. For each case where the skill or server makes the agent ask the user something, add `replies` that answer each question in the order it is asked, with the answers that lead to the behavior the case checks. Take `when` from the wording of the question in the skill. A case that tests that the agent asks, and nothing after it, needs no `replies`; check the question with a `rubric`.

## Format

```yaml
skills: [./my-skill]            # skill folders, relative to touchstone.yaml
mcp:                            # MCP servers; each has exactly one of command or url
  - name: weather
    command: [npx, -y, weather-mcp]
    env: { WEATHER_KEY: "${WEATHER_KEY}" }   # ${NAME} comes from the host env
  - name: docs
    url: https://example.com/mcp
    headers: { Authorization: "Bearer ${DOCS_TOKEN}" }
targets: [claude-code:claude-sonnet-5-5]
runs: 3          # optional: runs per case per target (default 3)
min_passes: 2    # optional: passing runs a case needs (default 2)
timeout: 10m     # optional: per run
dockerfile: evals/Dockerfile   # optional: extra image layers; starts with ARG BASE / FROM $BASE
cases:
  - id: csv-to-json             # lowercase letters, digits, -
    prompt: Convert data.csv to data.json, one object per row.
    workspace: evals/fixtures/csv   # optional: copied in as the starting folder
    replies:                        # optional: answers to questions the agent asks the user
      - when: which delimiter       # optional regex on the question, ignoring case
        say: comma                  # the answer; for a multiple-choice question, an option label
    checks:
      - skill_loaded: csv-tools
      - command: test -f data.json
      - command: python -c "import json; assert len(json.load(open('data.json'))) == 3"
  - id: no-trigger
    prompt: Rename foo.py to bar.py.
    workspace: evals/fixtures/python
    checks:
      - skill_not_loaded: csv-tools
      - command: test -f bar.py
```

Checks, each a one-key map:

| Check | Passes when |
|---|---|
| `command: <shell>` | It exits 0, run with `sh -c` in the workspace after the agent stops (60 s limit). |
| `skill_loaded: <skill>` / `skill_not_loaded: <skill>` | The agent loaded / did not load the skill. |
| `mcp_called: <server>[.<tool>]` / `mcp_not_called: ...` | The agent called / did not call that tool, or any tool of the server. |
| `rubric: <statement>` | The judge decides the statement is true of the final answer and workspace diff. Needs `OPENROUTER_API_KEY`. |

Each question gets the first reply, in list order, that is unused and whose `when` matches (no `when` matches any question). A question no reply matches is not answered: a multiple-choice question is denied, and a plain question ends the run.

Write a rubric as one statement that is true or false: "The answer gives the temperature in °C", not "Is the answer good?".

Unknown fields are errors. Checks may name only skills and servers the suite defines. Paths must exist. Runs have Node, Python, `uv`, and git, so `npx` and `uvx` servers work without a `dockerfile`.
