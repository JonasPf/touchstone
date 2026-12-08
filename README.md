# touchstone

Test skills and MCP servers with real coding agents (Claude Code, OpenCode, Codex) and real models, locally or in CI.

- **Docs:** [`jonaspf.github.io/touchstone`](https://jonaspf.github.io/touchstone/) — install, getting started, writing cases, CI, and the `touchstone` skill.
- **Download:** [GitHub releases](https://github.com/JonasPf/touchstone/releases) for macOS and Linux.
- **License:** [MIT](LICENSE).

## Specification

This project is specified in [`specs/`](specs/index.html): features with acceptance criteria, architecture decision records (ADRs), UI mocks of the HTML report and the landing page, and ideas for later.
View it locally with `mise run spec`.

The spec and the code are kept in sync: every change to behavior updates the
spec in the same commit. When they disagree, the spec is the source of truth —
fix the code, or, if the intent has changed, update the spec first. Read the
relevant spec pages before changing behavior.
