# issues-mcp

An MCP server for a small issue tracker. It speaks stdio.

Not published yet. Run it from this repo:

```sh
npm install
node src/index.js
```

## Tools

| Tool | Arguments | Does |
|------|-----------|------|
| `list_issues` | `status`: `open`, `closed`, or `all` (default `open`) | Lists issues with that status. |
| `get_issue` | `number` (integer) | Returns one issue with its comments. |
| `close_issue` | `number` (integer), `comment` (optional) | Closes the issue, adding the comment if given. |
