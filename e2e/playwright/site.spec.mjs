// Playwright tests of the built website. e2e/site_test.go serves bin/site/ under
// /touchstone/ on a local server, as GitHub Pages does, and sets:
//   SITE_URL:          the site root, e.g. http://127.0.0.1:1234/touchstone/
//   SITE_PAGES:        JSON list of every page, relative to the root
//   SITE_NARROW_PAGES: JSON list of the landing page and the guides
import { test, expect } from "@playwright/test";

const SITE = process.env.SITE_URL;
const PAGES = JSON.parse(process.env.SITE_PAGES || "[]");
const NARROW = JSON.parse(process.env.SITE_NARROW_PAGES || "[]");

// The site is on a local server, so the browser must be online; requests to other hosts
// are recorded and aborted instead.
test.use({ offline: false });

// AC-SITE-5
test("AC-SITE-5: opening any site page requests nothing from other hosts", async ({ page }) => {
  expect(SITE, "SITE_URL must be set").toBeTruthy();
  expect(PAGES.length).toBeGreaterThan(5);
  const origin = new URL(SITE).origin;
  const foreign = [];
  await page.route((url) => url.origin !== origin, (route) => {
    foreign.push(route.request().url());
    return route.abort();
  });
  for (const p of PAGES) {
    const res = await page.goto(SITE + p, { waitUntil: "networkidle" });
    expect(res.status(), p).toBe(200);
  }
  expect(foreign).toEqual([]);
});

// AC-SITE-6
test("AC-SITE-6: at 375 px wide, neither the landing page nor any guide scrolls sideways", async ({ page }) => {
  expect(NARROW.length).toBe(7);
  await page.setViewportSize({ width: 375, height: 800 });
  for (const p of NARROW) {
    await page.goto(SITE + p, { waitUntil: "networkidle" });
    const { scroll, client } = await page.evaluate(() => ({
      scroll: document.documentElement.scrollWidth,
      client: document.documentElement.clientWidth,
    }));
    expect(scroll, `${p} is ${scroll}px wide in a ${client}px viewport`).toBeLessThanOrEqual(client);
  }
});

// AC-SITE-7
test("AC-SITE-7: the landing page names the four benefits", async ({ page }) => {
  await page.goto(SITE + "index.html");
  const why = page.locator("section#why");
  for (const h of [
    "Robust skills and MCP servers",
    "Ensure compatibility with agents and models",
    "Test new models on day one",
    "Business continuity, less lock-in",
  ]) {
    await expect(why.getByRole("heading", { name: h })).toHaveCount(1);
  }
});

// AC-SITE-8
for (const where of ["index.html", "docs/getting-started.html"]) {
test(`AC-SITE-8: the install tabs on ${where} show one line at a time, and all four without JavaScript`, async ({ page, browser }) => {
  await page.goto(SITE + where);
  const lines = page.locator(".install .panel pre");
  await expect(lines).toHaveCount(4);
  const visible = () => lines.evaluateAll((els) => els.filter((e) => e.offsetParent !== null).map((e) => e.textContent));
  expect(await visible()).toHaveLength(1);
  const tabs = page.locator(".install [role=tab]");
  await expect(tabs).toHaveCount(4);
  await tabs.nth(3).click();
  const shown = await visible();
  expect(shown).toHaveLength(1);
  expect(shown[0]).toContain("touchstone_linux_arm64.tar.gz");
  const plain = await browser.newContext({ javaScriptEnabled: false, offline: false });
  const p2 = await plain.newPage();
  await p2.goto(SITE + where);
  const n = await p2.locator(".install .panel pre").evaluateAll((els) => els.filter((e) => e.offsetParent !== null).length);
  expect(n).toBe(4);
  await plain.close();
});
}
