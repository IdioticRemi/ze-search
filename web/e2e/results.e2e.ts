import type { Page } from "@playwright/test";
import { expect, given, test, then, when } from "./fixtures.ts";

const docsTitle = "axum - Rust - Docs.rs";
const repoTitle = "tokio-rs/axum";

const result = (page: Page, title: string) => page.getByRole("link", { name: title, exact: true });
const siteMenu = (page: Page, host: string) =>
  page.getByRole("button", { name: `Site rules for ${host}`, exact: true });
const searchBox = (page: Page) => page.getByRole("combobox", { name: "Search", exact: true });
const tab = (page: Page, name: string) =>
  page.getByRole("navigation", { name: "Search type" }).getByRole("link", { name, exact: true });

async function choose(page: Page, label: string, option: string) {
  await page.getByRole("combobox", { name: label, exact: true }).click();
  await page.getByRole("option", { name: option, exact: true }).click();
}

/** Records /api/search requests for one vertical (web when type is undefined). */
function watchSearches(page: Page, type?: string) {
  const seen: string[] = [];
  page.on("request", (req) => {
    const url = new URL(req.url());
    if (url.pathname === "/api/search" && url.searchParams.get("type") === (type ?? null))
      seen.push(url.search);
  });
  return seen;
}

test("the site menu works from the keyboard, and its feedback ends with the next search", async ({
  page,
}) => {
  const trigger = siteMenu(page, "docs.rs");
  const menu = page.getByRole("menu");
  const status = page.getByRole("status").filter({ hasText: "Pinned docs.rs" });
  await given("results from Docs.rs", async () => {
    await page.goto("/search?q=rust+axum");
    await expect(result(page, docsTitle)).toBeVisible();
  });
  await when("I open Docs.rs's site menu with the keyboard and press j", async () => {
    await trigger.focus();
    await page.keyboard.press("ArrowDown");
    await expect(menu).toBeVisible();
    await expect(menu.getByRole("menuitemradio").first()).toBeFocused();
    await page.keyboard.press("j");
  });
  await then("focus stays on the menu item instead of moving between results", async () => {
    await expect(menu.getByRole("menuitemradio").first()).toBeFocused();
  });
  await when("I press Tab", async () => {
    await page.keyboard.press("Tab");
  });
  await then("focus stays inside the open menu", async () => {
    await expect(menu).toBeVisible();
    await expect
      .poll(() => page.evaluate(() => !!document.activeElement?.closest("[role=menu]")))
      .toBe(true);
  });
  await when("I press Escape", async () => {
    await page.keyboard.press("Escape");
  });
  await then("the menu closes and focus returns to its button", async () => {
    await expect(menu).toHaveCount(0);
    await expect(trigger).toBeFocused();
  });
  await when("I pin Docs.rs", async () => {
    await trigger.click();
    await page.getByRole("menuitemradio", { name: "Pin", exact: true }).click();
  });
  await then("the page confirms the pin with Undo", async () => {
    await expect(status).toBeVisible();
    await expect(page.getByRole("button", { name: "Undo", exact: true })).toBeEnabled();
  });
  await when("I search for something else and come Back", async () => {
    await searchBox(page).fill("tokio");
    await searchBox(page).press("Enter");
    await expect(page).toHaveURL(/q=tokio/);
    await expect(status).toHaveCount(0);
    await page.goBack();
  });
  await then(
    "the pinned result is still first, but the old confirmation and Undo are gone",
    async () => {
      await expect(
        page.getByRole("article").first().getByText("Pinned", { exact: true }),
      ).toBeVisible();
      await expect(status).toHaveCount(0);
      await expect(page.getByRole("button", { name: "Undo", exact: true })).toHaveCount(0);
    },
  );
});

test("when my site rules hide every result, the page says so instead of suggesting other words", async ({
  page,
}) => {
  const menus = page.getByRole("button", { name: /^Site rules for / });
  await given("results from a few sites", async () => {
    await page.goto("/search?q=rust+axum");
    await expect(result(page, docsTitle)).toBeVisible();
  });
  await when("I block every site on the page", async () => {
    for (const host of ["docs.rs", "github.com"]) {
      await siteMenu(page, host).click();
      await page.getByRole("menuitemradio", { name: "Block", exact: true }).click();
      await expect(page.getByRole("button", { name: "Undo", exact: true })).toBeEnabled();
    }
    await expect(menus).toHaveCount(0);
    await page.reload();
  });
  await then("the page explains my rules hid the results and links to them", async () => {
    await expect(page.getByText("Results were hidden by your site rules.")).toBeVisible();
    await expect(page.getByText(/\d+ results hidden by your site rules\./)).toBeVisible();
    await expect(page.getByRole("link", { name: "Site rules", exact: true })).toHaveAttribute(
      "href",
      "/settings#domains",
    );
    await expect(page.getByText("Try fewer or more general words.")).toHaveCount(0);
  });
});

test("paywalled news articles get a Restricted access label that explains itself", async ({
  page,
}) => {
  const checks: string[] = [];
  page.on("request", (req) => {
    if (new URL(req.url()).pathname === "/api/paywall-checks") checks.push(req.method());
  });
  const label = page.getByRole("button", { name: "Restricted access", exact: true });
  const paywalled = page
    .getByRole("article")
    .filter({ has: page.getByRole("link", { name: /^ISS astronauts 3D print human cells/ }) });
  await given("article paywall checks are on for News", async () => {
    await page.goto("/settings");
    await choose(page, "Check articles for paywalls", "News only");
    await expect(
      page.getByRole("combobox", { name: "Check articles for paywalls", exact: true }),
    ).toHaveText("News only");
    await expect(page.getByText("Saved", { exact: true }).first()).toBeVisible();
  });
  await when("I search News and one story comes from a paywalled publisher", async () => {
    await page.goto("/search?q=space+zz-paywall&type=news");
  });
  await then("only that story is labelled Restricted access", async () => {
    await expect(paywalled.getByRole("button", { name: "Restricted access" })).toBeVisible();
    await expect(label).toHaveCount(1);
    expect(checks).toEqual(["POST"]);
  });
  await when("I activate the label", async () => {
    await label.click();
  });
  await then("it explains what the publisher marks as restricted", async () => {
    await expect(page.getByRole("dialog", { name: "Restricted access" })).toContainText(
      "The publisher marks all or part of this article as restricted.",
    );
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog", { name: "Restricted access" })).toHaveCount(0);
  });
  await when("I switch to Web and come Back to News", async () => {
    await tab(page, "Web").click();
    await expect(result(page, docsTitle)).toBeVisible();
    await page.goBack();
  });
  await then("the label is back without checking the articles again", async () => {
    await expect(label).toHaveCount(1);
    expect(checks).toEqual(["POST"]);
  });
  await when("I tag the paywalled site as Paywall myself", async () => {
    await siteMenu(page, "paywall.example").click();
    await page.getByRole("menuitemcheckbox", { name: "Paywall", exact: true }).click();
    await page.keyboard.press("Escape");
  });
  await then("my tag replaces the Restricted access label", async () => {
    await expect(paywalled.getByText(/\bPaywall$/)).toBeVisible();
    await expect(label).toHaveCount(0);
  });
});

test("a results language picked on the page follows me across tabs and pages but leaves my default alone", async ({
  page,
}) => {
  const language = page.getByRole("combobox", { name: "Results language", exact: true });
  await given("a local Web search in my default language", async () => {
    await page.goto("/search?q=bakery+ghent");
    await expect(language).toHaveText("Automatic (default)");
  });
  await when("I open the language menu", async () => {
    await language.click();
  });
  await then("my default comes first, then the choices", async () => {
    await expect(page.getByRole("option")).toHaveText([
      "Use my default (Automatic)",
      "Automatic",
      "All languages",
      "English",
      "Français",
      "Nederlands",
      "Deutsch",
      "Español",
      "Italiano",
      "Português",
      "日本語",
    ]);
  });
  await when("I pick Nederlands", async () => {
    await page.getByRole("option", { name: "Nederlands", exact: true }).click();
  });
  await then("the search, related links, places and next page all keep Nederlands", async () => {
    await expect(page).toHaveURL(/lang=nl/);
    await expect(language).toHaveText("Nederlands");
    await expect(page.getByRole("link", { name: "axum tutorial", exact: true })).toHaveAttribute(
      "href",
      /lang=nl/,
    );
    await expect(
      page.getByRole("region", { name: "Places" }).getByRole("link", { name: "More places" }),
    ).toHaveAttribute("href", /lang=nl/);
    await page.getByRole("link", { name: "Next", exact: true }).click();
    await expect(page).toHaveURL(/page=.*lang=nl|lang=nl.*page=/);
    await expect(language).toHaveText("Nederlands");
  });
  for (const name of ["News", "Images", "Videos", "Maps"]) {
    await when(`I switch to ${name}`, async () => {
      await tab(page, name).click();
    });
    await then(`${name} searches in Nederlands too`, async () => {
      await expect(page).toHaveURL(new RegExp(`type=${name.toLowerCase()}`));
      await expect(page).toHaveURL(/lang=nl/);
      await expect(language).toHaveText("Nederlands");
    });
  }
  await when("I go back to my default language", async () => {
    await choose(page, "Results language", "Use my default (Automatic)");
  });
  await then("the override is gone and my saved default is unchanged", async () => {
    await expect(page).not.toHaveURL(/lang=/);
    await expect(language).toHaveText("Automatic (default)");
    await page.getByRole("link", { name: "Settings", exact: true }).click();
    await expect(page.getByRole("combobox", { name: "Results language", exact: true })).toHaveText(
      "Automatic",
    );
  });
  await when("a Maps search in Nederlands finds nothing", async () => {
    await page.goto("/search?q=zz-empty&type=maps&lang=nl");
    await page.getByRole("link", { name: "Use my default language", exact: true }).click();
  });
  await then("Use my default language searches again without the override", async () => {
    await expect(page).toHaveURL(/type=maps/);
    await expect(page).not.toHaveURL(/lang=/);
  });
});

test("Find other coverage turns a Web result into a News search without that site", async ({
  page,
}) => {
  const news = watchSearches(page, "news");
  const coverage = page.getByRole("menuitem", { name: "Find other coverage", exact: true });
  const chip = page.getByRole("link", { name: /Excluding docs\.rs/ });
  await given("Web results from the past week in French", async () => {
    await page.goto("/search?q=rust+axum&time=week&lang=fr");
    await expect(result(page, docsTitle)).toBeVisible();
  });
  await when("I open Docs.rs's site menu and point at Find other coverage", async () => {
    await siteMenu(page, "docs.rs").click();
    await coverage.hover();
  });
  await then("nothing is searched on News yet", async () => {
    await expect(coverage).toBeVisible();
    expect(news).toEqual([]);
  });
  await when("I choose it", async () => {
    await coverage.click();
  });
  await then("News searches the headline without Docs.rs, keeping time and language", async () => {
    await expect(page).toHaveURL(/type=news/);
    const url = new URL(page.url());
    expect(url.searchParams.get("q")).toBe(docsTitle);
    expect(url.searchParams.get("omit")).toBe("docs.rs");
    expect(url.searchParams.get("time")).toBe("week");
    expect(url.searchParams.get("lang")).toBe("fr");
    await expect(chip).toBeVisible();
    await expect(page.getByRole("link", { name: "Next", exact: true })).toHaveAttribute(
      "href",
      /omit=docs\.rs/,
    );
  });
  await when("News has nothing for the headline", async () => {
    await page.goto("/search?q=zz-empty&type=news&omit=docs.rs");
  });
  await then("I can edit the headline or remove the exclusion", async () => {
    await expect(page.getByText("No results for")).toBeVisible();
    await expect(page.getByRole("link", { name: "Remove exclusion", exact: true })).toHaveAttribute(
      "href",
      "/search?q=zz-empty&type=news",
    );
    await page.getByRole("button", { name: "Edit the headline", exact: true }).click();
    await expect(searchBox(page)).toBeFocused();
  });
  await when("News is down for the headline", async () => {
    await page.goto("/search?q=zz-down&type=news&omit=docs.rs");
  });
  await then("the failure is reported and the exclusion stays visible", async () => {
    await expect(page.getByRole("alert")).toBeVisible();
    await expect(page.getByText("No results for")).toHaveCount(0);
    await expect(chip).toBeVisible();
  });
  await when("I look at a video's site menu", async () => {
    await page.goto("/search?q=space&type=videos");
    await page
      .getByRole("button", { name: /^Site rules for / })
      .first()
      .click();
  });
  await then("videos don't offer Find other coverage", async () => {
    await expect(page.getByRole("menu")).toBeVisible();
    await expect(coverage).toHaveCount(0);
  });
});

test("a local Web search shows nearby places and a topic summary next to the results", async ({
  page,
}) => {
  const places = page.getByRole("region", { name: "Places" });
  const infobox = page.getByRole("complementary", { name: "Axum" });
  await given("a search for a kind of place in a city", async () => {
    await page.goto("/search?q=bakery+ghent");
  });
  await then("a Places card lists nearby places with their addresses", async () => {
    await expect(
      places.getByRole("link", { name: /^Mayana Bakery .*Sint-Pietersnieuwstraat/ }),
    ).toBeVisible();
    await expect(result(page, docsTitle)).toBeVisible();
  });
  await then("the provider's topic summary is shown with its links", async () => {
    await expect(infobox).toContainText("Web framework");
    await expect(infobox.getByRole("link", { name: "Repo" })).toBeVisible();
  });
  await when("I follow More places", async () => {
    await places.getByRole("link", { name: "More places" }).click();
  });
  await then("the Maps tab opens for the same search", async () => {
    await expect(page).toHaveURL(/q=bakery\+ghent.*type=maps|type=maps.*q=bakery\+ghent/);
    await expect(page.getByRole("link", { name: "Mayana Bakery" })).toBeVisible();
  });
  await when("I search for something that isn't a place", async () => {
    await page.goto("/search?q=rust+axum");
  });
  await then("no Places card is shown", async () => {
    await expect(result(page, repoTitle)).toBeVisible();
    await expect(places).toHaveCount(0);
  });
});

test("an image link opened in a new tab shows that image, and closing it stays on the grid", async ({
  page,
  context,
}) => {
  const title = "Ailurus fulgens (Panda roux) - 128";
  let link = "";
  await given("a link to an open image", async () => {
    await page.goto("/search?q=red+panda&type=images");
    await page
      .getByRole("list", { name: "Images" })
      .getByRole("link", { name: /Ailurus fulgens \(Panda roux\) - 128/ })
      .click();
    await expect(page.getByRole("dialog", { name: title })).toBeVisible();
    link = page.url();
  });
  const tab2 = await context.newPage();
  await when("I open the link in a new tab", async () => {
    await tab2.goto(link);
  });
  await then("the viewer shows that image", async () => {
    await expect(tab2.getByRole("dialog", { name: title })).toBeVisible();
    await expect(tab2.getByRole("dialog").getByText("2 / 5")).toBeVisible();
  });
  await when("I close the viewer", async () => {
    await tab2.getByRole("dialog").getByRole("button", { name: "Close" }).click();
  });
  await then("I stay on the grid in that tab, and the link no longer names the image", async () => {
    await expect(tab2.getByRole("dialog")).toHaveCount(0);
    await expect(tab2.getByRole("list", { name: "Images" })).toBeVisible();
    await expect(tab2).toHaveURL(/type=images/);
    await expect(tab2).not.toHaveURL(/img=/);
  });
  await when("I open a link to an image the search no longer has", async () => {
    const gone = new URL(link);
    gone.searchParams.set("img", "gone");
    await tab2.goto(gone.href);
  });
  await then("the grid shows without a viewer and the image is dropped from the link", async () => {
    await expect(tab2.getByRole("list", { name: "Images" })).toBeVisible();
    await expect(tab2).not.toHaveURL(/img=/);
    await expect(tab2.getByRole("dialog")).toHaveCount(0);
  });
});

test("a topic summary shows a photo and key facts, on wide screens and phones", async ({
  page,
}) => {
  // One copy of the card is hidden at each width, and role queries skip it.
  const card = page.getByRole("complementary", { name: "Cairo" });
  const photo = card.getByRole("img", { name: "Image of Cairo" });
  const facts = card.getByRole("term");
  const photoRequests: string[] = [];
  page.on("request", (r) => {
    if (new URL(r.url()).pathname === "/img") photoRequests.push(r.url());
  });
  await given("a wide screen and a search with a rich topic summary", async () => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto("/search?q=zz-infobox");
  });
  await then("the photo loads once, through ze-search, and links to its page", async () => {
    await expect
      .poll(() => photo.evaluate((img: HTMLImageElement) => img.naturalWidth))
      .toBeGreaterThan(0);
    expect(photoRequests).toHaveLength(1);
    expect(new URL(photoRequests[0]!).origin).toBe(new URL(page.url()).origin);
    await expect(card.getByRole("link", { name: "Image of Cairo, source page" })).toHaveAttribute(
      "href",
      "https://en.wikipedia.org/wiki/Cairo",
    );
  });
  await then("six facts show until I ask for more", async () => {
    await expect(facts).toHaveCount(6);
    await card.getByRole("button", { name: "Show more" }).click();
    await expect(facts).toHaveCount(9);
    await expect(card).toContainText("القاهرة");
  });
  await when("I open the same search on a phone", async () => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.reload();
  });
  await then("the card stays compact, with facts after expanding", async () => {
    await expect(photo).toBeVisible();
    await expect(facts).toHaveCount(0);
    await card.getByRole("button", { name: "Show more" }).click();
    await expect(facts).toHaveCount(9);
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(overflow).toBe(0);
  });
});

test("a topic photo never moves the page, and a broken one disappears", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const card = page.getByRole("complementary", { name: "Cairo" });
  const photo = card.getByRole("img", { name: "Image of Cairo" });
  let answer = () => {};
  const held = new Promise<void>((done) => (answer = done));
  let before: number;
  await given("a photo that is slow to arrive", async () => {
    await page.route("**/img?*", async (route) => {
      await held;
      await route.continue();
    });
    await page.goto("/search?q=zz-infobox");
    await expect(card).toBeVisible();
    before = (await card.boundingBox())!.height;
  });
  await then("the card keeps its height when the photo loads", async () => {
    answer();
    await expect
      .poll(() => photo.evaluate((img: HTMLImageElement) => img.naturalWidth))
      .toBeGreaterThan(0);
    expect((await card.boundingBox())!.height).toBe(before);
  });
  await when("the photo can't be fetched", async () => {
    await page.unrouteAll({ behavior: "wait" });
    await page.route("**/img?*", (route) => route.fulfill({ status: 404 }));
    await page.reload();
  });
  await then("the card shows without it", async () => {
    await expect(card).toContainText("capital and largest city");
    await expect(photo).toHaveCount(0);
    await expect(card.getByRole("link", { name: "Image of Cairo" })).toHaveCount(0);
  });
});
