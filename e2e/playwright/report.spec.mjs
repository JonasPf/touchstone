// Playwright tests of report.html. e2e/report_test.go writes the report with a real eval of
// this suite (2 runs each, on two targets):
//   forecast: replays weather-forecast; checks mcp_called weather.forecast and a rubric judged 0.3
//   files:    creates bar.py; checks command test -f bar.py
import { test, expect } from "@playwright/test";

const REPORT = process.env.REPORT_HTML;
const TARGETS = ["claude-code:stub-model", "opencode:openrouter/qwen3-coder"];
const CASES = ["forecast", "files"];

test.beforeEach(async ({ page }) => {
  expect(REPORT, "REPORT_HTML must be set").toBeTruthy();
  page.nonFileRequests = [];
  page.on("request", (r) => { if (!r.url().startsWith("file://")) page.nonFileRequests.push(r.url()); });
  await page.goto("file://" + REPORT);
});

function cell(page, caseId, target) {
  return page.locator(`td.cell[data-case="${caseId}"][data-target="${target}"]`);
}

// AC-RESULT-7
test("AC-RESULT-7: opened from file:// with the network off, it shows all cases, runs, transcripts, and diffs", async ({ page }) => {
  await expect(page.locator("#badge")).toHaveText("FAIL");
  for (const t of TARGETS) await expect(page.locator("#matrix th", { hasText: t })).toBeVisible();
  for (const c of CASES) {
    await expect(page.locator("#matrix th", { hasText: c })).toBeVisible();
    for (const t of TARGETS) {
      await cell(page, c, t).click();
      const runs = page.locator("#detail details.run");
      await expect(runs).toHaveCount(2);
      for (const run of await runs.all()) {
        await run.locator("summary").first().click();
        await expect(run.locator(".transcript .ev").first()).toBeVisible();
        await expect(run.locator("pre.workspace-diff")).toBeVisible();
      }
    }
  }
  await cell(page, "files", TARGETS[0]).click();
  const run = page.locator("#detail details.run").first();
  await run.locator("summary").first().click();
  await expect(run.locator("pre.workspace-diff")).toContainText("+++ b/bar.py");
  expect(page.nonFileRequests).toEqual([]);
});

// AC-RESULT-8
test("AC-RESULT-8: clicking a cell lists its runs with each check's result", async ({ page }) => {
  const c = cell(page, "forecast", TARGETS[1]);
  await expect(c).toHaveText("0/2 FAIL");
  await expect(c).toHaveClass(/fail/);
  await c.click();
  await expect(c).toHaveClass(/selected/);
  await expect(page.locator("#detail h2")).toContainText(`forecast · ${TARGETS[1]}`);
  const runs = page.locator("#detail details.run");
  await expect(runs).toHaveCount(2);
  const first = runs.first();
  await first.locator("summary").first().click();
  await expect(first.locator("li.check.pass")).toContainText("mcp_called: weather.forecast");
  await expect(first.locator("li.check.fail")).toContainText("rubric: p=0.3");
  await expect(first.locator("li.check.fail")).toContainText("p_pass 0.30");

  const passing = cell(page, "files", TARGETS[0]);
  await expect(passing).toHaveText("2/2 pass");
  await passing.click();
  await expect(page.locator("#detail details.run")).toHaveCount(2);
  await expect(page.locator("#detail details.run").first().locator("li.check.pass")).toContainText("command: test -f bar.py");
});

// AC-RESULT-9
test("AC-RESULT-9: expanding a run shows its transcript with tool calls collapsed, and its diff", async ({ page }) => {
  await cell(page, "forecast", TARGETS[0]).click();
  const run = page.locator("#detail details.run").first();
  await expect(run.locator(".transcript")).toBeHidden();
  await run.locator("summary").first().click();
  await expect(run.locator(".ev.message").first()).toHaveText("user: replay weather-forecast");
  await expect(run.locator(".ev.message").last()).toContainText("assistant: It's 5°C and overcast in Oslo.");
  const call = run.locator(".ev.tool-call details");
  await expect(call.locator("summary")).toContainText('tool_call weather.forecast {"city":"Oslo","days":1}');
  await expect(call).not.toHaveAttribute("open", "");
  await expect(call.locator("span")).toBeHidden();
  await call.locator("summary").click();
  await expect(call.locator("span")).toContainText('result: {"temp_c": 5, "sky": "overcast"}');
  await expect(run.locator("pre.workspace-diff")).toHaveText("(no changes)");
});
