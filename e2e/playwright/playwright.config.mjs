import { defineConfig } from "@playwright/test";

// Run by e2e/report_test.go (REPORT_HTML: a report written by a real eval) and
// e2e/site_test.go (SITE_URL: the built website on a local server).
export default defineConfig({
  testDir: ".",
  reporter: "list",
  use: { browserName: "chromium", offline: true },
});
