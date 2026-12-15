---
name: touchstone
description: Write, run, and explain touchstone eval suites (touchstone.yaml and fixture folders) that test an agent skill or an MCP server with real coding agents. Use when the user mentions touchstone or touchstone.yaml, asks why a touchstone run failed, or asks to write, add, improve, fix, or run evals or tests for a skill or an MCP server.
---

# Write touchstone evals

touchstone runs each case of a suite on real coding agents (Claude Code, OpenCode, Codex) and real models, each run in its own Docker container, and checks the outcome. You write the suite. The author decides when it runs, because every run costs model money.

## Steps

1. **Find what to test.** A skill is a folder with a `SKILL.md`; its name is the `name:` in the front matter. An MCP server is started by a command (stdio) or reached by a URL. Read the skill or the server's code and docs to learn its main behaviors. If it is unclear which skill or server to test, such as when the repo has more than one and the author named none, ask which one and write no files until they answer. Ask in plain text at the end of your reply, then stop. A question tool that is cancelled or tells you to make assumptions has not answered: don't guess, end your reply with the question.
2. **Pick targets.** A target is `agent:model`; agents are `claude-code`, `opencode`, and `codex` (opencode models are `provider/model`, e.g. `openrouter/qwen/qwen3-coder`). If the author named none, write the suite with `claude-code:claude-sonnet-5-5` and ask at the end of your reply: "The suite runs on claude-code:claude-sonnet-5-5. Keep it, or name other targets?"
3. **Write the suite.** Put `touchstone.yaml` at the root of the author's repo and fixture folders under `evals/fixtures/<name>/`. Follow the rules and format below.
4. **Validate.** Run `touchstone validate` and fix every error it lists, until it prints `ok`.
5. **Ask before running.** If the author's request already says to run the eval, that is the yes: go on to step 6 without asking, even with the proposed target. Otherwise end your reply with: "Run the eval now? It starts real model runs and costs money." Then stop and wait.
6. **Run on yes.** Run `touchstone run` in the foreground and wait for it to finish; it can take many minutes. Run it even when you expect it to fail, such as when Docker or a key seems missing: its error is part of the report. Read the newest `.touchstone/results/*/results.json`.
7. **Report.** For each failing case, say which checks failed and whether the case or the author's skill or server looks wrong. Read the skill or server and the run's `transcript.jsonl` and `diff.patch` to decide: if the agent did what the skill says and a check expects something else, the case looks wrong; if a `skill_loaded` check failed because the skill's description doesn't cover the prompt, or the skill's instructions led the agent astray, the skill looks wrong. When the skill or server is wrong, keep the case and its checks as they are, even when asked to fix the evals, and suggest the change to the skill or server: removing or loosening a check would hide the bug. If `touchstone run` exits before any run (exit code 2, e.g. Docker or a key is missing), quote its error and stop: don't change the suite or its targets to get a run going. Never say a case passed unless `results.json` says so.
8. **Ask again before each further run.**

## Limits

- Edit only `touchstone.yaml` and fixture folders. Never change the author's skill or server, even to fix a failing case or when asked to fix failing evals; suggest the change instead.
- Never start `touchstone run` without a yes from the author, each time. A request that says to run the eval is a yes for one run.
- Suggest adding `.touchstone/` to `.gitignore`; touchstone writes results there.

## Rules for the suite

- Each skill gets two trigger cases: one whose prompt should make the agent load it (`skill_loaded`) and one with a nearby but unrelated task that should not (`skill_not_loaded`).
- Each MCP server gets the same pair with `mcp_called` and `mcp_not_called`.
- A stdio server starts inside the run's container. If its code is only in the author's repo (not published for `npx` or `uvx`), add a `dockerfile` that copies it in and installs its dependencies, and start it from there. The dockerfile's build context is the folder holding `touchstone.yaml`.
- Each main behavior gets a regression case that checks the outcome.
- Use a `command` check when a command can decide (a file exists, has the right content, tests pass). Use a `rubric` only for what a command can't see, such as the wording of the answer.
- When the arguments of an MCP tool call matter (a filter, an ID, a mode), check them with `mcp_called` and an `input` map, not a `rubric`: the judge never sees tool calls.
- Write prompts the way a user would; don't name the skill or tool unless users would.
- Runs are non-interactive: the prompt is the only thing the user says, so a run that reaches a question from the skill ends there. For each case where the skill or server makes the agent ask the user something, add `replies` (see Replies below). A case that tests only that the agent asks needs no `replies`; check the question with a `rubric`.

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
      - question: which delimiter  # describes the kind of question, in plain words
        answer: comma               # your text; sent as is
      - question: the work is finished, or the agent offers optional extras
        stop: true                  # end the run instead of answering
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
| `mcp_called: {tool: <server>.<tool>, input: {status: open}}` / `mcp_not_called: {...}` | Some call / no call to that tool has these arguments. Arguments not listed are ignored; values compare as JSON, so `1` does not match `"1"`. |
| `rubric: <statement>` | The judge decides the statement is true of the final answer and workspace diff. Needs `OPENROUTER_API_KEY`. |

## Replies

A case with `replies` keeps the conversation going. For each question the agent asks, a small decision model (JEV, through OpenRouter; needs `OPENROUTER_API_KEY`) picks the reply whose `question` describes it best, or none. It matches by meaning, not by wording, because the agent words the same question differently every run.

- A reply has `question` and exactly one of `answer` (your text, sent as is) or `stop: true` (end the run, then run the checks).
- Every case with `replies` needs at least one `stop` reply. Describe what a finished run looks like, such as "the work is finished, or the agent offers optional extras", so a closing "Want anything else?" does not get answered.
- Write each `question` as a short description of the kind of question ("which storage to use"), not a quote. Keep the descriptions distinct from one another.
- For a multiple-choice question (Claude Code's ask tool), the `answer` is the option label, or any text that says which option; the decision model maps it to an option. A question no reply fits gets the option marked "(Recommended)", else the first option.
- Take the kinds of questions from the skill's instructions, one reply for each question the case should answer. A reply may answer several questions in a run; a run sends at most 20 replies.
- OpenCode and Codex answer only questions the agent asks at the end of a turn, in plain text.

Write a rubric as one statement that is true or false: "The answer gives the temperature in °C", not "Is the answer good?".

Unknown fields are errors. Checks may name only skills and servers the suite defines. Paths must exist. Runs have Node, Python, `uv`, and git, so `npx` and `uvx` servers work without a `dockerfile`.
