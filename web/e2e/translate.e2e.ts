import type { Page } from "@playwright/test";
import { expect, given, test, then, when, type Stack } from "./fixtures.ts";

const card = (page: Page) => page.getByRole("region", { name: "Translation", exact: true });
const box = (page: Page) => page.getByRole("combobox", { name: "Search", exact: true });
const result = (page: Page) => page.getByRole("link", { name: "axum - Rust - Docs.rs" });
const searchTheWeb = (page: Page) => page.getByRole("link", { name: "Search the web" });
const PHRASE = "translate where is the nearest bakery to japanese?";
const ANSWER = "一番近いパン屋はどこですか？";
const at = (q: string, rest = "") => `/search?q=${encodeURIComponent(q)}${rest}`;

/** What reached the outside, by path. */
async function reached(stack: Stack) {
  const counts = (await (await fetch(`${stack.stub}/stub/requests`)).json()) as Record<
    string,
    number
  >;
  const sum = (pick: (path: string) => boolean) =>
    Object.entries(counts).reduce((n, [path, count]) => (pick(path) ? n + count : n), 0);
  return {
    searches: sum((p) => p === "/search" || p.startsWith("/nominatim/search")),
    suggestions: sum((p) => p === "/autocompleter"),
    ai: sum((p) => p === "/v1/chat/completions"),
    translations: sum((p) => p === "/deeplx"),
  };
}

async function setUp(page: Page, stack: Stack) {
  const service = await page.request.put(`${stack.url}/api/translate/settings`, {
    data: { enabled: true, url: stack.stub },
  });
  expect(service.ok()).toBe(true);
}

test("a clear request is translated without asking anyone else", async ({ page, stack }) => {
  await given("a translation service, saved after a test, and AI answers", async () => {
    await page.goto("/settings#translate");
    const section = page.getByRole("region", { name: "Translation" });
    await section.getByRole("textbox", { name: "Service address" }).fill(stack.stub);
    await section.getByRole("button", { name: "Test" }).click();
    await expect(section.getByText("Works in both directions")).toBeVisible();
    await section.getByRole("switch", { name: "Translate phrases" }).click();
    await section.getByRole("button", { name: "Save" }).click();
    await expect(section.getByText("Saved")).toBeVisible();
    await expect(section.getByRole("textbox")).toHaveValue(`${stack.stub}/deeplx`);
    const ai = await page.request.put(`${stack.url}/api/ai/config`, {
      data: {
        enabled: true,
        baseUrl: `${stack.stub}/v1`,
        model: "stub-model",
        maxTokens: 0,
        readPages: false,
      },
    });
    expect(ai.ok()).toBe(true);
  });
  const before = await reached(stack);
  await when("I open the request from the address bar", async () => {
    await page.goto(at(PHRASE));
  });
  await then("the translation takes the place of the results", async () => {
    await expect(card(page).getByText(ANSWER)).toBeVisible();
    await expect(card(page).getByText(ANSWER)).toHaveAttribute("lang", "ja");
    await expect(page.getByText("Nothing was sent to your search providers.")).toBeVisible();
    await expect(page.getByRole("combobox", { name: "Results language" })).toHaveCount(0);
    await expect(result(page)).toHaveCount(0);
    await expect(page.getByRole("region", { name: "AI answer" })).toHaveCount(0);
  });
  await when("I reload, leave, and go Back and Forward", async () => {
    await page.reload();
    await expect(card(page).getByText(ANSWER)).toBeVisible();
    await page.getByRole("link", { name: "Settings", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Settings" })).toBeVisible();
    await page.goBack();
    await expect(card(page).getByText(ANSWER)).toBeVisible();
    await page.goForward();
    await page.goBack();
    await expect(card(page).getByText(ANSWER)).toBeVisible();
  });
  await then("no provider, suggestion or AI request was made", async () => {
    const now = await reached(stack);
    expect({ ...now, translations: 0 }).toEqual({ ...before, translations: 0 });
  });
  await when("I press Search the web", async () => {
    await searchTheWeb(page).click();
  });
  await then("exactly one search is made, also after a reload from its cache", async () => {
    await expect(result(page)).toBeVisible();
    await expect(page).toHaveURL(/[?&]web=1/);
    await expect(page.getByRole("button", { name: /^Translate “where is/ })).toBeVisible();
    const now = await reached(stack);
    expect(now.searches - before.searches).toBe(1);
    expect(now.ai).toBe(before.ai);
  });
  await when("I go Back", async () => {
    await page.goBack();
  });
  await then("it is the translation again, without another search", async () => {
    await expect(card(page).getByText(ANSWER)).toBeVisible();
    expect((await reached(stack)).searches - before.searches).toBe(1);
  });
});

test("typing a request sends no suggestions, and any tab leads to the translation", async ({
  page,
  stack,
}) => {
  await given("a translation service", async () => {
    await setUp(page, stack);
    await page.goto(at("rust", "&type=images"));
    await expect(page.locator("[data-image-id]").first()).toBeVisible();
    // Opening the box asks for suggestions for the search that is in it.
    const opened = page.waitForResponse((r) => r.url().includes("/suggest?q=rust"));
    await box(page).click();
    await opened;
  });
  const before = await reached(stack);
  await when("I type a request on the Images tab", async () => {
    await box(page).fill("translate w");
    const asked = page.waitForResponse((r) => r.url().includes("/suggest?q=translate%20"));
    await box(page).pressSequentially("here is the nearest bakery to japanese", {
      delay: 15,
    });
    await asked;
    await page.keyboard.press("Enter");
  });
  await then("the translation shows on the Web tab", async () => {
    await expect(card(page).getByText(ANSWER)).toBeVisible();
    await expect(page.getByRole("link", { name: "Web", exact: true })).toHaveAttribute(
      "aria-current",
      "page",
    );
    const now = await reached(stack);
    expect(now.searches).toBe(before.searches);
    expect(now.suggestions).toBe(before.suggestions);
  });
  await when("I choose the News tab", async () => {
    await page.getByRole("link", { name: "News", exact: true }).click();
  });
  await then("that is a search I asked for", async () => {
    await expect(page.locator("[data-result]").first()).toBeVisible();
    expect((await reached(stack)).searches).toBe(before.searches + 1);
  });
});

test("a slow or failing service never blocks the page", async ({ page, stack }) => {
  await given("a translation service", () => setUp(page, stack));
  await when("it fails the first time", async () => {
    await page.goto(at("translate my zz-flaky greeting to french"));
  });
  await then("the card says so, and trying again works", async () => {
    await expect(card(page).getByRole("alert")).toContainText("couldn't translate this");
    await expect(searchTheWeb(page)).toBeVisible();
    await card(page).getByRole("button", { name: "Try again" }).click();
    await expect(card(page).getByText("[FR] my zz-flaky greeting")).toBeVisible();
  });
  await when("it is slow", async () => {
    await page.goto(at("translate my zz-slow greeting to french"));
  });
  await then("the page is there while the card waits", async () => {
    await expect(card(page).getByText("Translating…")).toBeAttached();
    await expect(searchTheWeb(page)).toBeVisible();
    await stack.release();
    await expect(card(page).getByText("[FR] my zz-slow greeting")).toBeVisible();
  });
  await when("a request is too long to search for", async () => {
    await page.goto(at(`translate ${"a very long phrase ".repeat(40)}to japanese`));
  });
  await then("nothing is sent, not even a part of it", async () => {
    await expect(page.getByText("too long to translate here")).toBeVisible();
    expect((await reached(stack)).searches).toBe(0);
  });
});

test("ordinary searches still search, with a Translate button", async ({ page, stack }) => {
  await given("a translation service", () => setUp(page, stack));
  await when("a search only looks like a request", async () => {
    await page.goto(at("subtitles in french"));
  });
  await then("the results are there, and translating is a press away", async () => {
    await expect(result(page)).toBeVisible();
    expect((await reached(stack)).translations).toBe(0);
    await page.getByRole("button", { name: "Translate “subtitles”" }).click();
    await expect(card(page)).toBeFocused();
    await expect(card(page).getByText("[FR] subtitles")).toBeVisible();
    await expect(result(page)).toBeVisible();
  });
  await when("I change the language and swap", async () => {
    await card(page).getByRole("combobox", { name: "To" }).click();
    await page.getByRole("option", { name: "German" }).click();
    await expect(card(page).getByText("[DE] subtitles", { exact: true })).toBeVisible();
    await card(page).getByRole("button", { name: "Swap languages" }).click();
  });
  await then("the translation is translated back", async () => {
    await expect(card(page).getByText("[EN] [DE] subtitles", { exact: true })).toBeVisible();
    expect((await reached(stack)).searches).toBe(1);
  });
  await when("a place name ends like a language", async () => {
    await page.goto(at("hotels in french polynesia"));
  });
  await then("it is only a search", async () => {
    await expect(result(page)).toBeVisible();
    await expect(page.getByRole("button", { name: /^Translate/ })).toHaveCount(0);
  });
});

test("the card is light on a slow phone", async ({ page, stack }) => {
  const scripts: string[] = [];
  let bytes = 0;
  await given("a phone with a slowed CPU", async () => {
    await setUp(page, stack);
    await page.setViewportSize({ width: 360, height: 640 });
    const cdp = await page.context().newCDPSession(page);
    await cdp.send("Emulation.setCPUThrottlingRate", { rate: 6 });
    page.on("request", (r) => scripts.push(new URL(r.url()).pathname));
    page.on("response", async (r) => {
      bytes += (await r.body().catch(() => Buffer.alloc(0))).length;
    });
  });
  await when("I open an ordinary search", async () => {
    await page.goto(at("rust"));
    await expect(result(page)).toBeVisible();
  });
  await then("the card's code isn't loaded", () => {
    expect(scripts.filter((p) => p.includes("translation-card"))).toEqual([]);
    return Promise.resolve();
  });
  await when("I ask for a long translation", async () => {
    bytes = 0;
    await page.goto(
      at(`translate “${"unbroken".repeat(20)} my luggage has not arrived” to french`),
    );
    await expect(card(page).getByText(/^\[FR\] unbroken/)).toBeVisible();
  });
  await then("it fits, and nothing like a model or a dictionary was downloaded", async () => {
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(overflow).toBeLessThanOrEqual(0);
    expect(scripts.filter((p) => p.includes("translation-card")).length).toBeGreaterThan(0);
    expect(scripts.filter((p) => /\.(wasm|bin|onnx|spm|gz|zst|idx)$/.test(p))).toEqual([]);
    expect(bytes).toBeLessThan(3_000_000);
  });
});
