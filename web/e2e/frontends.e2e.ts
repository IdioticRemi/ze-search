import type { Page } from "@playwright/test";
import { expect, given, test, then, when } from "./fixtures.ts";

const editor = (page: Page) => page.getByRole("region", { name: "Preferred front ends" });
const link = (page: Page, name: string) => page.getByRole("link", { name, exact: true });

async function pickSite(page: Page, name: string) {
  await editor(page).getByRole("combobox", { name: "Site" }).click();
  await page.getByRole("option", { name, exact: true }).click();
}
async function add(page: Page, origin: string) {
  await editor(page).getByLabel("Front end address").fill(origin);
  await editor(page).getByRole("button", { name: "Add", exact: true }).click();
}
async function setFrontends(page: Page, frontends: { site: string; origin: string }[]) {
  const prefs = (await (await page.request.get("/api/prefs")).json()) as object;
  const res = await page.request.put("/api/prefs", {
    data: { ...prefs, frontends },
    headers: { "Sec-Fetch-Site": "same-origin" },
  });
  expect(res.ok()).toBe(true);
}
const savedURLs = async (page: Page) => {
  const { items } = (await (await page.request.get("/api/saved")).json()) as {
    items: { url: string }[];
  };
  return items.map((i) => i.url);
};

test("I open YouTube results in my own instance, and take the rule away again", async ({
  page,
  stack,
}) => {
  const video =
    "The true Scale of the Universe – How Big is the Universe? | Space Documentary 2026";
  const original = "https://www.youtube.com/watch?v=7odTB3nlN6U";
  const mine = `${stack.stub}/watch?v=7odTB3nlN6U`;
  const host = new URL(stack.stub).host;
  const row = page.locator("[data-result]").filter({ hasText: video });
  const contacted: string[] = [];
  let searches = 0;
  page.on("request", (r) => {
    if (r.url().startsWith(stack.stub)) contacted.push(r.url());
    if (new URL(r.url()).pathname === "/api/search") searches++;
  });

  await given("no front end, and an address the server refuses", async () => {
    await page.goto("/settings#frontends");
    await expect(editor(page).getByText("Links open on their own site")).toBeVisible();
    await add(page, `${stack.stub}/path`);
    await expect(editor(page).getByRole("alert")).toContainText("without a path");
    await expect(editor(page).getByLabel("Front end address")).toHaveValue(`${stack.stub}/path`);
  });
  await when("I add my instance for YouTube and search videos", async () => {
    await add(page, stack.stub);
    await expect(editor(page).getByRole("button", { name: "Remove YouTube" })).toBeVisible();
    await expect(editor(page).getByLabel("Front end address")).toHaveValue("");
    await page.goto("/search?q=space&type=videos");
  });
  await then("the result keeps its site and says where it opens", async () => {
    await expect(link(page, video)).toHaveAttribute("href", mine);
    await expect(row).toContainText("youtube.com");
    await expect(row).toContainText(`opens in ${host}`);
    await expect(
      page.locator("[data-result]").filter({ hasText: "fedi.video" }).first(),
    ).not.toContainText("opens in");
    expect(contacted).toEqual([]);
  });
  await then("saving it keeps the original address", async () => {
    await row.getByRole("button", { name: `Save ${video}` }).click();
    await expect.poll(() => savedURLs(page)).toEqual([original]);
  });
  await then("its menu still opens the original", async () => {
    await row.getByRole("button", { name: /^Site rules for/ }).click();
    await expect(page.getByRole("menuitem", { name: "Open original" })).toHaveAttribute(
      "href",
      original,
    );
    await page.keyboard.press("Escape");
    await expect(page.getByRole("menu")).toHaveCount(0);
  });
  await then("a middle click and Enter after j open my instance", async () => {
    const popup = page.context().waitForEvent("page");
    await link(page, video).click({ button: "middle" });
    const tab = await popup;
    await expect(tab).toHaveURL(mine);
    await tab.close();
    await page.locator("body").click({ position: { x: 2, y: 400 } });
    for (let i = 0; i < 3; i++) await page.keyboard.press("j");
    await expect(link(page, video)).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(mine);
  });
  await when("I search again, then remove the rule in Settings", async () => {
    await page.goto("/");
    const box = page.getByRole("combobox", { name: "Search" });
    await box.fill("space");
    await box.press("Enter");
    await page.getByRole("link", { name: "Videos", exact: true }).click();
    await expect(link(page, video)).toHaveAttribute("href", mine);
    searches = 0;
    await page.getByRole("link", { name: "Settings", exact: true }).click();
    await editor(page).getByRole("button", { name: "Remove YouTube" }).click();
    await expect(editor(page).getByText("Saved", { exact: true })).toBeVisible();
    await page.goBack();
  });
  await then("the link is the original again, without a new search", async () => {
    await expect(link(page, video)).toHaveAttribute("href", original);
    await expect(page.getByText("opens in")).toHaveCount(0);
    expect(searches).toBe(0);
  });
});

test("a site I add myself is used by Peek, the infobox and my library", async ({ page, stack }) => {
  const original = "https://tides.example/2026/how-tides-work";
  const mine = `${stack.stub}/2026/how-tides-work`;
  await given("a front end for a site that isn't in the list", async () => {
    await page.goto("/settings#frontends");
    await pickSite(page, "Another site");
    await editor(page).getByLabel("Site domain").fill("Tides.example");
    await add(page, stack.stub);
    await expect(editor(page).getByRole("button", { name: "Remove tides.example" })).toBeVisible();
  });
  await when("I peek at a result and save it", async () => {
    await page.goto("/search?q=zz-peek+tides");
    await page.getByRole("button", { name: "Peek at How tides work" }).click();
    await page.getByRole("button", { name: "Save How tides work" }).click();
    await expect.poll(() => savedURLs(page)).toEqual([original]);
  });
  await then("Peek read the original page, but opens mine", async () => {
    const panel = page.locator("[data-peek-panel]");
    await expect(panel.getByRole("status")).toHaveText("Page text loaded.");
    await expect(panel.getByRole("link", { name: "Open site" })).toHaveAttribute("href", mine);
    await expect(panel).toContainText("opens in");
    expect(await (await fetch(`${stack.stub}/stub/pages`)).json()).toEqual(["tides.example"]);
  });
  await then("the library and its matches open mine", async () => {
    await page.goto("/saved");
    await expect(link(page, "How tides work")).toHaveAttribute("href", mine);
    await page.getByRole("link", { name: "ze-search", exact: false }).first().click();
    const box = page.getByRole("combobox", { name: "Search" });
    await box.fill("tides");
    await box.press("Enter");
    const matches = page.getByRole("region", { name: "From your library" });
    await expect(matches.getByRole("link", { name: "How tides work" })).toHaveAttribute(
      "href",
      mine,
    );
    await expect(matches).toContainText("opens in");
  });
  await then("infobox links use a front end too", async () => {
    await setFrontends(page, [{ site: "wikipedia.org", origin: stack.stub }]);
    await page.goto("/search?q=zz-infobox+cairo");
    const box = page.getByRole("complementary", { name: "Cairo" });
    await expect(box.getByRole("link", { name: "Wikipedia" })).toHaveAttribute(
      "href",
      `${stack.stub}/wiki/Cairo`,
    );
    await expect(box.getByRole("link", { name: "Wikidata" })).toHaveAttribute("href", /wikidata/);
  });
});
