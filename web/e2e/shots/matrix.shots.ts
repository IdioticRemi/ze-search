import { createServer, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { resolve } from "node:path";
import type { Page } from "@playwright/test";
import { expect, paste, test, type Stack } from "../fixtures.ts";
import { root } from "../paths.ts";
import { sampleWeather } from "../../src/lib/weather-sample.ts";
import {
  ALL_THEMES,
  ALL_WIDTHS,
  parseCsvList,
  parseViews,
  viewsInGroup,
  type ThemeName,
  type ViewName,
  type WidthName,
} from "./views.ts";

const QUERY = "rust axum";
const PASTED_ERROR = `Traceback (most recent call last):
  File "/home/alice/shop/app.py", line 12, in <module>
    main()
  File "/home/alice/shop/db.py", line 40, in connect
    conn = psycopg2.connect(DSN)
psycopg2.OperationalError: connection to server at "10.1.2.3", port 5432 failed: timeout expired`;
const FIXED_TIME = new Date("2026-01-15T12:00:00Z");

const label = process.env.ZE_SHOTS_LABEL;
const selectedViews = parseViews(process.env.ZE_SHOTS_VIEWS ?? "core");
const selectedThemes = parseCsvList(
  process.env.ZE_SHOTS_THEMES ?? ALL_THEMES.join(","),
  ALL_THEMES,
  "theme",
);
const selectedWidths = parseCsvList(
  process.env.ZE_SHOTS_WIDTHS ?? ALL_WIDTHS.map((w) => w.name).join(","),
  ALL_WIDTHS.map((w) => w.name),
  "width",
).map((name) => ALL_WIDTHS.find((w) => w.name === name)!);

const noneViews = viewsInGroup(selectedViews, "none");
const noneRulesViews = viewsInGroup(selectedViews, "none-rules");
const noneAIViews = viewsInGroup(selectedViews, "none-ai");
const noneSavedViews = viewsInGroup(selectedViews, "none-saved");
const noneCompareViews = viewsInGroup(selectedViews, "none-compare");
const noneAlertsViews = viewsInGroup(selectedViews, "none-alerts");
const noneShortcutsViews = viewsInGroup(selectedViews, "none-shortcuts");
const noneJapaneseViews = viewsInGroup(selectedViews, "none-japanese");
const noneFrontendsViews = viewsInGroup(selectedViews, "none-frontends");
const noneWeatherViews = viewsInGroup(selectedViews, "none-weather");
const noneTranslateViews = viewsInGroup(selectedViews, "none-translate");
const keyViews = viewsInGroup(selectedViews, "key");
const setupViews = viewsInGroup(selectedViews, "setup");

function getOutDir() {
  if (!label) throw new Error("ZE_SHOTS_LABEL is required (run via `vp run shots <label>`)");
  return resolve(root, ".design", "shots", label);
}

async function preparePage(page: Page) {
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
}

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

async function capture(
  page: Page,
  outDir: string,
  view: string,
  theme: ThemeName,
  width: WidthName,
) {
  await waitForReady(page);
  await page.screenshot({
    path: resolve(outDir, `${view}-${theme}-${width}.png`),
    animations: "disabled",
    caret: "hide",
  });
}

async function openSettingsSection(page: Page, id: string) {
  await page.goto("/settings");
  await expect(page.getByRole("heading", { name: "Settings", level: 1 })).toBeVisible();
  await expect(page.getByText("Safe search")).toBeVisible();
  await expect(page.getByText("Loading…")).toHaveCount(0);
  const section = page.locator(`#${id}`);
  await expect(section).toBeVisible();
  await section.scrollIntoViewIfNeeded();
}

async function captureNoneView(page: Page, view: ViewName) {
  switch (view) {
    case "home":
      await page.goto("/");
      await expect(page.getByRole("combobox", { name: "Search" })).toBeVisible();
      break;
    case "results":
      await page.goto(`/search?q=${encodeURIComponent(QUERY)}`);
      await expect(page.getByRole("link", { name: "axum - Rust - Docs.rs" })).toBeVisible();
      break;
    case "results-menu": {
      await page.goto(`/search?q=${encodeURIComponent(QUERY)}`);
      await expect(page.getByRole("link", { name: "axum - Rust - Docs.rs" })).toBeVisible();
      const trigger = page.getByRole("button", { name: /^Site rules for / }).first();
      await trigger.click();
      await expect(page.getByRole("menu", { name: /^Site rules for / })).toBeVisible();
      break;
    }
    case "infobox":
    case "infobox-expanded": {
      await page.goto("/search?q=zz-infobox");
      const card = page.getByRole("complementary", { name: "Cairo" });
      await expect(card).toBeVisible();
      const more = card.getByRole("button", { name: "Show more" });
      // A base binary without facts has no toggle on desktop.
      if (view === "infobox-expanded" && (await more.isVisible())) await more.click();
      break;
    }
    case "images":
      await page.goto(`/search?q=${encodeURIComponent(QUERY)}&type=images`);
      await expect(page.getByRole("list", { name: "Images" })).toBeVisible();
      await expect(page.locator("[data-image-id]").first()).toBeVisible();
      break;
    case "news":
      await page.goto(`/search?q=${encodeURIComponent(QUERY)}&type=news`);
      await expect(
        page.getByRole("link", { name: /ISS astronauts 3D print human cells/ }),
      ).toBeVisible();
      break;
    case "videos":
      await page.goto(`/search?q=${encodeURIComponent(QUERY)}&type=videos`);
      await expect(page.getByRole("link", { name: /Ascent \(2012\)/ })).toBeVisible();
      break;
    case "maps":
      await page.goto(`/search?q=${encodeURIComponent(QUERY)}&type=maps`);
      await expect(page.getByRole("link", { name: "Mayana Bakery" })).toBeVisible();
      await expect(page.locator(".leaflet-tile-loaded").first()).toBeVisible();
      break;
    case "maps-details":
      await page.goto(`/search?q=${encodeURIComponent(QUERY)}&type=maps`);
      await expect(page.getByRole("link", { name: "Mayana Bakery" })).toBeVisible();
      await expect(page.locator(".leaflet-tile-loaded").first()).toBeVisible();
      await page
        .getByRole("article")
        .filter({ hasText: "Mayana Bakery" })
        .getByRole("button", { name: "Details for Mayana Bakery" })
        .click();
      await expect(page.getByRole("dialog", { name: "Mayana Bakery" })).toBeVisible();
      break;
    case "suggestions": {
      await page.goto("/");
      const box = page.getByRole("combobox", { name: "Search" });
      await box.fill(QUERY);
      await expect(page.getByRole("listbox")).toBeVisible();
      break;
    }
    // Neither waits for the panel, so they also run against a base binary.
    case "paste-error":
      await page.goto("/");
      await page.getByRole("combobox", { name: "Search" }).click();
      await paste(page, PASTED_ERROR);
      await page.waitForLoadState("networkidle");
      break;
    case "paste-credential":
      await page.goto("/");
      await page.getByRole("combobox", { name: "Search" }).fill(`401 with ghp_${"F".repeat(24)}`);
      await page.route("**/api/search?*", () => {});
      await page.getByRole("button", { name: "Submit search" }).click();
      await page.waitForTimeout(300);
      await page.unroute("**/api/search?*");
      break;
    // Neither waits for the card itself, so they also run against a base binary.
    case "definition": {
      await page.goto("/search?q=define+run");
      await expect(page.getByRole("main").getByRole("link").first()).toBeVisible();
      await page.waitForLoadState("networkidle");
      break;
    }
    case "definition-suggestions": {
      await page.goto("/");
      const box = page.getByRole("combobox", { name: "Search" });
      await box.fill("define ephemeral");
      await expect(page.getByRole("option").first()).toBeVisible();
      await page.waitForLoadState("networkidle");
      break;
    }
    case "history-suggestions": {
      await page.goto("/");
      await page.evaluate(() => {
        const now = Date.now();
        localStorage.setItem(
          "ze.history.v1.none",
          JSON.stringify({
            v: 1,
            enabled: true,
            entries: [
              { q: "rust axum", at: now - 60_000 },
              { q: "rust book", at: now - 3_600_000 },
              { q: "sqlite wal mode", at: now - 86_400_000 },
            ],
          }),
        );
      });
      await page.reload();
      const box = page.getByRole("combobox", { name: "Search" });
      await box.fill("rust");
      await expect(page.getByText("Recent searches · On this device")).toBeVisible();
      await expect(page.getByText("Suggestions", { exact: true })).toBeVisible();
      break;
    }
    case "viewer":
      await page.goto(`/search?q=${encodeURIComponent(QUERY)}&type=images`);
      await expect(page.locator("[data-image-id]").first()).toBeVisible();
      await page.locator("[data-image-id]").first().click();
      await expect(page.getByRole("dialog")).toBeVisible();
      break;
    case "empty-web":
      await page.goto("/search?q=zz-empty");
      await expect(page.getByText(/No results for/)).toBeVisible();
      break;
    case "empty-images":
      await page.goto("/search?q=zz-empty&type=images");
      await expect(page.getByText(/No images for/)).toBeVisible();
      break;
    case "empty-news":
      await page.goto("/search?q=zz-empty&type=news");
      await expect(page.getByText(/No results for/)).toBeVisible();
      break;
    case "empty-videos":
      await page.goto("/search?q=zz-empty&type=videos");
      await expect(page.getByText(/No videos found for/)).toBeVisible();
      break;
    case "empty-maps":
      await page.goto("/search?q=zz-empty&type=maps");
      await expect(page.getByText(/No places found for/)).toBeVisible();
      break;
    case "down":
      await page.goto("/search?q=zz-down");
      await expect(page.getByRole("button", { name: /Try again/i })).toBeVisible();
      break;
    case "peek":
    case "peek-failed": {
      const failed = view === "peek-failed";
      await page.goto("/search?q=zz-peek");
      const title = failed ? "Members' tide forum" : "How tides work";
      await page.getByRole("button", { name: `Peek at ${title}` }).click();
      await expect(
        failed
          ? page.getByRole("alert").getByText("Can't show this page")
          : page.getByRole("heading", { name: "Spring and neap" }),
      ).toBeVisible();
      break;
    }
    case "not-found":
      await page.goto("/does-not-exist");
      await expect(page.getByRole("heading", { name: "This page doesn't exist" })).toBeVisible();
      break;
    case "saved-empty":
      await page.goto("/saved");
      await expect(page.getByText("Nothing saved yet")).toBeVisible();
      break;
    case "settings":
      await page.goto("/settings");
      await expect(page.getByRole("heading", { name: "Settings", level: 1 })).toBeVisible();
      await expect(page.getByText("Safe search")).toBeVisible();
      await expect(page.getByText("Loading…")).toHaveCount(0);
      break;
    case "settings-appearance":
      await openSettingsSection(page, "appearance");
      break;
    case "settings-search":
      await openSettingsSection(page, "search");
      break;
    case "settings-history":
      await page.evaluate(() => {
        const now = Date.now();
        localStorage.setItem(
          "ze.history.v1.none",
          JSON.stringify({
            v: 1,
            enabled: true,
            entries: [
              { q: "rust axum", at: now - 60_000 },
              { q: "sqlite wal mode", at: now - 86_400_000 },
            ],
          }),
        );
      });
      await openSettingsSection(page, "history");
      break;
    case "settings-history-notice":
      await page.evaluate(() => localStorage.removeItem("ze.history.v1.none"));
      await openSettingsSection(page, "history");
      await page.getByRole("switch", { name: "Save recent searches on this device" }).click();
      await expect(page.getByRole("region", { name: "Local search history notice" })).toBeVisible();
      break;
    case "settings-providers":
      await openSettingsSection(page, "providers");
      break;
    case "settings-tabs":
      await openSettingsSection(page, "tabs");
      break;
    case "settings-ai":
      await openSettingsSection(page, "ai");
      break;
    case "settings-domains":
      await openSettingsSection(page, "domains");
      break;
    case "settings-lenses":
      await openSettingsSection(page, "lenses");
      break;
    case "settings-bangs":
      await openSettingsSection(page, "bangs");
      break;
    case "settings-browser":
      await openSettingsSection(page, "browser");
      break;
    case "watch-dialog":
      await page.goto(`/search?q=${encodeURIComponent(QUERY)}`);
      await page.getByRole("button", { name: "Watch", exact: true }).click();
      await expect(page.getByRole("dialog", { name: "Watch this search?" })).toContainText(
        "SearXNG",
      );
      break;
    case "alerts-empty":
      await page.goto("/alerts");
      await expect(page.getByText("You're not watching any searches.")).toBeVisible();
      break;
    default:
      throw new Error(`Unhandled none-mode view: ${view}`);
  }
}

async function seedRulesAndTags(page: Page) {
  await page.evaluate(async () => {
    const post = (url: string, method: string, body: unknown) =>
      fetch(url, {
        method,
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      }).then((r) => {
        if (!r.ok) throw new Error(`${method} ${url} failed: ${r.status}`);
      });
    await post("/api/domain-rules", "POST", { domain: "example.com", action: "block" });
    await post("/api/domain-rules", "POST", { domain: "docs.rs", action: "raise" });
    await post("/api/domain-tags", "PUT", {
      domain: "github.com",
      tags: ["trusted"],
      dismissed: [],
    });
    await post("/api/domain-tags", "PUT", {
      domain: "news.example",
      tags: ["paywall"],
      dismissed: [],
    });
  });
}

async function enableAI(page: Page, stack: Stack) {
  await page.goto("/settings");
  const section = page.getByRole("region", { name: "AI answers" });
  await section.getByRole("textbox", { name: "Endpoint URL" }).fill(`${stack.stub}/v1`);
  await section.getByRole("button", { name: "Find models" }).click();
  await expect(section.getByText(/Connected: 1 models/)).toBeVisible();
  await section.getByRole("combobox", { name: "Model", exact: true }).click();
  await page.getByRole("option", { name: "stub-model", exact: true }).click();
  await section.getByRole("switch", { name: "Enable AI answers" }).click();
  await section.getByRole("button", { name: "Save", exact: true }).click();
  await expect(section.getByText("Saved", { exact: true })).toBeVisible();
}

test.describe("shots: none auth", () => {
  test.skip(noneViews.length === 0, "no none-mode views selected");

  test("capture selected views", async ({ page }) => {
    const outDir = getOutDir();
    await preparePage(page);
    await page.goto("/");

    for (const theme of selectedThemes) {
      await page.evaluate((t) => localStorage.setItem("ze.theme", t), theme);
      for (const vp of selectedWidths) {
        await page.setViewportSize({ width: vp.width, height: vp.height });
        for (const view of noneViews) {
          await captureNoneView(page, view);
          await capture(page, outDir, view, theme, vp.name);
          if (view === "history-suggestions" || view === "settings-history") {
            await page.evaluate(() => localStorage.removeItem("ze.history.v1.none"));
          }
        }
      }
    }
  });
});

test.describe("shots: Japanese dictionary", () => {
  test.skip(noneJapaneseViews.length === 0, "no Japanese dictionary views selected");

  test("capture Japanese dictionary views", async ({ page, stack }) => {
    const outDir = getOutDir();
    await preparePage(page);
    // A base binary from before the feature has neither the setting nor cards.
    const settings = `${stack.url}/api/japanese/settings`;
    const on = await page.request.put(settings, { data: { enabled: true } });
    if (on.ok()) {
      await expect
        .poll(async () => (await (await page.request.get(settings)).json()).installed)
        .toBe(true);
    }
    await page.goto("/");

    for (const theme of selectedThemes) {
      await page.evaluate((t) => localStorage.setItem("ze.theme", t), theme);
      for (const vp of selectedWidths) {
        await page.setViewportSize({ width: vp.width, height: vp.height });
        for (const view of noneJapaneseViews) {
          if (view === "settings-japanese") {
            await openSettingsSection(page, on.ok() ? "japanese" : "tabs");
          } else {
            await page.evaluate(
              (v) => localStorage.setItem("ze.readings", v),
              view === "japanese-readings" ? "above" : "off",
            );
            const q = view === "japanese-phrase" ? "good morning in japanese" : "辛い";
            await page.goto(`/search?q=${encodeURIComponent(q)}`);
            await expect(page.getByRole("main").getByRole("link").first()).toBeVisible();
            if (on.ok()) {
              await expect(
                page.getByRole("region", { name: /^(Japanese dictionary|Translation)$/ }),
              ).toBeVisible();
            }
          }
          await capture(page, outDir, view, theme, vp.name);
        }
      }
    }
  });
});

test.describe("shots: weather", () => {
  test.skip(noneWeatherViews.length === 0, "no weather views selected");

  test("capture weather views", async ({ page }) => {
    const outDir = getOutDir();
    await preparePage(page);
    await page.goto("/");
    const ghent = { label: "Ghent", lat: 51.05, lon: 3.72, countryCode: "be" };
    const stored = (await (await page.request.get("/api/prefs")).json()) as object;
    // A base binary from before the feature rejects the setting and has no card.
    const save = (homeArea: typeof ghent | null) =>
      page.request.put("/api/prefs", { data: { ...stored, weather: true, homeArea } });
    let failing = false;
    await page.route("**/api/weather", (route) =>
      failing
        ? route.fulfill({
            status: 503,
            json: { error: "unavailable", code: "weather_unavailable" },
          })
        : route.fulfill({ json: sampleWeather(new Date("2026-01-14T23:00:00Z"), FIXED_TIME) }),
    );

    for (const theme of selectedThemes) {
      await page.evaluate((t) => localStorage.setItem("ze.theme", t), theme);
      for (const vp of selectedWidths) {
        await page.setViewportSize({ width: vp.width, height: vp.height });
        for (const view of noneWeatherViews) {
          const on = (await save(view === "weather-no-home" ? null : ghent)).ok();
          failing = view === "weather-failed";
          if (view === "settings-weather") {
            await openSettingsSection(page, "search");
            await page.getByText("Peek at results").scrollIntoViewIfNeeded();
          } else {
            const q = view === "weather-tomorrow" ? "weather tomorrow" : "weather";
            await page.goto(`/search?q=${encodeURIComponent(q)}`);
            await expect(page.getByRole("main").getByRole("link").first()).toBeVisible();
            if (on && !failing && view !== "weather-no-home") {
              await expect(page.getByRole("region", { name: "Weather" })).toContainText("Ghent");
            } else if (on) {
              await expect(
                page.getByText(/weather is unavailable|to see its weather/),
              ).toBeVisible();
            }
          }
          await capture(page, outDir, view, theme, vp.name);
        }
      }
    }
  });
});

test.describe("shots: populated site rules", () => {
  test.skip(noneRulesViews.length === 0, "settings-rules-populated not selected");

  test("capture populated site rules", async ({ page }) => {
    const outDir = getOutDir();
    await preparePage(page);
    await page.goto("/");
    await seedRulesAndTags(page);

    for (const theme of selectedThemes) {
      await page.evaluate((t) => localStorage.setItem("ze.theme", t), theme);
      for (const vp of selectedWidths) {
        await page.setViewportSize({ width: vp.width, height: vp.height });
        await openSettingsSection(page, "domains");
        await expect(page.getByText("example.com")).toBeVisible();
        await capture(page, outDir, "settings-rules-populated", theme, vp.name);
      }
    }
  });
});

/** One shortcut of each kind, plus a lens that no longer exists. */
async function seedShortcuts(page: Page) {
  await page.evaluate(async () => {
    const send = async (url: string, method: string, body: unknown) => {
      const r = await fetch(url, {
        method,
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      if (!r.ok) throw new Error(`${method} ${url} failed: ${r.status}`);
      return (await r.json()) as Record<string, unknown>;
    };
    const lens = await send("/api/lenses", "POST", { name: "Rust docs", domains: ["docs.rs"] });
    const prefs = (await (await fetch("/api/prefs")).json()) as Record<string, unknown>;
    await send("/api/prefs", "PUT", {
      ...prefs,
      shortcuts: [
        { kind: "bang", label: "Wikipedia", trigger: "w" },
        { kind: "lens", label: "Rust docs", lensId: lens.id },
        { kind: "link", label: "Jellyfin", url: "http://nas:8096/" },
        { kind: "link", label: "Example", url: "https://example.com/" },
        { kind: "bang", label: "A shortcut with quite a long name", trigger: "gh" },
        { kind: "lens", label: "Old lens", lensId: 999 },
      ],
    });
  });
}

test.describe("shots: home shortcuts", () => {
  test.skip(noneShortcutsViews.length === 0, "no shortcut views selected");

  test("capture home shortcuts", async ({ page }) => {
    const outDir = getOutDir();
    await preparePage(page);
    await page.goto("/");
    await seedShortcuts(page);

    for (const theme of selectedThemes) {
      await page.evaluate((t) => localStorage.setItem("ze.theme", t), theme);
      for (const vp of selectedWidths) {
        await page.setViewportSize({ width: vp.width, height: vp.height });
        for (const view of noneShortcutsViews) {
          if (view === "home-shortcuts") {
            await page.goto("/");
            await expect(page.getByRole("link", { name: "Jellyfin" })).toBeVisible();
          } else {
            await openSettingsSection(page, "shortcuts");
            await expect(page.getByText(/this lens was deleted/)).toBeVisible();
            await page.locator("#shortcuts").evaluate((el) => el.scrollIntoView());
          }
          await capture(page, outDir, view, theme, vp.name);
        }
      }
    }
  });
});

test.describe("shots: preferred front ends", () => {
  test.skip(noneFrontendsViews.length === 0, "no front end views selected");

  test("capture preferred front ends", async ({ page }) => {
    const outDir = getOutDir();
    await preparePage(page);
    await page.goto("/");
    // A build from before front ends existed refuses the field: capture it without rules.
    await page.evaluate(async () => {
      const prefs = (await (await fetch("/api/prefs")).json()) as Record<string, unknown>;
      await fetch("/api/prefs", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          ...prefs,
          frontends: [
            { site: "youtube.com", origin: "https://invidious.example" },
            { site: "docs.rs", origin: "http://nas:3000" },
          ],
        }),
      });
    });

    for (const theme of selectedThemes) {
      await page.evaluate((t) => localStorage.setItem("ze.theme", t), theme);
      for (const vp of selectedWidths) {
        await page.setViewportSize({ width: vp.width, height: vp.height });
        for (const view of noneFrontendsViews) {
          if (view === "settings-frontends") {
            await page.goto("/settings");
            await expect(page.getByText("Safe search")).toBeVisible();
            await page
              .locator("#frontends, #domains")
              .last()
              .evaluate((el) => el.scrollIntoView());
          } else {
            const type = view === "frontends-videos" ? "&type=videos" : "";
            await page.goto(`/search?q=${encodeURIComponent(QUERY)}${type}`);
            await expect(page.locator("[data-result]").first()).toBeVisible();
            if (view === "frontends-menu") {
              await page
                .getByRole("button", { name: /^Site rules for / })
                .first()
                .click();
              await expect(page.getByRole("menu")).toBeVisible();
            }
          }
          await capture(page, outDir, view, theme, vp.name);
        }
      }
    }
  });
});

test.describe("shots: ai answer", () => {
  test.skip(noneAIViews.length === 0, "ai-answer not selected");

  test("capture AI answer panel", async ({ page, stack }) => {
    const outDir = getOutDir();
    await preparePage(page);
    await enableAI(page, stack);

    for (const theme of selectedThemes) {
      await page.evaluate((t) => localStorage.setItem("ze.theme", t), theme);
      for (const vp of selectedWidths) {
        await page.setViewportSize({ width: vp.width, height: vp.height });
        await page.goto(`/search?q=${encodeURIComponent(QUERY)}`);
        await expect(page.getByRole("link", { name: "axum - Rust - Docs.rs" })).toBeVisible();
        await page.getByRole("button", { name: "Ask AI", exact: true }).click();
        const region = page.getByRole("region", { name: "AI answer", exact: true });
        await expect(region.getByText(/builds on Tokio/)).toBeVisible();
        await capture(page, outDir, "ai-answer", theme, vp.name);
      }
    }
  });
});

/** Clicks a save toggle and waits until the server stored it. */
async function clickSave(page: Page, name?: string) {
  const button = name
    ? page.getByRole("button", { name: `Save ${name}`, exact: true })
    : page.getByRole("button", { name: /^Save /, pressed: false }).first();
  await Promise.all([
    page.waitForResponse((r) => r.url().endsWith("/api/saved") && r.request().method() === "POST"),
    button.click(),
  ]);
}

/** Saves results of several kinds through the UI and annotates one item. */
async function seedSaved(page: Page) {
  await page.goto(`/search?q=${encodeURIComponent(QUERY)}`);
  await expect(page.getByRole("link", { name: "axum - Rust - Docs.rs" })).toBeVisible();
  await clickSave(page, "axum - Rust - Docs.rs");
  await clickSave(page);
  await page.getByRole("button", { name: "Collections for axum - Rust - Docs.rs" }).click();
  await page.getByRole("textbox", { name: "New collection" }).fill("Rust reading");
  await page.getByRole("button", { name: "Add", exact: true }).click();
  await expect(page.getByRole("checkbox", { name: "Rust reading" })).toBeChecked();
  await page.keyboard.press("Escape");
  await page.goto(`/search?q=${encodeURIComponent(QUERY)}&type=maps`);
  await expect(page.getByRole("link", { name: "Mayana Bakery" })).toBeVisible();
  for (let i = 0; i < 3; i++) await clickSave(page);
  await page.goto(`/search?q=${encodeURIComponent(QUERY)}&type=news`);
  await expect(
    page.getByRole("link", { name: /ISS astronauts 3D print human cells/ }),
  ).toBeVisible();
  await clickSave(page);
  await page.goto(`/search?q=${encodeURIComponent(QUERY)}&type=videos`);
  await expect(page.getByRole("link", { name: /Ascent \(2012\)/ })).toBeVisible();
  await clickSave(page);
  await page.goto("/saved");
  await page.getByRole("button", { name: "Edit axum - Rust - Docs.rs" }).click();
  await page.getByRole("textbox", { name: "Notes" }).fill("Start with the routing chapter.");
  await page.getByRole("textbox", { name: /^Tags/ }).fill("docs, web");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByText("Start with the routing chapter.")).toBeVisible();
}

test.describe("shots: saved library", () => {
  test.skip(noneSavedViews.length === 0, "no saved views selected");

  test("capture saved library", async ({ page }) => {
    const outDir = getOutDir();
    await preparePage(page);
    await seedSaved(page);

    for (const theme of selectedThemes) {
      await page.evaluate((t) => localStorage.setItem("ze.theme", t), theme);
      for (const vp of selectedWidths) {
        await page.setViewportSize({ width: vp.width, height: vp.height });
        for (const view of noneSavedViews) {
          if (view === "results-saved") {
            await page.goto(`/search?q=${encodeURIComponent(QUERY)}`);
            await page
              .getByRole("button", { name: "Collections for axum - Rust - Docs.rs" })
              .click();
            await expect(page.getByRole("checkbox", { name: "Rust reading" })).toBeChecked();
          } else if (view === "results-library") {
            // Load the library first: a late one leaves the block out.
            await page.goto("/saved");
            await expect(page.getByText("Start with the routing chapter.")).toBeVisible();
            await page
              .getByRole("link", { name: /ze-search/ })
              .first()
              .click();
            await page.getByRole("combobox", { name: "Search" }).fill("axum");
            await page.keyboard.press("Enter");
            await expect(page.getByRole("link", { name: "tokio-rs/axum" })).toBeVisible();
          } else if (view === "saved-library") {
            await page.goto("/saved");
            await expect(page.getByText("Start with the routing chapter.")).toBeVisible();
          } else if (view === "saved-places") {
            await page.goto("/saved?kind=place&view=places");
            await expect(page.locator(".leaflet-tile-loaded").first()).toBeVisible();
          }
          await capture(page, outDir, view, theme, vp.name);
        }
      }
    }
  });
});

test.describe("shots: compare sources", () => {
  test.skip(noneCompareViews.length === 0, "no compare views selected");

  test("capture compare screens", async ({ page }) => {
    const outDir = getOutDir();
    const second: Server = createServer((req, res) => {
      if (req.url?.startsWith("/config")) {
        res.writeHead(200, { "Content-Type": "application/json" });
        res.end("{}");
        return;
      }
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(
        JSON.stringify({
          query: "",
          number_of_results: 3,
          results: [
            {
              title: "Axum Routing Guide (Indie Mirror)",
              url: "https://indie-rust.example/axum-routing",
              content: "A concise walkthrough of nested routers, extractors, and error handling.",
              engines: ["stub-b"],
            },
            {
              title: "axum - Rust - Docs.rs",
              url: "https://docs.rs/axum/latest/axum/?utm_source=compare-shot",
              content: "API documentation for the axum web application framework.",
              engines: ["stub-b"],
            },
            {
              title: "Tokio & Axum Production Notes",
              url: "https://tokio.rs/tokio/tutorial",
              content: "Shared async runtime guide returned by both local sources.",
              engines: ["stub-b"],
            },
          ],
          answers: [],
          corrections: [],
          infoboxes: [],
          suggestions: [],
          unresponsive_engines: [],
        }),
      );
    });
    await new Promise<void>((done) => second.listen(0, "127.0.0.1", done));
    const addr = second.address() as AddressInfo;

    try {
      await preparePage(page);
      // Stabilize elapsed time on POST /api/compare too.
      await page.route("**/api/compare", async (route) => {
        if (route.request().method() !== "POST") {
          await route.continue();
          return;
        }
        const response = await route.fetch();
        const ct = response.headers()["content-type"] ?? "";
        if (!ct.includes("application/json")) {
          await route.fulfill({ response });
          return;
        }
        const body = (await response.json()) as {
          tookMs: number;
          sources: Array<{ tookMs: number }>;
        };
        body.tookMs = 0;
        for (const s of body.sources) s.tookMs = 0;
        await route.fulfill({ response, json: body });
      });

      await page.goto("/");
      const addRes = await page.request.post("/api/providers", {
        data: {
          type: "searxng",
          name: "Second SearXNG",
          enabled: true,
          useMode: "fallback",
          config: { url: `http://127.0.0.1:${addr.port}` },
        },
      });
      expect(addRes.ok()).toBe(true);

      for (const theme of selectedThemes) {
        await page.evaluate((t) => localStorage.setItem("ze.theme", t), theme);
        for (const vp of selectedWidths) {
          await page.setViewportSize({ width: vp.width, height: vp.height });
          for (const view of noneCompareViews) {
            if (view === "results-compare") {
              await page.goto(`/search?q=${encodeURIComponent(QUERY)}`);
              await expect(page.getByRole("link", { name: "Compare", exact: true })).toBeVisible();
            } else if (view === "compare-select") {
              await page.goto(`/search?q=${encodeURIComponent(QUERY)}&compare=1`);
              await expect(page.getByRole("checkbox", { name: /Second SearXNG/i })).toBeVisible();
            } else if (view === "compare-results") {
              await page.goto(`/search?q=${encodeURIComponent(QUERY)}&compare=1`);
              const secondBox = page.getByRole("checkbox", { name: /Second SearXNG/i });
              await expect(secondBox).toBeVisible();
              await secondBox.check();
              await page.getByRole("button", { name: "Run comparison" }).click();
              await expect(page.getByText(/unique URLs/)).toBeVisible();
            }
            await capture(page, outDir, view, theme, vp.name);
          }
        }
      }
    } finally {
      await new Promise<void>((done) => second.close(() => done()));
    }
  });
});

/** Creates two watches through the API and lets the stub's zz-fresh query
 * produce one new link (baseline, then "Check now"). */
async function seedAlerts(page: Page) {
  await page.evaluate(async () => {
    const call = async <T>(url: string, method = "GET", body?: unknown): Promise<T> => {
      const r = await fetch(url, {
        method,
        headers: body ? { "Content-Type": "application/json" } : {},
        body: body ? JSON.stringify(body) : undefined,
      });
      if (!r.ok) throw new Error(`${method} ${url} failed: ${r.status}`);
      return (r.status === 204 ? undefined : await r.json()) as T;
    };
    type W = { id: number; status: string; lastCheckedAt?: string };
    const settle = async (id: number, after?: string) => {
      for (let i = 0; i < 100; i++) {
        const w = (await call<W[]>("/api/alerts/watches")).find((x) => x.id === id)!;
        if (w.status !== "pending" && w.lastCheckedAt !== after) return w;
        await new Promise((r) => setTimeout(r, 100));
      }
      throw new Error("watch never ran");
    };
    // Confirm exactly the providers the opt-in dialog would show.
    type S = { verticals: { vertical: string; providers: { type: string }[] }[] };
    const status = await call<S>("/api/alerts/status");
    const providers = (v: string) =>
      status.verticals.find((x) => x.vertical === v)!.providers.map((p) => p.type);
    const fresh = await call<W>("/api/alerts/watches", "POST", {
      query: "zz-fresh rust",
      vertical: "web",
      confirm: true,
      providers: providers("web"),
    });
    const first = await settle(fresh.id);
    // The server clock moves in whole seconds; make the next run distinguishable.
    await new Promise((r) => setTimeout(r, 1100));
    await call(`/api/alerts/watches/${fresh.id}/check`, "POST");
    await settle(fresh.id, first.lastCheckedAt);
    const news = await call<W>("/api/alerts/watches", "POST", {
      query: "iss astronauts",
      vertical: "news",
      confirm: true,
      providers: providers("news"),
    });
    await settle(news.id);
    await call(`/api/alerts/watches/${news.id}`, "PUT", { paused: true });
  });
}

/** Pins alert timestamps relative to the shots clock so relative times are stable. */
async function pinAlertTimes(page: Page) {
  const at = (offsetMs: number) => new Date(FIXED_TIME.getTime() + offsetMs).toISOString();
  const pin = (o: Record<string, unknown>) => {
    if ("lastCheckedAt" in o && o.lastCheckedAt) o.lastCheckedAt = at(-2 * 3_600_000);
    if ("nextCheckAt" in o && o.nextCheckAt) o.nextCheckAt = at(22 * 3_600_000);
    if ("checkAvailableAt" in o) delete o.checkAvailableAt;
    if ("createdAt" in o) o.createdAt = at(-26 * 3_600_000);
    if ("foundAt" in o) o.foundAt = at(-2 * 3_600_000);
  };
  await page.route("**/api/alerts/{watches,items}*", async (route) => {
    const response = await route.fetch();
    const body = (await response.json()) as unknown;
    const list = Array.isArray(body) ? body : ((body as { items: unknown[] }).items ?? []);
    for (const o of list) pin(o as Record<string, unknown>);
    await route.fulfill({ response, json: body });
  });
}

test.describe("shots: alerts inbox", () => {
  test.skip(noneAlertsViews.length === 0, "alerts not selected");

  test("capture a seeded alerts inbox", async ({ page }) => {
    const outDir = getOutDir();
    await page.goto("/");
    await seedAlerts(page);
    await preparePage(page);
    await pinAlertTimes(page);

    for (const theme of selectedThemes) {
      await page.evaluate((t) => localStorage.setItem("ze.theme", t), theme);
      for (const vp of selectedWidths) {
        await page.setViewportSize({ width: vp.width, height: vp.height });
        await page.goto("/alerts");
        await expect(page.getByRole("link", { name: /^Unread: / })).toHaveCount(1);
        await expect(page.getByText("Paused. Nothing is searched")).toBeVisible();
        await capture(page, outDir, "alerts", theme, vp.name);
      }
    }
  });
});

test.describe("shots: key auth", () => {
  test.use({ stackOptions: { auth: "key", setup: false } });
  test.skip(keyViews.length === 0, "no key-mode views selected");

  test("capture key-mode screens", async ({ page, stack }) => {
    const outDir = getOutDir();
    await preparePage(page);
    await page.goto("/");

    for (const theme of selectedThemes) {
      await page.evaluate((t) => localStorage.setItem("ze.theme", t), theme);
      for (const vp of selectedWidths) {
        await page.setViewportSize({ width: vp.width, height: vp.height });
        for (const view of keyViews) {
          if (view === "sign-in") {
            await page.goto("/");
            await expect(
              page.getByRole("heading", { name: "Private search profiles" }),
            ).toBeVisible();
          } else if (view === "claim") {
            await page.goto(stack.links.claim!);
            await expect(
              page.getByRole("heading", { name: "Claim your personal profile" }),
            ).toBeVisible();
          } else if (view === "manage") {
            await page.goto("/manage");
            await expect(
              page.getByRole("heading", { name: "Installation management" }),
            ).toBeVisible();
          }
          await capture(page, outDir, view, theme, vp.name);
        }
      }
    }
  });
});

test.describe("shots: setup wizard", () => {
  test.use({ stackOptions: { auth: "", setup: true } });
  test.skip(setupViews.length === 0, "setup view not selected");

  test("capture first-run setup screen", async ({ page, stack }) => {
    const outDir = getOutDir();
    await preparePage(page);
    await page.goto(stack.links.setup!);
    await expect(
      page.getByRole("heading", { name: "How will people reach ze-search?" }),
    ).toBeVisible();

    for (const theme of selectedThemes) {
      await page.evaluate((t) => localStorage.setItem("ze.theme", t), theme);
      for (const vp of selectedWidths) {
        await page.setViewportSize({ width: vp.width, height: vp.height });
        await page.goto("/setup");
        await expect(
          page.getByRole("heading", { name: "How will people reach ze-search?" }),
        ).toBeVisible();
        await capture(page, outDir, "setup", theme, vp.name);
      }
    }
  });
});

test.describe("shots: translation", () => {
  test.skip(noneTranslateViews.length === 0, "no translation views selected");

  test("capture translation views", async ({ page, stack }) => {
    const outDir = getOutDir();
    await preparePage(page);
    const dictionary = `${stack.url}/api/japanese/settings`;
    await page.request.put(dictionary, { data: { enabled: true } });
    await expect
      .poll(async () => (await (await page.request.get(dictionary)).json()).installed)
      .toBe(true);
    // A base binary from before the feature searches instead.
    const on = await page.request.put(`${stack.url}/api/translate/settings`, {
      data: { enabled: true, url: stack.stub },
    });
    await page.goto("/");

    const queries = {
      translate: "translate where is the nearest bakery to japanese",
      "translate-dictionary": "good morning in japanese",
      "translate-readings": "translate where is the nearest bakery to japanese",
      "translate-readings-below": "translate where is the nearest bakery to japanese",
      "translate-readings-word": "translate where is the nearest bakery to japanese",
      "translate-ai": "translate where is the nearest bakery to japanese",
      "translate-ai-polite": "translate where is the nearest bakery to japanese",
      "translate-ai-explain": "translate where is the nearest bakery to japanese",
      "translate-offer": "subtitles in french",
      "translate-offer-japanese": "どうぞお気軽にご覧下さい",
      "translate-waiting": "translate どうぞ zz-slow。 to french",
    };
    for (const theme of selectedThemes) {
      await page.evaluate((t) => localStorage.setItem("ze.theme", t), theme);
      for (const vp of selectedWidths) {
        await page.setViewportSize({ width: vp.width, height: vp.height });
        for (const view of noneTranslateViews) {
          if (view === "settings-translate") {
            await openSettingsSection(page, on.ok() ? "translate" : "japanese");
          } else {
            const q = queries[view as keyof typeof queries];
            const readings = view.startsWith("translate-readings") || view.endsWith("polite");
            const ai = await page.request.put(`${stack.url}/api/ai/config`, {
              data: {
                enabled: view.startsWith("translate-ai"),
                baseUrl: `${stack.stub}/v1`,
                model: "stub-model",
                maxTokens: 0,
                readPages: false,
              },
            });
            expect(ai.ok()).toBe(true);
            await page.evaluate(
              (v) => localStorage.setItem("ze.readings", v),
              !readings ? "off" : view.endsWith("below") ? "below" : "above",
            );
            await page.goto(`/search?q=${encodeURIComponent(q)}`);
            await expect(page.getByRole("main").getByRole("link").first()).toBeVisible();
            if (view === "translate-waiting") {
              // Long enough for the message about a service that is starting.
              await page.waitForTimeout(2500);
            } else if (on.ok() && !view.startsWith("translate-offer")) {
              await expect(
                page
                  .getByRole("region", { name: "Translation" })
                  .getByRole("button", { name: "Copy" }),
              ).toBeVisible();
              // A base binary from before readings only has the text.
              const switched = page.getByRole("button", { name: "Readings" });
              const action = view.endsWith("polite") ? "Polite" : "Explain";
              const press = page.getByRole("button", { name: action, exact: true });
              if (view.startsWith("translate-ai-") && (await press.count())) {
                await press.click();
                await expect(page.getByRole("button", { name: "Copy" })).toHaveCount(2);
                await press.blur();
              }
              if (readings && (await switched.count())) {
                await expect(page.locator("rt").first()).toBeVisible();
                if (view.endsWith("word")) {
                  await page.getByRole("button", { name: "近い" }).click();
                  await expect(page.getByRole("dialog")).toContainText("near");
                }
              }
            }
          }
          await capture(page, outDir, view, theme, vp.name);
        }
      }
    }
  });
});
