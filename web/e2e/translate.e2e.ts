import type { Page } from "@playwright/test";
import { expect, given, test, then, when, type Stack } from "./fixtures.ts";

const card = (page: Page) => page.getByRole("region", { name: "Translation", exact: true });
const box = (page: Page) => page.getByRole("combobox", { name: "Search", exact: true });
const result = (page: Page) => page.getByRole("link", { name: "axum - Rust - Docs.rs" });
const searchTheWeb = (page: Page) => page.getByRole("link", { name: "Search the web" });
const PHRASE = "translate where is the nearest bakery to japanese?";
const POLITE = "一番近いパン屋はどこにありますか？";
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

async function enableAI(page: Page, stack: Stack, enabled = true) {
  const ai = await page.request.put(`${stack.url}/api/ai/config`, {
    data: {
      enabled,
      baseUrl: `${stack.stub}/v1`,
      model: "stub-model",
      maxTokens: 0,
      readPages: false,
    },
  });
  expect(ai.ok()).toBe(true);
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
    await enableAI(page, stack);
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
  await when("I press Polite", async () => {
    await card(page).getByRole("button", { name: "Polite" }).click();
  });
  await then("that is one AI request, and still no search", async () => {
    await expect(card(page).getByText(POLITE)).toBeVisible();
    const now = await reached(stack);
    expect(now.ai).toBe(before.ai + 1);
    expect(now.searches).toBe(before.searches);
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
    expect(now.ai).toBe(before.ai + 1);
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
    await expect(card(page).getByText("Translating…")).toBeVisible();
    await expect(card(page).getByText("may be starting up")).toBeVisible();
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

test("Japanese needs no spaces, and goes into the profile's language", async ({ page, stack }) => {
  const sentence = "どうぞお気軽にご覧下さい";
  await given("a translation service", () => setUp(page, stack));
  await when("I end a Japanese sentence and keep typing in English", async () => {
    await page.goto(at(`translate ${sentence}。in english`));
  });
  await then("it is translated, not searched", async () => {
    await expect(card(page).getByText("Please feel free to look around.")).toBeVisible();
    expect((await reached(stack)).searches).toBe(0);
  });
  await when("I search the sentence on its own", async () => {
    await page.goto(at(sentence));
  });
  await then("it is searched, with a Translate button", async () => {
    await expect(page.getByRole("button", { name: `Translate “${sentence}”` })).toBeVisible();
    expect((await reached(stack)).searches).toBe(1);
  });
  await when("I choose to translate into French", async () => {
    await page.goto("/settings#search");
    const saved = page.waitForResponse(
      (r) => r.url().endsWith("/api/prefs") && r.request().method() === "PUT",
    );
    await page.getByRole("combobox", { name: "Translate into" }).click();
    await page.getByRole("option", { name: "French" }).click();
    await saved;
    await page.goto(at(`translate ${sentence}`));
  });
  await then("a request that names no language goes into French", async () => {
    await expect(card(page).getByText(`[FR] ${sentence}`)).toBeVisible();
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

test("on a phone, AI gives a polite, casual or explained version when asked", async ({
  page,
  stack,
}) => {
  const press = (name: string) => card(page).getByRole("button", { name, exact: true }).click();
  const output = (name: string) => card(page).getByRole("group", { name: `${name} by AI` });
  const sent: unknown[] = [];
  page.on("request", (r) => {
    if (r.url().endsWith("/api/ai/translation")) sent.push(r.postDataJSON());
  });
  await given("a phone, a translation service, readings and AI", async () => {
    await page.setViewportSize({ width: 360, height: 740 });
    const japanese = `${stack.url}/api/japanese/settings`;
    await page.request.put(japanese, { data: { enabled: true } });
    await expect
      .poll(async () => (await (await page.request.get(japanese)).json()).readings)
      .toBe(true);
    await setUp(page, stack);
    await enableAI(page, stack);
    await page.goto(at(PHRASE));
    await expect(card(page).getByText(ANSWER)).toBeVisible();
    await card(page).getByRole("button", { name: "Readings" }).click();
    expect((await reached(stack)).ai).toBe(0);
  });
  await when("I press Casual", () => press("Casual"));
  await then("a labelled casual version shows below the translation", async () => {
    await expect(output("Casual version")).toContainText("stub-model");
    await expect(output("Casual version").locator("rt")).toHaveText(["いちばん", "ちか", "や"]);
    await expect(card(page).locator("p[lang=ja]")).toHaveCount(2);
    expect(sent).toEqual([
      {
        action: "casual",
        phrase: "where is the nearest bakery",
        translation: ANSWER,
        from: "en",
        to: "ja",
      },
    ]);
    expect((await reached(stack)).ai).toBe(1);
  });
  await when("I copy it", async () => {
    await page.context().grantPermissions(["clipboard-read", "clipboard-write"]);
    await output("Casual version").getByRole("button", { name: "Copy" }).click();
  });
  await then("the clipboard has it without readings", async () => {
    await expect(output("Casual version").getByRole("button", { name: "Copied" })).toBeVisible();
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(
      "一番近いパン屋はどこ？",
    );
  });
  await when("I press Explain, and Casual again", async () => {
    await press("Explain");
    await expect(output("Explanation")).toContainText("means “nearest”");
    await press("Casual");
    await expect(output("Casual version")).toBeVisible();
  });
  await then("each action made one request, and nothing overflows", async () => {
    expect((await reached(stack)).ai).toBe(2);
    expect((await reached(stack)).searches).toBe(0);
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(overflow).toBeLessThanOrEqual(0);
  });
  await when("I translate it to another language", async () => {
    await card(page).getByRole("combobox", { name: "To" }).click();
    await page.getByRole("option", { name: "French" }).click();
    await expect(card(page).getByText("[FR] where is the nearest bakery")).toBeVisible();
  });
  await then("the AI answers are gone", async () => {
    await expect(card(page).getByText("by AI")).toHaveCount(0);
    expect((await reached(stack)).ai).toBe(2);
  });
  await when("I stop an answer", async () => {
    await page.goto(at("translate my zz-ai-stop greeting to french"));
    await press("Polite");
    await expect(output("Polite version")).toContainText("一番近い");
    await output("Polite version").getByRole("button", { name: "Stop generating" }).click();
  });
  await then("what came stays, and I can ask again", async () => {
    await expect(output("Polite version").getByText("Stopped.")).toBeVisible();
    await expect(output("Polite version")).toBeFocused();
    expect((await reached(stack)).ai).toBe(3);
    await output("Polite version").getByRole("button", { name: "Ask again" }).click();
    await expect(output("Polite version")).toContainText(POLITE);
    expect((await reached(stack)).ai).toBe(4);
  });
  await when("the endpoint fails", async () => {
    await page.goto(at("translate my zz-ai-error greeting to french"));
    await press("Explain");
  });
  await then("the card says so, and the translation stays", async () => {
    await expect(output("Explanation").getByRole("alert")).toContainText("reported an error");
    await expect(card(page).getByText("[FR] my zz-ai-error greeting")).toBeVisible();
  });
  await when("AI is turned off", async () => {
    await enableAI(page, stack, false);
    const status = page.waitForResponse((r) => r.url().endsWith("/api/ai/status"));
    await page.goto(at(PHRASE));
    await status;
    await expect(card(page).getByRole("button", { name: "Copy" })).toBeVisible();
  });
  await then("the actions are gone", async () => {
    await expect(card(page).getByRole("button", { name: "Polite" })).toHaveCount(0);
  });
});
