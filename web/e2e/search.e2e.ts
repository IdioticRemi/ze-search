import { expect, given, test, then, when } from "./fixtures.ts";

const AXUM = "axum - Rust - Docs.rs";
const TOKIO = "tokio-rs/axum";

test("searching from home shows results, Back returns home and Forward restores them", async ({
  page,
}) => {
  await given("the home page", async () => {
    await page.goto("/");
  });
  await when("I type a query and press Enter", async () => {
    await page.getByRole("combobox", { name: "Search" }).fill("rust axum");
    await page.keyboard.press("Enter");
  });
  await then("I see the provider's results with the query in the address bar", async () => {
    await expect(page).toHaveURL(/\/search\?q=rust\+axum/);
    await expect(page.getByRole("link", { name: AXUM })).toBeVisible();
    await expect(page.getByRole("link", { name: TOKIO })).toBeVisible();
    await expect(page.getByRole("combobox", { name: "Search" })).toHaveValue("rust axum");
  });
  await when("I go Back", async () => {
    await page.goBack();
  });
  await then("I am on the home page again", async () => {
    await expect(page).toHaveURL(/\/$/);
    await expect(page.getByRole("navigation", { name: "Shortcuts" })).toBeVisible();
  });
  await when("I go Forward", async () => {
    await page.goForward();
  });
  await then("the results are back", async () => {
    await expect(page).toHaveURL(/\/search\?q=rust\+axum/);
    await expect(page.getByRole("link", { name: AXUM })).toBeVisible();
  });
});

test("searching again from the results keeps history so Back and Forward restore each query", async ({
  page,
}) => {
  const box = page.getByRole("combobox", { name: "Search" });
  await given("results for a first query", async () => {
    await page.goto("/search?q=first+query");
    await expect(page.getByRole("link", { name: AXUM })).toBeVisible();
  });
  await when("I search for something else from the results page", async () => {
    await box.fill("second\nquery");
    await expect(box).toHaveValue("second query");
    await page.keyboard.press("Enter");
  });
  await then("the box and address show the new query", async () => {
    await expect(page).toHaveURL(/q=second\+query/);
    await expect(box).toHaveValue("second query");
    await expect(page.getByRole("link", { name: AXUM })).toBeVisible();
  });
  await when("I go Back", async () => {
    await page.goBack();
  });
  await then("the first query is restored in the box", async () => {
    await expect(page).toHaveURL(/q=first\+query/);
    await expect(box).toHaveValue("first query");
  });
  await when("I go Forward", async () => {
    await page.goForward();
  });
  await then("the second query is restored", async () => {
    await expect(page).toHaveURL(/q=second\+query/);
    await expect(box).toHaveValue("second query");
  });
});

test("I can pick an autocomplete suggestion with the keyboard", async ({ page }) => {
  const box = page.getByRole("combobox", { name: "Search" });
  await given("the home page", async () => {
    await page.goto("/");
  });
  await when("I type part of a query", async () => {
    await box.fill("rust");
    await expect(page.getByRole("option", { name: "rust tutorial" })).toBeVisible();
  });
  await when("I arrow down to the second suggestion", async () => {
    await page.keyboard.press("ArrowDown");
    await page.keyboard.press("ArrowDown");
  });
  await then("it is selected and previewed in the box", async () => {
    await expect(page.getByRole("option", { name: "rust examples" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await expect(box).toHaveValue("rust examples");
  });
  await when("I press Escape", async () => {
    await page.keyboard.press("Escape");
  });
  await then("the list closes and what I typed comes back", async () => {
    await expect(page.getByRole("listbox", { name: "Suggestions" })).toBeHidden();
    await expect(box).toHaveValue("rust");
  });
  await when("I press ArrowUp or Shift+ArrowDown", async () => {
    await page.keyboard.press("ArrowUp");
    await page.keyboard.press("Shift+ArrowDown");
  });
  await then("the list stays closed, so the keys still move the caret", async () => {
    await expect(page.getByRole("listbox", { name: "Suggestions" })).toBeHidden();
  });
  await when("I press ArrowDown", async () => {
    await page.keyboard.press("ArrowDown");
  });
  await then("the suggestions open again without changing what I typed", async () => {
    await expect(page.getByRole("option", { name: "rust tutorial" })).toBeVisible();
    await expect(box).toHaveValue("rust");
  });
  await when("I arrow down twice and press Enter", async () => {
    await page.keyboard.press("ArrowDown");
    await page.keyboard.press("ArrowDown");
    await page.keyboard.press("Enter");
  });
  await then("the chosen suggestion is searched", async () => {
    await expect(page).toHaveURL(/q=rust\+examples/);
    await expect(page.getByRole("link", { name: AXUM })).toBeVisible();
  });
});

test("keyboard selection stays visible in a short suggestions list", async ({ page }) => {
  await page.setViewportSize({ width: 568, height: 320 });
  await page.goto("/");
  const box = page.getByRole("combobox", { name: "Search" });
  await box.fill("!");
  const options = page.getByRole("option");
  await expect(options.nth(4)).toBeAttached();
  await box.press("ArrowUp");
  await expect(options.last()).toHaveAttribute("aria-selected", "true");
  await expect(options.last()).toBeInViewport({ ratio: 0.95 });
  await box.press("ArrowDown");
  await expect(options.first()).toBeInViewport({ ratio: 0.95 });
});

test("I can page forward to the next results and back", async ({ page }) => {
  await given("the results of a query", async () => {
    await page.goto("/search?q=rust+axum");
    await expect(page.getByRole("link", { name: AXUM })).toBeVisible();
  });
  await when("I follow Next", async () => {
    await page.getByRole("link", { name: "Next" }).click();
  });
  await then("the address records the page and Previous is offered", async () => {
    await expect(page).toHaveURL(/page=/);
    await expect(page.getByRole("link", { name: "Previous" })).toBeVisible();
  });
  await when("I follow Previous", async () => {
    await page.getByRole("link", { name: "Previous" }).click();
  });
  await then("I am on the first page again, at its plain address", async () => {
    await expect(page).toHaveURL(/\/search\?q=rust\+axum$/);
    await expect(page.getByRole("link", { name: "Next" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Previous" })).toHaveCount(0);
  });
});

test("keyboard: / focuses the box, j and k move between results, Enter opens one", async ({
  page,
  external,
}) => {
  const box = page.getByRole("combobox", { name: "Search" });
  const first = page.getByRole("link", { name: AXUM });
  const second = page.getByRole("link", { name: TOKIO });
  await given("results for a query", async () => {
    await page.goto("/search?q=rust+axum");
    await expect(first).toBeVisible();
  });
  await when("I press j twice", async () => {
    await page.keyboard.press("j");
    await expect(first).toBeFocused();
    await page.keyboard.press("j");
  });
  await then("focus moves to the second result", async () => {
    await expect(second).toBeFocused();
  });
  await when("I press k", async () => {
    await page.keyboard.press("k");
  });
  await then("focus moves back to the first result", async () => {
    await expect(first).toBeFocused();
  });
  await when("I press / and type j and k", async () => {
    await page.keyboard.press("/");
    await expect(box).toBeFocused();
    await page.keyboard.type("jk");
  });
  await then("the letters go into the box and focus stays there", async () => {
    await expect(box).toHaveValue("jk");
    await expect(box).toBeFocused();
  });
  await when("I leave the box and press j, k then Enter on the first result", async () => {
    await page.keyboard.press("Escape");
    await page.keyboard.press("Escape");
    await expect(box).not.toBeFocused();
    await page.keyboard.press("j");
    await expect(first).toBeFocused();
    await page.keyboard.press("Enter");
  });
  await then("that result opens", async () => {
    await expect.poll(() => external).toContain("https://docs.rs/axum/latest/axum/");
    external.length = 0;
  });
});

test("typing a bang searches that site directly", async ({ page, external }) => {
  const box = page.getByRole("combobox", { name: "Search" });
  await given("the home page", async () => {
    await page.goto("/");
  });
  await when("I type !gh with a query and press Enter", async () => {
    await box.fill("!gh rust");
    await page.keyboard.press("Enter");
  });
  await then("the browser is sent to GitHub's own search for that query", async () => {
    await expect.poll(() => external).toHaveLength(1);
    expect(external[0]).toMatch(/^https:\/\/github\.com\/search\?.*q=rust/);
    external.length = 0;
  });
});

test("a bang becomes a chip I can remove, and the home shortcuts add one", async ({
  page,
  external,
}) => {
  const box = page.getByRole("combobox", { name: "Search" });
  await given("the home page", async () => {
    await page.goto("/");
  });
  await when("I type !w and a space", async () => {
    await box.fill("!w ");
  });
  await then("Wikipedia shows as a chip and the box searches Wikipedia", async () => {
    await expect(page.getByRole("button", { name: /Bang active: Wikipedia/ })).toBeVisible();
    await expect(page.getByRole("combobox", { name: "Search Wikipedia" })).toHaveValue("");
  });
  await when("I type a query and press Backspace at the start", async () => {
    const wiki = page.getByRole("combobox", { name: "Search Wikipedia" });
    await wiki.fill("cats");
    await wiki.press("Home");
    await wiki.press("Backspace");
  });
  await then("the chip turns back into text", async () => {
    await expect(page.getByRole("button", { name: /Bang active/ })).toHaveCount(0);
    await expect(box).toHaveValue("!w cats");
  });
  await when("I clear the box and click the GitHub shortcut", async () => {
    await page.getByRole("button", { name: "Clear search" }).click();
    await page
      .getByRole("navigation", { name: "Shortcuts" })
      .getByRole("button", { name: /GitHub/ })
      .click();
  });
  await then("GitHub shows as a chip", async () => {
    await expect(page.getByRole("button", { name: /Bang active: GitHub/ })).toBeVisible();
    await expect(page.getByRole("combobox", { name: "Search GitHub" })).toBeFocused();
  });
  await when("I type a query and press Enter", async () => {
    await page.keyboard.type("axum");
    await page.keyboard.press("Enter");
  });
  await then("the browser goes to GitHub's search", async () => {
    await expect.poll(() => external).toHaveLength(1);
    expect(external[0]).toMatch(/^https:\/\/github\.com\/search\?.*q=axum/);
    external.length = 0;
    // The guard records the redirect before the blocked page commits; let it
    // land so the next goto isn't interrupted by it.
    await page.waitForURL(/\/search\?/);
  });
  await when("I remove the chip by clicking it", async () => {
    await page.goto("/");
    await page
      .getByRole("navigation", { name: "Shortcuts" })
      .getByRole("button", { name: /GitHub/ })
      .click();
    await page.getByRole("button", { name: /Bang active: GitHub/ }).click();
  });
  await then("the box shows the bang as text", async () => {
    await expect(box).toHaveValue("!gh");
  });
});

test("calculator, unit and currency answers appear above the results straight away", async ({
  page,
}) => {
  const answer = page.getByRole("region", { name: "Instant answer" });
  await given("the home page", async () => {
    await page.goto("/");
  });
  await when(
    "I type a calculation, the answer shows while suggestions stay selectable",
    async () => {
      const box = page.getByRole("combobox", { name: "Search" });
      const list = page.getByRole("listbox", { name: "Suggestions" });
      await box.fill("2+2");
      await expect(list.getByText("= 4")).toBeVisible();
      await expect(box).toHaveAccessibleDescription("= 4");
      await expect(list.getByRole("option", { name: "2+2 tutorial" })).toBeVisible();
      await page.keyboard.press("ArrowDown");
      await expect(box).toHaveValue("2+2 tutorial");
      await expect(list.getByRole("option")).toHaveCount(3);
      await page.keyboard.press("ArrowUp");
      await expect(box).toHaveValue("2+2");
    },
  );
  await when("I search for a calculation", async () => {
    const box = page.getByRole("combobox", { name: "Search" });
    await box.fill("15% of 80");
    await expect(page.getByText("= 12")).toBeVisible();
    await page.keyboard.press("Enter");
  });
  await then("the answer card shows the result next to the provider's results", async () => {
    await expect(answer).toContainText("12");
    await expect(page.getByRole("link", { name: AXUM })).toBeVisible();
  });
  await when("I search for a unit conversion", async () => {
    await page.goto("/search?q=10+km+in+miles");
  });
  await then("the card shows the converted value", async () => {
    await expect(answer).toContainText("6.21");
  });
  await when("I search for a currency conversion", async () => {
    await page.goto("/search?q=100+usd+to+eur");
  });
  await then("the card uses the ECB rate and says where it comes from", async () => {
    await expect(answer).toContainText("90.79 EUR");
    await expect(answer).toContainText("ECB reference rate, 16 Nov 2026");
  });
  await when("I press Copy", async () => {
    await page.context().grantPermissions(["clipboard-read", "clipboard-write"]);
    await answer.getByRole("button", { name: "Copy" }).click();
  });
  await then("the button confirms and the answer is on the clipboard", async () => {
    await expect(answer.getByRole("button", { name: "Copied" })).toBeVisible();
    expect(await page.evaluate(() => navigator.clipboard.readText())).toContain("90.79");
  });
});

test("an empty result set says so and offers ways forward", async ({ page }) => {
  await given("a query nothing matches", async () => {
    await page.setViewportSize({ width: 320, height: 640 });
    await page.goto("/search?q=zz-empty");
  });
  await then("I am told there are no results for it, with suggestions", async () => {
    await expect(page.getByText("No results for")).toBeVisible();
    await expect(page.getByText("Try fewer or more general words.")).toBeVisible();
  });
  await when("I edit the unsuccessful search and submit it with the arrow", async () => {
    await page.getByRole("button", { name: "Edit the search" }).click();
    const box = page.getByRole("combobox", { name: "Search" });
    await expect(box).toBeFocused();
    await page.keyboard.type("rust axum");
    await expect(box).toHaveValue("rust axum");
    await page.getByRole("button", { name: "Submit search" }).click();
  });
  await then("results appear", async () => {
    await expect(page.getByRole("link", { name: AXUM })).toBeVisible();
  });
});

test("when the provider is down I get an error, and a fresh search works", async ({ page }) => {
  await given("the provider is down for my query", async () => {
    await page.goto("/search?q=zz-down");
  });
  await then("I see that sources didn't respond and can try again", async () => {
    await expect(page.getByRole("alert")).toBeVisible();
    await expect(page.getByRole("button", { name: "Try again" })).toBeVisible();
  });
  await when("I search for something else", async () => {
    await page.getByRole("combobox", { name: "Search" }).fill("rust axum");
    await page.keyboard.press("Enter");
  });
  await then("results appear and the error is gone", async () => {
    await expect(page.getByRole("link", { name: AXUM })).toBeVisible();
    await expect(page.getByRole("alert")).toHaveCount(0);
  });
});

test("a slow provider shows a loading state, then the results when it answers", async ({
  page,
  stack,
}) => {
  await given("a query the provider is slow to answer", async () => {
    await page.goto("/search?q=zz-hang");
  });
  await then("I see that the search is in progress and no results yet", async () => {
    await expect(page.getByRole("status")).toHaveText("Searching…");
    await expect(page.getByRole("link", { name: AXUM })).toHaveCount(0);
  });
  await when("the provider answers", async () => {
    await stack.release();
  });
  await then("the results replace the loading state", async () => {
    await expect(page.getByRole("link", { name: AXUM })).toBeVisible();
    await expect(page.getByRole("status")).toHaveText("2 results");
  });
});

test("defining a word from the search box and on the results page", async ({ page }) => {
  const box = page.getByRole("combobox", { name: "Search" });
  const card = page.getByRole("region", { name: "Definition" });
  await given("the home page", async () => {
    await page.goto("/");
  });
  await when("I type define and a word", async () => {
    await box.fill("define ephemeral");
  });
  await then("its meaning shows without a search, next to the suggestions", async () => {
    await expect(card).toContainText("lasting a very short time");
    await expect(page.getByRole("listbox").getByRole("option").first()).toBeVisible();
    await expect(page).toHaveURL("/");
  });
  await when("I pick a synonym", async () => {
    await card.getByRole("button", { name: "transient" }).click();
  });
  await then("that word is defined and the text stays", async () => {
    await expect(card.getByRole("heading", { name: "transient" })).toBeVisible();
    await expect(box).toHaveValue("define ephemeral");
    await expect(page).toHaveURL("/");
  });
  await when("I search for an irregular form", async () => {
    await box.fill("define ran");
    await page.keyboard.press("Enter");
  });
  await then("the card above the results defines the base word", async () => {
    await expect(card).toContainText("“ran” is a form of run");
    await expect(card.getByRole("listitem")).toHaveCount(3);
    await card.getByRole("button", { name: "Show more meanings of run, verb" }).click();
    await expect(card.getByRole("listitem")).toHaveCount(41);
    await expect(page.getByRole("link", { name: AXUM })).toBeVisible();
  });
  await when("I look up a phrase", async () => {
    await page.goto("/search?q=meaning+of+kick+the+bucket");
  });
  await then("the phrase has its own entry", async () => {
    await expect(card.getByRole("heading", { name: "kick the bucket" })).toBeVisible();
  });
  await when("a search only starts with define", async () => {
    const lookup = page.waitForResponse((r) => r.url().includes("/api/define"));
    await page.goto("/search?q=define+function+in+python");
    expect((await lookup).status()).toBe(200);
  });
  await then("there are results and no card", async () => {
    await expect(page.getByRole("link", { name: AXUM })).toBeVisible();
    await expect(card).toHaveCount(0);
  });
});
