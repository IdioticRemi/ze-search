import { expect, given, test, then, when, type Stack } from "./fixtures.ts";
import type { Page } from "@playwright/test";

const card = (page: Page) => page.getByRole("region", { name: "Weather" });
const RESULT = "axum - Rust - Docs.rs";
const UNAVAILABLE = "The weather is unavailable right now.";

/** What Open-Meteo would have been sent so far. */
const sent = async (stack: Stack) =>
  ((await (await fetch(`${stack.stub}/stub/weather`)).json()) as string[]).map(
    (q) => new URLSearchParams(q),
  );

async function setHome(page: Page, homeArea: Record<string, unknown>) {
  const prefs = (await (await page.request.get("/api/prefs")).json()) as object;
  const saved = await page.request.put("/api/prefs", { data: { ...prefs, homeArea } });
  expect(saved.ok()).toBe(true);
}

async function turnOn(page: Page) {
  await page.goto("/settings#search");
  const toggle = page.getByRole("switch", { name: "Weather for your home area" });
  const saved = page.waitForResponse(
    (r) => r.url().endsWith("/api/prefs") && r.request().method() === "PUT",
  );
  await toggle.click();
  await saved;
  await expect(toggle).toHaveAttribute("aria-checked", "true");
}

test("the weather for the home area, once it is turned on", async ({ page, stack }) => {
  await given("a new installation with a home area", async () => {
    await setHome(page, { label: "Ghent", lat: 51.054321, lon: 3.717424, countryCode: "be" });
  });
  await when("I search for the weather", async () => {
    await page.goto("/search?q=weather");
    await expect(page.getByRole("link", { name: RESULT })).toBeVisible();
  });
  await then("it is an ordinary search, and nothing was sent", async () => {
    await expect(card(page)).toHaveCount(0);
    expect((await page.request.get("/api/weather")).status()).toBe(404);
    expect(await sent(stack)).toEqual([]);
  });
  await when("I turn the weather on in Settings and search again", async () => {
    await turnOn(page);
    expect(await sent(stack)).toEqual([]);
    await page.goto("/search?q=weather");
  });
  await then("the forecast is above the results, with its source", async () => {
    await expect(card(page)).toContainText("Ghent");
    await expect(card(page)).toContainText("Partly cloudy");
    await expect(card(page)).toContainText("Sunrise");
    const hours = card(page).getByRole("region", { name: "Next 12 hours" });
    await expect(hours.getByRole("listitem")).toHaveCount(12);
    await expect(card(page).getByRole("link", { name: /Open-Meteo/ })).toBeVisible();
    await expect(page.getByRole("link", { name: RESULT })).toBeVisible();
  });
  await when("I ask about tomorrow in French", async () => {
    await page.getByRole("combobox", { name: "Search" }).fill("météo demain");
    await page.keyboard.press("Enter");
  });
  await then("the card shows tomorrow, from the same forecast", async () => {
    await expect(card(page)).toContainText("Tomorrow, ");
    const requests = await sent(stack);
    expect(requests).toHaveLength(1);
    expect(requests[0].get("latitude")).toBe("51.1");
    expect(requests[0].get("longitude")).toBe("3.7");
    expect(requests[0].toString()).not.toMatch(/Ghent|51\.05|3\.71/);
  });
  await when("a search is about another place, or the word", async () => {
    await page.goto("/search?q=weather+paris");
    await expect(page.getByRole("link", { name: RESULT })).toBeVisible();
    await expect(card(page)).toHaveCount(0);
    await page.goto("/search?q=define+weather");
  });
  await then("the weather card stays out of the way", async () => {
    await expect(page.getByRole("region", { name: "Definition" })).toBeVisible();
    await expect(card(page)).toHaveCount(0);
  });
});

test("a missing home area or forecast is one line above the results", async ({ page }) => {
  await given("the weather is on without a home area", async () => {
    await turnOn(page);
  });
  await when("I search for the weather", async () => {
    await page.goto("/search?q=weather");
  });
  await then("a link leads to the setting", async () => {
    await page.getByRole("link", { name: "home area" }).click();
    await expect(page.getByRole("searchbox", { name: "Home area" })).toBeVisible();
  });
  await when("the forecast for my home area fails", async () => {
    await setHome(page, { label: "South Pole", lat: -90, lon: 0 });
    await page.goto("/search?q=weather");
  });
  await then("it says so, and the results are there", async () => {
    await expect(page.getByText(UNAVAILABLE)).toBeVisible();
    await expect(page.getByRole("link", { name: RESULT })).toBeVisible();
  });
  await when("I move somewhere that has one", async () => {
    await setHome(page, { label: "New York", lat: 40.71, lon: -74.01, countryCode: "us" });
    await page.goto("/search?q=weather");
  });
  await then("the forecast is back, in Fahrenheit", async () => {
    await expect(page.getByText(UNAVAILABLE)).toHaveCount(0);
    await expect(card(page)).toContainText("New York");
    await expect(card(page)).toContainText("48°F");
  });
});

test.describe("away from home", () => {
  // Another time zone than the home area's, which adds its name to the sun times.
  test.use({ timezoneId: "America/New_York" });

  test("the weather card fits a small phone", async ({ page }) => {
    await given("a small phone with the weather on", async () => {
      await page.setViewportSize({ width: 320, height: 640 });
      await setHome(page, {
        label: "Llanfairpwllgwyngyllgogerychwyrndrobwllllantysiliogogogoch",
        lat: 53.22,
        lon: -4.2,
      });
      await turnOn(page);
    });
    await when("I search for the weather", async () => {
      await page.goto("/search?q=weather");
      await expect(card(page)).toContainText("Partly cloudy");
    });
    await then("only the hours scroll sideways, from the keyboard too", async () => {
      const overflow = await page.evaluate(
        () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
      );
      expect(overflow).toBeLessThanOrEqual(0);
      const hours = card(page).getByRole("region", { name: "Next 12 hours" });
      await hours.focus();
      await page.keyboard.press("ArrowRight");
      await expect.poll(() => hours.evaluate((el) => el.scrollLeft)).toBeGreaterThan(0);
    });
  });
});
