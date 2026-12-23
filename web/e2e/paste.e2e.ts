import type { Page } from "@playwright/test";
import { expect, given, paste, test, then, when } from "./fixtures.ts";

const TOKEN = `ghp_${"F".repeat(24)}`;
const ERROR = `Traceback (most recent call last):
  File "/home/alice/shop/app.py", line 12, in <module>
    main()
  File "/home/alice/shop/db.py", line 40, in connect
    conn = connect("${TOKEN}")
psycopg2.OperationalError: server at "10.1.2.3" refused alice@example.com`;
const CLEANED = "psycopg2.OperationalError: server at refused";

const box = (page: Page) => page.getByRole("combobox", { name: "Search" });
const offer = (page: Page) => page.getByRole("group", { name: "Search for just the error?" });
const warning = (page: Page) =>
  page.getByRole("group", { name: "This looks like a password or key" });

/** Everything the browser sent since, URLs and bodies, decoded. */
function record(page: Page) {
  const sent: string[] = [];
  page.on("request", (r) =>
    sent.push(decodeURIComponent(`${r.url()} ${r.postData() ?? ""}`).replaceAll("+", " ")),
  );
  return {
    mentions: (text: string) => sent.filter((s) => s.includes(text)),
    to: (path: string) => sent.filter((s) => s.includes(path)),
  };
}

/** Longer than the pause before suggestions are asked for. */
const settle = (page: Page) => page.waitForTimeout(400);

test("I paste an error and search only for its message, by keyboard", async ({ page }) => {
  const sent = record(page);
  await given("the home page", async () => {
    await page.goto("/");
    await expect(box(page)).toBeFocused();
  });
  await when("I paste a trace and keep typing", async () => {
    await paste(page, ERROR);
    await expect(offer(page).getByTestId("cleaned-query")).toHaveText(CLEANED);
    await expect(offer(page)).toContainText("5 other lines, email or login names, IP addresses");
    await page.keyboard.type(" help");
    await settle(page);
  });
  await then("the offer waits, and nothing was looked up", async () => {
    await expect(offer(page)).toBeVisible();
    expect(sent.to("/suggest")).toEqual([]);
    expect(sent.to("/api/define")).toEqual([]);
  });
  await when("I press Enter, which asks, and Enter again, which searches", async () => {
    await page.keyboard.press("Enter");
    await expect(offer(page).getByRole("button", { name: "Search this" })).toBeFocused();
    await expect(page).toHaveURL(/\/$/);
    await page.keyboard.press("Enter");
    await expect(page.getByRole("link", { name: "axum - Rust - Docs.rs" })).toBeVisible();
  });
  await then("only the cleaned search left the browser", async () => {
    await expect(box(page)).toHaveValue(CLEANED);
    expect(sent.to("/api/search?").length).toBeGreaterThan(0);
    for (const secret of ["alice", "10.1.2.3", TOKEN, "Traceback", "shop"]) {
      expect(sent.mentions(secret), secret).toEqual([]);
    }
  });
});

test("I keep the original, which stays private until I search", async ({ page }) => {
  const sent = record(page);
  const original = "Error: boom at /home/alice/shop/app.js";
  await given("a pasted error", async () => {
    await page.goto("/");
    await expect(box(page)).toBeFocused();
    await paste(page, original);
    await expect(offer(page)).toBeVisible();
  });
  await when("I keep the original", async () => {
    await offer(page).getByRole("button", { name: "Keep original" }).click();
    await expect(offer(page)).toBeHidden();
    await expect(box(page)).toBeFocused();
    await page.keyboard.type(" now");
    await settle(page);
  });
  await then("nothing is sent before Enter, and Enter searches for all of it", async () => {
    expect(sent.mentions("alice")).toEqual([]);
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/\/search\?q=Error/);
    await expect(box(page)).toHaveValue(`${original} now`);
  });
});

test("a pasted key is sent only after I confirm", async ({ page }) => {
  const sent = record(page);
  await given("a pasted key", async () => {
    await page.goto("/");
    await expect(box(page)).toBeFocused();
    await page.keyboard.type("401 ");
    await paste(page, TOKEN);
    await settle(page);
  });
  await when("I press Enter and go back to editing", async () => {
    await page.keyboard.press("Enter");
    await expect(warning(page).getByRole("button", { name: "Edit search" })).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(warning(page)).toBeHidden();
    await expect(box(page)).toBeFocused();
    for (let i = 0; i < 12; i++) await page.keyboard.press("Backspace");
    await settle(page);
  });
  await then("not even a shortened key was sent", async () => {
    expect(sent.mentions("ghp_")).toEqual([]);
    expect(page.url()).not.toContain("search");
  });
  await when("I paste it again and choose to search anyway", async () => {
    await box(page).fill("");
    await paste(page, TOKEN);
    await page.getByRole("button", { name: "Submit search" }).click();
    await expect(warning(page)).toBeVisible();
    expect(sent.mentions("ghp_")).toEqual([]);
    await warning(page).getByRole("button", { name: "Search anyway" }).click();
  });
  await then("it is searched", () => expect(page).toHaveURL(new RegExp(`q=${TOKEN}`)));
});

test("text over the limit is explained in the box, and IME input isn't interrupted", async ({
  page,
}) => {
  const sent = record(page);
  await given("a long ordinary paste", async () => {
    await page.goto("/");
    await expect(box(page)).toBeFocused();
    await paste(page, "lorem ipsum ".repeat(50).trim());
  });
  await then("the box says how much to remove and Enter sends nothing", async () => {
    await expect(page.getByText("Too long to search. Remove at least 87 characters.")).toHaveCount(
      2, // Shown, and announced.
    );
    await expect(box(page)).toHaveAttribute("aria-invalid", "true");
    await page.keyboard.press("Enter");
    await settle(page);
    expect(sent.mentions("lorem")).toEqual([]);
  });
  await when("I compose text with an IME while an offer is open", async () => {
    await box(page).fill("");
    await paste(page, ERROR);
    const ime = await page.context().newCDPSession(page);
    await ime.send("Input.imeSetComposition", {
      text: "にほん",
      selectionStart: 3,
      selectionEnd: 3,
    });
    await box(page).dispatchEvent("keydown", { key: "Enter", keyCode: 229, isComposing: true });
    await expect(box(page)).toBeFocused();
    await ime.send("Input.insertText", { text: "日本" });
  });
  await then("the text is kept, the offer stays, and nothing was sent", async () => {
    await expect(box(page)).toHaveValue(/日本$/);
    await expect(offer(page)).toBeVisible();
    await settle(page);
    expect(sent.to("/suggest")).toEqual([]);
  });
});

test.describe("on a phone", () => {
  test.use({ hasTouch: true, viewport: { width: 320, height: 568 } });

  test("the offer fits and works by touch", async ({ page }) => {
    const sent = record(page);
    await given("a pasted error", async () => {
      await page.goto("/");
      await box(page).tap();
      await paste(page, ERROR);
    });
    await then("both choices are on screen and big enough to tap", async () => {
      for (const name of ["Search this", "Keep original"]) {
        const choice = offer(page).getByRole("button", { name });
        await expect(choice).toBeInViewport({ ratio: 1 });
        expect((await choice.boundingBox())!.height).toBeGreaterThanOrEqual(44);
      }
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
    });
    await when("I tap the cleaned search", () =>
      offer(page).getByRole("button", { name: "Search this" }).tap(),
    );
    await then("only that is searched", async () => {
      await expect(page).toHaveURL(/q=psycopg2/);
      expect(sent.mentions("alice")).toEqual([]);
    });
  });
});
