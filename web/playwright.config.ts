import { defineConfig, devices } from "@playwright/test";

// Journeys run against the real binary (embedded UI) and a loopback stub; see
// e2e/fixtures.ts. `vp run e2e` builds first; `-g "<title>"` runs one journey.
export default defineConfig({
  testDir: "e2e",
  testMatch: "**/*.e2e.ts",
  globalSetup: "./e2e/build.ts",
  outputDir: "../test-results",
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: 0,
  reporter: [["line"]],
  timeout: 20_000,
  expect: { timeout: 5_000 },
  use: {
    ...devices["Desktop Chrome"],
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
    // Only loopback stacks exist in these tests; fixtures block everything else.
    serviceWorkers: "block",
  },
});
