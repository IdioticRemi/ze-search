import { expect, given, test, then, when } from "./fixtures.ts";
import type { Page } from "@playwright/test";

const card = (page: Page) => page.getByRole("region", { name: "Japanese dictionary" });
const RESULT = "axum - Rust - Docs.rs";

async function turnOn(page: Page) {
  await page.goto("/settings#japanese");
  await page.getByRole("switch", { name: "Look up Japanese words" }).click();
  await expect(page.getByText(/words, dictionary of 2026-12-21/)).toBeVisible();
}

test("Japanese words are looked up once the dictionary is turned on", async ({ page }) => {
  await given("a new installation", async () => {
    const answered = page.waitForResponse((r) => r.url().endsWith("/api/japanese"));
    await page.goto("/search?q=猫");
    expect(await (await answered).json()).toEqual({ entries: [] });
    await expect(page.getByRole("link", { name: RESULT })).toBeVisible();
    await expect(card(page)).toHaveCount(0);
  });
  await when("I turn the Japanese dictionary on in Settings", async () => {
    await page.goto("/settings#japanese");
    await expect(page.getByText("GitHub sees this server's address")).toBeVisible();
    await turnOn(page);
  });
  await then(
    "a Japanese word shows its reading, romaji and meaning above the results",
    async () => {
      await page.goto("/search?q=一人");
      await expect(card(page).getByRole("heading", { name: "一人" })).toHaveAttribute("lang", "ja");
      await expect(card(page)).toContainText("ひとり");
      await expect(card(page)).toContainText("hitori");
      await expect(card(page)).toContainText("one person");
      await expect(card(page).getByRole("link", { name: "CC BY-SA 4.0" })).toBeVisible();
      await expect(page.getByRole("link", { name: RESULT })).toBeVisible();
    },
  );
  await when("I search for a phrase in English", async () => {
    await page.getByRole("combobox", { name: "Search" }).fill("good morning in japanese");
    await page.keyboard.press("Enter");
  });
  await then("the set phrase takes the place of the results, with how polite it is", async () => {
    const translation = page.getByRole("region", { name: "Translation" });
    await expect(translation.getByRole("heading", { name: "おはようございます" })).toBeVisible();
    await expect(translation).toContainText("polite");
    await expect(page.getByRole("link", { name: "Search the web" })).toBeVisible();
    await expect(page.getByRole("link", { name: RESULT })).toHaveCount(0);
    await expect(card(page)).toHaveCount(0);
  });
  await when("I search for a word with several readings", async () => {
    await page.goto("/search?q=辛い");
  });
  await then("each reading has its own meaning, and the rest is a click away", async () => {
    await expect(card(page)).toContainText("karai");
    await expect(card(page)).toContainText("tsurai");
    await card(page).getByRole("button", { name: "Show 1 more word" }).click();
    await expect(card(page)).toContainText("zurai");
  });
  await when("I type romaji", async () => {
    await page.goto("/search?q=arigatou");
  });
  await then("the word is found by its sound", async () => {
    await expect(card(page).getByRole("heading", { name: "ありがとう" })).toBeVisible();
  });
  await when("a search only looks like a request", async () => {
    const answered = page.waitForResponse((r) => r.url().endsWith("/api/japanese"));
    await page.goto("/search?q=best+books+in+japanese");
    expect((await answered).status()).toBe(200);
  });
  await then("it is an ordinary search", async () => {
    await expect(page.getByRole("link", { name: RESULT })).toBeVisible();
    await expect(card(page)).toHaveCount(0);
  });
  await when("I turn the dictionary off again", async () => {
    await page.goto("/settings#japanese");
    const toggle = page.getByRole("switch", { name: "Look up Japanese words" });
    await toggle.click();
    await expect(toggle).toHaveAttribute("aria-checked", "false");
    await expect(page.getByText(/words, dictionary of/)).toHaveCount(0);
  });
  await then("words are no longer looked up", async () => {
    const answered = page.waitForResponse((r) => r.url().endsWith("/api/japanese"));
    await page.goto("/search?q=猫");
    expect(await (await answered).json()).toEqual({ entries: [] });
    await expect(card(page)).toHaveCount(0);
  });
});

test("the Japanese card fits a phone", async ({ page }) => {
  await given("a phone with the dictionary on", async () => {
    await page.setViewportSize({ width: 320, height: 640 });
    await turnOn(page);
  });
  await when("I look up a long phrase", async () => {
    await page.goto("/search?q=おはようございます");
    await expect(card(page)).toBeVisible();
  });
  await then("nothing scrolls sideways", async () => {
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(overflow).toBeLessThanOrEqual(0);
  });
});
