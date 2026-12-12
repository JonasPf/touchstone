#!/usr/bin/env node
import { McpServer } from "@modelcontextprotocol/sdk/server/mcp.js";
import { StdioServerTransport } from "@modelcontextprotocol/sdk/server/stdio.js";
import { z } from "zod";

const issues = [
  { number: 1, title: "Login fails on Safari", status: "open", comments: ["Seen on Safari 19."] },
  { number: 2, title: "Typo on pricing page", status: "closed", comments: [] },
  { number: 3, title: "Export to CSV drops the header row", status: "open", comments: [] },
];

const text = (value) => ({ content: [{ type: "text", text: JSON.stringify(value, null, 2) }] });

const server = new McpServer({ name: "issues", version: "1.2.0" });

server.tool(
  "list_issues",
  "List issues with the given status.",
  { status: z.enum(["open", "closed", "all"]).default("open") },
  async ({ status }) =>
    text(issues.filter((i) => status === "all" || i.status === status).map(({ number, title, status }) => ({ number, title, status }))),
);

server.tool("get_issue", "Get one issue with its comments.", { number: z.number().int() }, async ({ number }) => {
  const issue = issues.find((i) => i.number === number);
  return issue ? text(issue) : { content: [{ type: "text", text: `No issue #${number}` }], isError: true };
});

server.tool(
  "close_issue",
  "Close an issue, with an optional comment.",
  { number: z.number().int(), comment: z.string().optional() },
  async ({ number, comment }) => {
    const issue = issues.find((i) => i.number === number);
    if (!issue) return { content: [{ type: "text", text: `No issue #${number}` }], isError: true };
    issue.status = "closed";
    if (comment) issue.comments.push(comment);
    return text(issue);
  },
);

await server.connect(new StdioServerTransport());
