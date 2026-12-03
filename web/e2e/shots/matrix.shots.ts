import { mkdir, rm } from "node:fs/promises";
import { resolve } from "node:path";
import type { Page } from "@playwright/test";
import { expect, test } from "../fixtures.ts";
import { root } from "../paths.ts";

const THEMES = ["light", "dark", "black"] as const;
const WIDTHS = [
  { name: "desktop", width: 1440, height: 900 },
  { name: "mobile", width: 390, height: 844 },
] as const;

const QUERY = "rust axum";
const FIXED_TIME = new Date("2026-01-15T12:00:00Z");

async function waitForReady(page: Page) {
  await page.evaluate(async () => {
    await document.fonts.ready;
    const imgs = [...document.querySelectorAll("img")].filter((img) => {
      const r = img.getBoundingClientRect();
      return r.width > 0 && r.height > 0 && r.bottom > 0 && r.top < window.innerHeight;
    });
    await Promise.all(
      imgs.map(async (img) => {
        if (!img.complete) {
          await new Promise<void>((done) => {
            img.addEventListener("load", () => done(), { once: true });
            img.addEventListener("error", () => done(), { once: true });
          });
        }
        if (img.naturalWidth > 0) await img.decode().catch(() => {});
      }),
    );
    await new Promise<void>((r) => requestAnimationFrame(() => requestAnimationFrame(() => r())));
  });
}

async function capture(page: Page, outDir: string, view: string, theme: string, width: string) {
  await waitForReady(page);
  await page.screenshot({
    path: resolve(outDir, `${view}-${theme}-${width}.png`),
    animations: "disabled",
    caret: "hide",
  });
}

test("capture UI screenshot matrix", async ({ page }) => {
  const label = process.env.ZE_SHOTS_LABEL;
  if (!label) throw new Error("ZE_SHOTS_LABEL is required (run via `vp run shots <label>`)");

  const outDir = resolve(root, ".design", "shots", label);
  await rm(outDir, { recursive: true, force: true });
  await mkdir(outDir, { recursive: true });

  await page.clock.setFixedTime(FIXED_TIME);
  await page.emulateMedia({ reducedMotion: "reduce" });

  // Stabilize server-reported elapsed time (`0.00 s` vs `0.01 s`) across runs.
  await page.route("**/api/search?*", async (route) => {
    const response = await route.fetch();
    const ct = response.headers()["content-type"] ?? "";
    if (!ct.includes("application/json")) {
      await route.fulfill({ response });
      return;
    }
    const body = (await response.json()) as Record<string, unknown>;
    body.tookMs = 0;
    await route.fulfill({ response, json: body });
  });

  // Establish the app origin before writing device preferences.
  await page.goto("/");

  for (const theme of THEMES) {
    // Saved preference key read by `#ze-boot` and `web/src/lib/device.ts`.
    await page.evaluate((t) => localStorage.setItem("ze.theme", t), theme);

    for (const vp of WIDTHS) {
      await page.setViewportSize({ width: vp.width, height: vp.height });

      // 1. Home
      await page.goto("/");
      await expect(page.getByRole("combobox", { name: "Search" })).toBeVisible();
      await capture(page, outDir, "home", theme, vp.name);

      // 2. Web results
      await page.goto(`/search?q=${encodeURIComponent(QUERY)}`);
      await expect(page.getByRole("link", { name: "axum - Rust - Docs.rs" })).toBeVisible();
      await capture(page, outDir, "results", theme, vp.name);

      // 3. Web results with site menu open
      const trigger = page.getByRole("button", { name: /^Site rules for / }).first();
      await trigger.click();
      await expect(page.getByRole("menu", { name: /^Site rules for / })).toBeVisible();
      await capture(page, outDir, "results-menu", theme, vp.name);

      // 4. Images tab
      await page.goto(`/search?q=${encodeURIComponent(QUERY)}&type=images`);
      await expect(page.getByRole("list", { name: "Images" })).toBeVisible();
      await expect(page.locator("[data-image-id]").first()).toBeVisible();
      await capture(page, outDir, "images", theme, vp.name);

      // 5. Settings
      await page.goto("/settings");
      await expect(page.getByRole("heading", { name: "Settings", level: 1 })).toBeVisible();
      await expect(page.getByText("Safe search")).toBeVisible();
      await expect(page.getByText("Loading…")).toHaveCount(0);
      await capture(page, outDir, "settings", theme, vp.name);
    }
  }
});
