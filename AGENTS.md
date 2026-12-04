# touchstone — Agent Guide

touchstone is a Go command-line tool that tests skills and MCP servers with real coding agents (Claude Code, OpenCode 2, Codex) and real models. Each run happens in its own hardened Docker container. See [`specs/index.html`](specs/index.html).

The repo also holds a separate product, the `touchstone` skill in `skill/`. It uses touchstone only through its commands, the suite format, and `results.json`; touchstone's code and tests must not depend on it (ADR 0006).

## Build, run, lint, test

Tools, environment variables, and workflows are managed by mise (`mise.toml`); secrets by fnox (`fnox.toml`). Add tools to `[tools]`, non-secret env vars to `[env]`, and secrets with `fnox set` (never as plaintext in any committed file). Tasks that need secrets run their command via `fnox exec --`. Don't add `.env` files, `mise.local.toml`, other version managers, task runners, or secret managers. The tasks below are defined in `mise.toml`, as the spec's Developer workflow section describes.

| Task | Command | Notes |
|------|---------|-------|
| **Setup** | `mise install` | Run after cloning and when `[tools]` changes. |
| **Build** | `mise run build` | Builds the `touchstone` binary. |
| **Run** | `mise run run -- <args>` | Runs the binary from source. |
| **Lint** | `mise run lint` | |
| **Test** | `mise run test` | Unit tests. |
| **E2E** | `mise run e2e` | Needs Docker. Stub agents and a fake OpenRouter; no model keys. Also checks the website and a GoReleaser snapshot build. |
| **Smoke** | `mise run smoke` | Real agents and models; keys from fnox; costs money. Runs touchstone's smoke suite. Run before releases that change an agent version. Not part of `check`. |
| **Skill check** | `mise run skill:check` | Validates the skill's suite and its AC coverage. Part of `check`. |
| **Skill smoke** | `mise run skill:smoke` | Runs the skill's suite with real agents; keys from fnox; costs money. Not part of `check`. |
| **Bump agents** | `mise run bump-agents` | Pins the latest Claude Code, OpenCode 2, and Codex; if a pin changed, runs `check` and `smoke` (costs money). |
| **Check** | `mise run check` | Build, lint, test, e2e, skill:check. The pre-commit gate. |
| **Spec** | `mise run spec` | Serves `./specs` at `http://localhost:8000`. |
| **Site build** | `mise run site:build` | Builds the website (`site/` plus `specs/` as `spec/`) into `bin/site/`. |
| **Site** | `mise run site` | Builds the website and serves it at `http://localhost:8001`. |

### Before committing

After every change, and **before committing**, these must all run successfully:

```sh
mise run check
```

Do not commit if any of them fail. Fix the change (or the tests) until all
of them pass.

**Never skip, disable, or exit tests early to make a run pass.** Do not add
skips, `t.Skip`, `xfail`, `.only`/`.skip`, early returns, commented-out
assertions, or loosened checks to get green. A test must be free to fail when
there is a legitimate reason — a failing test is signal, not an obstacle.
Investigate and fix the underlying cause (in the code or, if the test itself is
genuinely wrong, in the test with a clear reason) rather than suppressing it.

## Develop with TDD

Use test-driven development. Before changing behavior, write a test that
captures the intended behavior and watch it fail (red), then make the change to
turn it green, then refactor while keeping it green. Because the spec requires every `AC-*` in `specs/` to be covered by an e2e test that names its ID, new or changed acceptance criteria should get their tests written first.

## Build less

Build only what the spec asks for. Do not add features, settings, options, or
abstractions the spec doesn't require; if one seems needed, propose it as a
spec change instead. When the spec leaves a detail open, pick one sensible
default rather than making it configurable. Prefer the simplest code that
satisfies the acceptance criteria, and delete code that is no longer needed.
If a spec item would take far more code than expected, propose a smaller
alternative before building it.

Keep one source for each piece of knowledge (a rule, constant, or schema) and
reuse it instead of copying it. For code that only looks similar, wait until
the third repetition before extracting it; a little duplication is cheaper
than the wrong abstraction.

## Keep specs and code in sync

The specification in [`specs/`](specs/index.html) and the code are two views of
the same system and must not diverge. **Every change to behavior must be
reflected in the specs in the same change** — update the relevant spec
document(s) alongside the code, including the acceptance criteria (`AC-*`) that the e2e tests cover. Each fact lives on one spec page:
change it there, and link to it from other pages rather than copying it.
Every spec page loads `specs/nav.js`; when you add, rename, or remove a page, update the page list in that file.

**The spec has priority unless explicitly stated otherwise.** When the code and
the spec disagree, treat the spec as the source of truth and bring the code into
line with it — unless the task explicitly says the spec is wrong and should be
changed to match new intent. In that case, change the spec first, then make the
code conform.
