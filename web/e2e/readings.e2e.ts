import type { Page } from "@playwright/test";
import { expect, given, test, then, when, type Stack } from "./fixtures.ts";

const ANSWER = "一番近いパン屋はどこですか？";
const card = (page: Page) => page.getByRole("region", { name: "Translation", exact: true });
const answer = (page: Page) => card(page).locator("p[lang=ja]");
const toggle = (page: Page) => card(page).getByRole("button", { name: "Readings" });
const at = (q: string) => `/search?q=${encodeURIComponent(q)}`;

async function setUp(page: Page, stack: Stack) {
  const japanese = `${stack.url}/api/japanese/settings`;
  await page.request.put(japanese, { data: { enabled: true } });
  await expect
    .poll(async () => (await (await page.request.get(japanese)).json()).readings)
    .toBe(true);
  await page.request.put(`${stack.url}/api/translate/settings`, {
    data: { enabled: true, url: stack.stub },
  });
}

async function translations(stack: Stack) {
  const counts = (await (await fetch(`${stack.stub}/stub/requests`)).json()) as Record<
    string,
    number
  >;
  return counts["/deeplx"];
}

/** Readings asked from the server, from now on. */
function analyses(page: Page) {
  const asked: string[] = [];
  page.on("request", (r) => {
    if (r.url().endsWith("/api/japanese/readings")) asked.push(r.postData() ?? "");
  });
  return asked;
}

const height = async (page: Page) => (await answer(page).boundingBox())!.height;
const overflow = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

/** Selects the answer and copies it with the keyboard. */
async function copied(page: Page) {
  await page.context().grantPermissions(["clipboard-read", "clipboard-write"]);
  await answer(page).evaluate((p) => {
    const range = document.createRange();
    range.selectNodeContents(p);
    getSelection()!.removeAllRanges();
    getSelection()!.addRange(range);
  });
  await page.keyboard.press("ControlOrMeta+C");
  return page.evaluate(() => navigator.clipboard.readText());
}

test("readings show above or below the kanji of a translation", async ({ page, stack }) => {
  const asked = analyses(page);
  await given("the dictionary and a translation service", () => setUp(page, stack));
  let off = 0;
  await when("I translate a sentence", async () => {
    await page.goto(at("translate where is the nearest bakery to japanese"));
    await expect(answer(page)).toHaveText(ANSWER);
    off = await height(page);
  });
  await then("nothing is analysed while readings are off", async () => {
    await expect(toggle(page)).toHaveAttribute("aria-pressed", "false");
    await expect(page.locator("rt")).toHaveCount(0);
    expect(asked).toEqual([]);
  });
  const translated = await translations(stack);
  await when("I switch them on", () => toggle(page).click());
  await then("they are over the kanji only, and no line moves", async () => {
    await expect(answer(page).locator("rt")).toHaveText(["いちばん", "ちか", "や"]);
    await expect(answer(page).locator("ruby").nth(1)).toHaveText("近ちか");
    expect(await height(page)).toBe(off);
    expect(await translations(stack)).toBe(translated);
    const [rt, base] = await answer(page).evaluate((p) => {
      const rt = p.querySelector("rt")!;
      const range = document.createRange();
      range.selectNodeContents(rt.parentElement!.firstChild!);
      return [rt.getBoundingClientRect(), range.getBoundingClientRect()].map((r) => r.top);
    });
    expect(rt).toBeLessThan(base);
  });
  await then("copying the text leaves them out", async () => {
    expect(await copied(page)).toBe(ANSWER);
    await card(page).getByRole("button", { name: "Copy" }).click();
    await expect(card(page).getByRole("button", { name: "Copied" })).toBeVisible();
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(ANSWER);
  });
  await when("I press a word", () => page.getByRole("button", { name: "近い" }).click());
  await then("its meanings show, and pressing another switches to that", async () => {
    await expect(page.getByRole("dialog")).toContainText("near");
    await page.getByRole("button", { name: "一番" }).click();
    await expect(page.getByRole("dialog")).toContainText("ichiban");
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(page.getByRole("button", { name: "一番" })).toBeFocused();
  });
  await when("I use the keyboard", async () => {
    await page.keyboard.press("ArrowRight");
    await expect(page.getByRole("button", { name: "近い" })).toBeFocused();
    await page.keyboard.press("Enter");
  });
  await then("words open and give the focus back", async () => {
    await expect(page.getByRole("dialog")).toContainText("near");
    await page.keyboard.press("Escape");
    await expect(page.getByRole("button", { name: "近い" })).toBeFocused();
  });
  await when("I put them below in Settings", async () => {
    await page.goto("/settings#appearance");
    const choices = page.getByRole("radiogroup", { name: "Hiragana over kanji" });
    await expect(choices.getByRole("radio", { name: "Above" })).toBeChecked();
    await choices.getByText("Below").click();
    await page.goBack();
  });
  await then("they are under the kanji, and still no line moves", async () => {
    await expect(answer(page).locator("rt").first()).toBeVisible();
    expect(await height(page)).toBe(off);
    const below = await answer(page).evaluate((p) => {
      const rt = p.querySelector("rt")!;
      const range = document.createRange();
      range.selectNodeContents(rt.parentElement!.firstChild!);
      return rt.getBoundingClientRect().bottom > range.getBoundingClientRect().bottom;
    });
    expect(below).toBe(true);
  });
  const again = await translations(stack);
  await when("I switch them off", () => toggle(page).click());
  await then("only the text is left, without translating again", async () => {
    await expect(page.locator("rt")).toHaveCount(0);
    expect(await height(page)).toBe(off);
    expect(await translations(stack)).toBe(again);
  });
});

test("readings in dictionary results and in Japanese to translate", async ({ page, stack }) => {
  await given("readings that are on", async () => {
    await setUp(page, stack);
    await page.goto("/");
    await page.evaluate(() => localStorage.setItem("ze.readings", "above"));
  });
  await when("I look up a word", async () => {
    await page.goto(at("食べる"));
  });
  await then("its reading is over the kanji, and its name doesn't have it twice", async () => {
    const heading = page.getByRole("heading", { name: "食べる", exact: true });
    await expect(heading.locator("rt")).toHaveText("た");
    await expect(heading).toHaveAttribute("lang", "ja");
    const on = (await heading.boundingBox())!.height;
    await page.getByRole("button", { name: "Readings" }).click();
    await expect(heading.locator("rt")).toHaveCount(0);
    expect((await heading.boundingBox())!.height).toBe(on);
    await page.getByRole("button", { name: "Readings" }).click();
  });
  await when("I translate from Japanese", async () => {
    await page.goto(at("駅は近くにあります。 in english"));
  });
  await then("the original has readings", async () => {
    await expect(card(page).locator("rt")).toHaveText(["えき", "ちか"]);
    await expect(card(page).getByText("The station is nearby.")).toBeVisible();
    const on = await height(page);
    await toggle(page).click();
    await expect(page.locator("rt")).toHaveCount(0);
    expect(await height(page)).toBe(on);
  });
});

test("readings fit a phone with large text", async ({ page, stack }) => {
  await given("a phone with text at 150%", async () => {
    await setUp(page, stack);
    await page.setViewportSize({ width: 390, height: 700 });
    await page.goto("/");
    await page.evaluate(() => localStorage.setItem("ze.readings", "off"));
    await page.addInitScript(() =>
      document.addEventListener("DOMContentLoaded", () => {
        document.documentElement.style.fontSize = "150%";
      }),
    );
  });
  let off = 0;
  await when("I translate a sentence", async () => {
    await page.goto(at("translate where is the nearest bakery to japanese"));
    await expect(answer(page)).toHaveText(ANSWER);
    off = await height(page);
    await toggle(page).click();
    await expect(answer(page).locator("rt")).toHaveCount(3);
  });
  await then("it wraps without scrolling sideways", async () => {
    expect(await overflow(page)).toBeLessThanOrEqual(0);
    // Readings wider than their kanji may need another line, never a taller one.
    const line = await answer(page).evaluate((p) => parseFloat(getComputedStyle(p).lineHeight));
    for (const lines of [off / line, (await height(page)) / line]) {
      expect(Math.abs(lines - Math.round(lines))).toBeLessThan(0.02);
    }
  });
  await then("a word's meanings fit too", async () => {
    await page.getByRole("button", { name: "近い" }).click();
    await expect(page.getByRole("dialog")).toContainText("near");
    expect(await overflow(page)).toBeLessThanOrEqual(0);
    const box = (await page.getByRole("dialog").boundingBox())!;
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(390);
  });
});
