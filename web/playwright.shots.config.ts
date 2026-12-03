import { defineConfig, devices } from "@playwright/test";

// Screenshot matrix for UI review (`vp run shots <label>`). Kept separate from
// playwright.config.ts so `vp run e2e` and `vp run check` never run it.
export default defineConfig({
  testDir: "e2e/shots",
  testMatch: "**/*.shots.ts",
  globalSetup: "./e2e/build.ts",
  outputDir: "../test-results/shots",
  workers: 1,
  retries: 0,
  reporter: [["dot"]],
  timeout: 120_000,
  expect: { timeout: 10_000 },
  use: {
    ...devices["Desktop Chrome"],
    serviceWorkers: "block",
  },
});
