import type { Page } from "@playwright/test";
import { expect, given, test, then, when, type Stack } from "./fixtures.ts";

const searchBox = (page: Page) => page.getByRole("combobox", { name: "Search" });
const docsRs = (page: Page) => page.getByRole("link", { name: "axum - Rust - Docs.rs" });

async function enableLocalHistory(page: Page) {
  await page.goto("/settings#history");
  const section = page.getByRole("region", { name: "Search history" });
  const toggle = section.getByRole("switch", { name: "Save recent searches on this device" });
  await expect(toggle).toHaveAttribute("aria-checked", "false");
  await toggle.click();
  await expect(section.getByRole("region", { name: "Local search history notice" })).toBeVisible();
  await expect(section.getByText(/50 submitted search terms for 30 days/)).toBeVisible();
  await expect(section.getByText(/Shared devices/)).toBeVisible();
  await section.getByRole("button", { name: "Enable on this device" }).click();
  await expect(toggle).toHaveAttribute("aria-checked", "true");
}

test("default off saves nothing, and with history on + remote suggestions off submitted terms reappear locally with zero suggest requests", async ({
  page,
}) => {
  const suggestRequests: string[] = [];
  page.on("request", (req) => {
    if (req.url().includes("/suggest?")) suggestRequests.push(req.url());
  });

  await given("default settings with local history off", async () => {
    await page.goto("/");
    await searchBox(page).fill("not saved query");
    await searchBox(page).press("Enter");
    await expect(docsRs(page)).toBeVisible();
    const keys = await page.evaluate(() =>
      Object.keys(localStorage).filter((k) => k.startsWith("ze.history.")),
    );
    expect(keys).toEqual([]);
  });

  await when("I turn off remote suggestions and enable local search history", async () => {
    await page.goto("/settings#search");
    const suggestSwitch = page.getByRole("switch", { name: "Search suggestions" });
    await expect(suggestSwitch).toHaveAttribute("aria-checked", "true");
    await suggestSwitch.click();
    await expect(suggestSwitch).toHaveAttribute("aria-checked", "false");
    await expect(page.getByText("Saved", { exact: true })).toBeVisible();
    await enableLocalHistory(page);
  });

  await when("I submit a search and reload home", async () => {
    suggestRequests.length = 0;
    await page.goto("/");
    await searchBox(page).fill("rust axum");
    await searchBox(page).press("Enter");
    await expect(docsRs(page)).toBeVisible();

    // Pagination and filter changes must not create extra history entries.
    await page.getByRole("link", { name: "Next" }).click();
    await expect(page).toHaveURL(/page=/);
    await page.goto("/");
    await page.reload();
  });

  await then(
    "the submitted query reappears locally on focus and prefix typing with zero suggestion requests",
    async () => {
      const box = searchBox(page);
      await box.click();
      await expect(page.getByText("Recent searches · On this device")).toBeVisible();
      await expect(page.getByRole("option", { name: "rust axum" })).toBeVisible();
      await box.fill("ru");
      await expect(page.getByRole("option", { name: "rust axum" })).toBeVisible();
      // Wait past the suggestion debounce window to ensure no outbound call fires.
      await page.waitForTimeout(250);
      expect(suggestRequests).toEqual([]);
    },
  );

  await when("I submit a direct address-bar search and reload it", async () => {
    await page.goto("/search?q=sqlite+wal");
    await expect(docsRs(page)).toBeVisible();
    const beforeReloadAt = await page.evaluate(() => {
      const parsed = JSON.parse(localStorage.getItem("ze.history.v1.none") ?? "{}");
      return parsed.entries?.find((e: { q: string }) => e.q === "sqlite wal")?.at;
    });
    expect(typeof beforeReloadAt).toBe("number");
    await page.reload();
    await expect(docsRs(page)).toBeVisible();
    const afterReloadAt = await page.evaluate(() => {
      const parsed = JSON.parse(localStorage.getItem("ze.history.v1.none") ?? "{}");
      return parsed.entries?.find((e: { q: string }) => e.q === "sqlite wal")?.at;
    });
    expect(afterReloadAt).toBe(beforeReloadAt);
  });

  await then(
    "the address-bar search appears once in Settings and can be removed, cleared, and purged",
    async () => {
      await page.goto("/settings#history");
      const section = page.getByRole("region", { name: "Search history" });
      await expect(section.getByText("2 of 50 saved")).toBeVisible();
      await expect(section.getByText("sqlite wal")).toBeVisible();
      await expect(section.getByText("rust axum")).toBeVisible();

      await section.getByRole("button", { name: "Remove sqlite wal from history" }).click();
      await expect(section.getByText("1 of 50 saved")).toBeVisible();

      await section.getByRole("button", { name: "Clear all" }).click();
      await expect(section.getByText("0 of 50 saved")).toBeVisible();

      await section.getByRole("switch", { name: "Save recent searches on this device" }).click();
      const remaining = await page.evaluate(() =>
        Object.keys(localStorage).filter((k) => k.startsWith("ze.history.")),
      );
      expect(remaining).toEqual([]);
    },
  );
});

test("expired raw entries are purged from localStorage on reload after 30 days while fresh entries and opt-in persist", async ({
  page,
}) => {
  const DAY = 24 * 60 * 60 * 1000;
  const base = Date.UTC(2026, 0, 1, 12, 0, 0);
  await page.clock.install({ time: base });

  await given("history enabled with one older entry and one newer entry", async () => {
    await enableLocalHistory(page);
    await page.goto("/");
    await searchBox(page).fill("expired private query");
    await searchBox(page).press("Enter");
    await expect(docsRs(page)).toBeVisible();

    await page.clock.setFixedTime(base + 20 * DAY);
    await page.goto("/");
    await searchBox(page).fill("fresh retained query");
    await searchBox(page).press("Enter");
    await expect(docsRs(page)).toBeVisible();

    const beforeRaw = await page.evaluate(() => localStorage.getItem("ze.history.v1.none"));
    expect(beforeRaw).toContain("expired private query");
    expect(beforeRaw).toContain("fresh retained query");
  });

  await when("time advances past 30 days for the older entry and the page reloads", async () => {
    await page.clock.setFixedTime(base + 31 * DAY);
    await page.goto("/");
  });

  await then(
    "raw localStorage purged the expired entry and kept the fresh entry and opt-in",
    async () => {
      const afterRaw = await page.evaluate(() => localStorage.getItem("ze.history.v1.none"));
      expect(afterRaw).not.toBeNull();
      expect(afterRaw).not.toContain("expired private query");
      expect(afterRaw).toContain("fresh retained query");
      expect(JSON.parse(afterRaw!)).toMatchObject({
        v: 1,
        enabled: true,
        entries: [{ q: "fresh retained query" }],
      });

      await searchBox(page).click();
      await expect(page.getByRole("option", { name: "fresh retained query" })).toBeVisible();
      await expect(page.getByRole("option", { name: "expired private query" })).toHaveCount(0);
    },
  );

  await when("time advances past 30 days for all entries and the page reloads", async () => {
    await page.clock.setFixedTime(base + 51 * DAY);
    await page.reload();
  });

  await then(
    "raw localStorage has no expired query text and preserves the opt-in setting",
    async () => {
      const finalRaw = await page.evaluate(() => localStorage.getItem("ze.history.v1.none"));
      expect(finalRaw).not.toBeNull();
      expect(finalRaw).not.toContain("fresh retained query");
      expect(finalRaw).not.toContain("expired private query");
      expect(JSON.parse(finalRaw!)).toEqual({
        v: 1,
        enabled: true,
        entries: [],
      });
    },
  );
});

test.describe("key-mode history isolation", () => {
  test.use({ stackOptions: { auth: "key", setup: false } });

  async function claimAndEnable(page: Page, stack: Stack, query: string) {
    await page.goto(stack.links.claim!);
    await page.getByRole("button", { name: "Claim profile" }).click();
    await expect(
      page.getByRole("heading", { name: "Your personal profile is ready" }),
    ).toBeVisible();
    const key = await page.getByLabel("Permanent account key").inputValue();
    await enableLocalHistory(page);
    await page.goto("/");
    await searchBox(page).fill(query);
    await searchBox(page).press("Enter");
    await expect(docsRs(page)).toBeVisible();
    return key;
  }

  test("switching profiles and signing out never exposes a previous profile's history or legacy bucket", async ({
    page,
    stack,
  }) => {
    let keyA = "";
    let keyB = "";

    await given("legacy none-mode history data exists in this browser", async () => {
      await page.goto("/");
      await page.evaluate(() => {
        localStorage.setItem(
          "ze.history.v1.none",
          JSON.stringify({
            v: 1,
            enabled: true,
            entries: [{ q: "legacy secret", at: Date.now() }],
          }),
        );
      });
    });

    await when("Profile A enables history and searches", async () => {
      keyA = await claimAndEnable(page, stack, "alpha private search");
    });

    await then("Profile A does not see legacy none-mode history", async () => {
      await page.goto("/");
      await searchBox(page).click();
      await expect(page.getByRole("option", { name: "alpha private search" })).toBeVisible();
      await expect(page.getByRole("option", { name: "legacy secret" })).toHaveCount(0);
    });

    await when("Profile A signs out", async () => {
      await page.goto("/settings#account");
      await page.getByRole("button", { name: "Sign out" }).click();
      await expect(page.getByRole("heading", { name: "Private search profiles" })).toBeVisible();
    });

    await when("Profile B is invited and signs in on the same browser", async () => {
      const out = await stack.cli("accounts", "invite");
      const link = /https?:\/\/\S+\/invite#t=\S+/.exec(out)?.[0];
      expect(link).toBeTruthy();
      await page.goto(link!);
      await page.getByRole("button", { name: "Create private profile" }).click();
      await expect(
        page.getByRole("heading", { name: "Your private profile is ready" }),
      ).toBeVisible();
      keyB = await page.getByLabel("Permanent account key").inputValue();
      expect(keyB).not.toBe(keyA);
    });

    await then(
      "Profile B has history off and sees neither Profile A nor legacy history",
      async () => {
        await page.goto("/settings#history");
        await expect(
          page.getByRole("switch", { name: "Save recent searches on this device" }),
        ).toHaveAttribute("aria-checked", "false");
        await page.goto("/");
        await searchBox(page).click();
        await expect(page.getByRole("option", { name: "alpha private search" })).toHaveCount(0);
        await expect(page.getByRole("option", { name: "legacy secret" })).toHaveCount(0);
      },
    );

    await when("Profile A signs back in after having signed out", async () => {
      await page.goto("/settings#account");
      await page.getByRole("button", { name: "Sign out" }).click();
      await page.getByLabel("Account key").fill(keyA);
      await page.getByRole("button", { name: "Sign in", exact: true }).click();
      await expect(page.getByRole("navigation", { name: "Bang shortcuts" })).toBeVisible();
    });

    await then("Profile A's prior local history was cleared on sign-out", async () => {
      await page.goto("/settings#history");
      await expect(
        page.getByRole("switch", { name: "Save recent searches on this device" }),
      ).toHaveAttribute("aria-checked", "false");
    });
  });
});
