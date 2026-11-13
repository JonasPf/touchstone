# touchstone

Test skills and MCP servers with real coding agents (Claude Code, OpenCode) and real models, locally or in CI.

## Specification

This project is specified in [`specs/`](specs/index.html): features with acceptance criteria, architecture decision records (ADRs), a UI mock of the HTML report, and ideas for later.
View it locally with `mise run spec`.

The spec and the code are kept in sync: every change to behavior updates the
spec in the same commit. When they disagree, the spec is the source of truth —
fix the code, or, if the intent has changed, update the spec first. Read the
relevant spec pages before changing behavior.

## Usage

```sh
touchstone validate          # check ./touchstone.yaml
touchstone run --runs 1      # run every case once on every target: a cheap first check
touchstone run               # full eval: every case `runs` times; needs Docker
```

The [`touchstone` skill](skill/README.md) helps write a suite for your skill or MCP server. Copy `skill/touchstone/` into your agent's skills folder.

Add `.touchstone/` to your `.gitignore`; touchstone writes eval results there.
