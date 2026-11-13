import { defineConfig } from "@playwright/test";

// Run by e2e/report_test.go, which sets REPORT_HTML to a report written by a real eval.
export default defineConfig({
  testDir: ".",
  reporter: "list",
  use: { browserName: "chromium", offline: true },
});
