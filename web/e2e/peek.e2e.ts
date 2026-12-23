import type { Page } from "@playwright/test";
import { expect, given, test, then, when, type Stack } from "./fixtures.ts";

const link = (page: Page, name: string) => page.getByRole("link", { name, exact: true });
const peekButton = (page: Page, title: string) =>
  page.getByRole("button", { name: `Peek at ${title}`, exact: true });
/** The side panel on wide screens. */
const panel = (page: Page) => page.getByRole("complementary").filter({ has: closeButton(page) });
const closeButton = (page: Page) => page.getByRole("button", { name: "Close Peek" });

/** Hosts whose pages the server requested, in order. */
const fetched = async (stack: Stack) =>
  (await (await fetch(`${stack.stub}/stub/pages`)).json()) as string[];

async function openResults(page: Page, type = "") {
  await page.goto(`/search?q=zz-peek+tides${type}`);
  await expect(peekButton(page, "How tides work")).toBeVisible();
}

test("keyboard: peek at an article, move on, peek again, and return to the same place", async ({
  page,
  stack,
}) => {
  const dialogs: string[] = [];
  page.on("dialog", (d) => {
    dialogs.push(d.message());
    void d.dismiss();
  });
  await given("web results, hovered and stepped through with j and k", async () => {
    await openResults(page);
    await peekButton(page, "How tides work").hover();
    await page.keyboard.press("j");
    await page.keyboard.press("j");
    await page.keyboard.press("k");
    await expect(link(page, "How tides work")).toBeFocused();
    expect(await fetched(stack)).toEqual([]);
  });
  await when("I press p", async () => {
    await page.keyboard.press("p");
  });
  await then("the article opens beside the results as plain text", async () => {
    await expect(panel(page).getByRole("heading", { name: "How tides work" })).toBeFocused();
    await expect(panel(page).getByRole("status")).toHaveText("Page text loaded.");
    await expect(panel(page)).toContainText("tides.example · Mar 4, 2026");
    await expect(panel(page).getByRole("heading", { name: "Spring and neap" })).toBeVisible();
    await expect(panel(page).getByRole("link", { name: "tidal bulge" })).toHaveAttribute(
      "href",
      "https://tides.example/glossary/tidal-bulge?a=1&b=2",
    );
    await expect(panel(page)).toContainText("<script>alert('escaped')</script> stays plain text.");
    await expect(panel(page).getByRole("link", { name: "Open site" })).toHaveAttribute(
      "href",
      "https://tides.example/2026/how-tides-work",
    );
    await expect(panel(page).locator("script, img, iframe, [onclick]")).toHaveCount(0);
    await expect(panel(page).locator('a[href^="javascript:" i], a[href^="data:" i]')).toHaveCount(
      0,
    );
    expect(await fetched(stack)).toEqual(["tides.example"]);
  });
  await when("I press j to move to the next result", async () => {
    await page.keyboard.press("j");
  });
  await then("it is focused, and the open article stays until I ask", async () => {
    await expect(link(page, "Configuring a reverse proxy")).toBeFocused();
    await expect(panel(page).getByRole("heading", { name: "Spring and neap" })).toBeVisible();
    expect(await fetched(stack)).toEqual(["tides.example"]);
  });
  await when("I press p again", async () => {
    await page.keyboard.press("p");
  });
  await then("the panel shows the second article", async () => {
    await expect(
      panel(page).getByRole("heading", { name: "Configuring a reverse proxy" }).first(),
    ).toBeFocused();
    await expect(panel(page)).toContainText("reverse_proxy localhost:8080");
    expect(await fetched(stack)).toEqual(["tides.example", "proxy.example"]);
  });
  await when("I press Escape", async () => {
    await page.keyboard.press("Escape");
  });
  await then("the panel closes and that result has focus", async () => {
    await expect(closeButton(page)).toHaveCount(0);
    await expect(link(page, "Configuring a reverse proxy")).toBeFocused();
    await expect(page).toHaveURL(/\/search\?q=zz-peek/);
    expect(dialogs).toEqual([]);
  });
});

test("each page that can't be shown says why, and a timeout can be tried again", async ({
  page,
  stack,
}) => {
  await given("news results", async () => {
    await openResults(page, "&type=news");
  });
  for (const [title, reason] of [
    ["Annual tide report (PDF)", "This link isn't a web page."],
    ["Tide dashboard", "No readable text on this page."],
    ["Members' tide forum", "The site refused to send this page to ze-search."],
    ["Old tide tables", "doesn't use a secure (https) connection"],
  ]) {
    await when(`I peek at ${title}`, async () => {
      await peekButton(page, title).click();
    });
    await then("the reason and a way out are shown, with no retry", async () => {
      await expect(panel(page).getByRole("alert")).toContainText(reason);
      await expect(panel(page).getByRole("link", { name: "Open site" })).toBeVisible();
      await expect(panel(page).getByRole("button", { name: "Try again" })).toHaveCount(0);
    });
  }
  await when("I peek at a site that never answers", async () => {
    await peekButton(page, "Slow tide archive").click();
  });
  await then("it says so after a few seconds, without retrying by itself", async () => {
    await expect(panel(page).getByRole("alert")).toContainText("The site took too long", {
      timeout: 10_000,
    });
    expect(await fetched(stack)).toEqual([
      "pdf.example",
      "app.example",
      "refused.example",
      "slow.example",
    ]);
  });
  await when("I try again", async () => {
    await panel(page).getByRole("button", { name: "Try again" }).click();
  });
  await then("the page is read", async () => {
    await expect(panel(page).getByRole("heading", { name: "Spring and neap" })).toBeVisible();
  });
});

test.describe("on a phone", () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, colorScheme: "dark" });

  test("a sheet covers the results, takes focus and gives it back", async ({ page, stack }) => {
    const sheet = page.getByRole("dialog", { name: "How tides work" });
    await given("results in dark mode", async () => {
      await openResults(page);
    });
    await when("I tap Peek", async () => {
      await peekButton(page, "How tides work").tap();
    });
    await then("the article opens in a modal sheet that fits the screen", async () => {
      await expect(sheet.getByRole("heading", { name: "How tides work" })).toBeFocused();
      await expect(sheet.getByRole("heading", { name: "Spring and neap" })).toBeVisible();
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),
      ).toBe(true);
    });
    await when("I press j on a keyboard", async () => {
      await page.keyboard.press("j");
    });
    await then("the next result is shown, but not read", async () => {
      await expect(page.getByRole("dialog", { name: "Configuring a reverse proxy" })).toBeVisible();
      await expect(page.getByRole("button", { name: "Peek at this page" })).toBeVisible();
      expect(await fetched(stack)).toEqual(["tides.example"]);
    });
    await when("I press p", async () => {
      await page.keyboard.press("p");
    });
    await then("it is read", async () => {
      await expect(page.getByRole("dialog")).toContainText("reverse_proxy localhost:8080");
    });
    await when("I close the sheet", async () => {
      await closeButton(page).tap();
    });
    await then("the result it showed has focus", async () => {
      await expect(page.getByRole("dialog")).toHaveCount(0);
      await expect(link(page, "Configuring a reverse proxy")).toBeFocused();
    });
  });
});

test("Peek can be turned off, and then results have no Peek action", async ({ page, stack }) => {
  const toggle = page.getByRole("switch", { name: "Peek at results" });
  await given("Peek is on by default for a single owner", async () => {
    await page.goto("/settings#search");
    await expect(toggle).toBeChecked();
  });
  await when("I turn it off", async () => {
    await toggle.click();
    await expect(page.getByText("Saved", { exact: true })).toBeVisible();
  });
  await then("results have no Peek button and p does nothing", async () => {
    await page.goto("/search?q=zz-peek+tides");
    await expect(link(page, "How tides work")).toBeVisible();
    await expect(peekButton(page, "How tides work")).toHaveCount(0);
    await page.keyboard.press("j");
    await page.keyboard.press("p");
    await expect(closeButton(page)).toHaveCount(0);
    expect(await fetched(stack)).toEqual([]);
  });
});
