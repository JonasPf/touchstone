# touchstone skill

A skill that writes a [touchstone](../README.md) suite for your skill or MCP server, and runs it when you say so.

**Install:** copy `touchstone/` into your agent's skills folder (for example `~/.claude/skills/` or `~/.config/opencode/skills/`). It needs the `touchstone` CLI on your `PATH`.

**Test:** `mise run skill:check` (free) and `mise run skill:smoke` (real agents, costs money). Spec: [`specs/features/eval-skill.html`](../specs/features/eval-skill.html).
