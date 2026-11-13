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
  expect(NARROW.length).toBe(5);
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
