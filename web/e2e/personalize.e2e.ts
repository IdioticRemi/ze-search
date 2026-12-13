import type { Page } from "@playwright/test";
import { expect, given, test, then, when } from "./fixtures.ts";

const searchURL = "/search?q=rust+axum";
const docsTitle = "axum - Rust - Docs.rs";
const repoTitle = "tokio-rs/axum";

const result = (page: Page, title: string) => page.getByRole("link", { name: title, exact: true });
const siteMenu = (page: Page, host: string) =>
  page.getByRole("button", { name: `Site rules for ${host}`, exact: true });
const settings = (page: Page) => page.getByRole("link", { name: "Settings", exact: true }).click();
const siteRules = (page: Page) => page.getByRole("region", { name: "Site rules" });

async function choose(page: Page, label: string, option: string) {
  await page.getByRole("combobox", { name: label, exact: true }).click();
  await page.getByRole("option", { name: option, exact: true }).click();
}

test("mobile settings can jump between sections and toggle a row by its description", async ({
  page,
}) => {
  await page.setViewportSize({ width: 320, height: 640 });
  await page.goto("/settings");
  const picker = page.getByRole("combobox", { name: "Jump to settings section" });
  await picker.selectOption("browser");
  await expect(page.locator("#browser")).toBeFocused();
  await picker.selectOption("search");
  await expect(page.locator("#search")).toBeFocused();
  const icons = page.getByRole("switch", { name: "Show site icons" });
  await expect(icons).toHaveAccessibleDescription(/Icons are fetched/);
  const checked = await icons.isChecked();
  await page.getByText(/Icons are fetched/).click();
  await expect(icons).toBeChecked({ checked: !checked });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
});

test("a blocked site disappears until I undo or remove its rule", async ({ page }) => {
  const docs = result(page, docsTitle);
  const remove = siteRules(page).getByRole("button", { name: "Remove rule for docs.rs" });
  const block = async () => {
    await siteMenu(page, "docs.rs").click();
    await page.getByRole("menuitemradio", { name: "Block", exact: true }).click();
  };

  await given("results from Docs.rs and GitHub", async () => {
    await page.goto(searchURL);
    await expect(docs).toBeVisible();
  });
  await when("I block Docs.rs from its site menu", block);
  await then("the Docs.rs result disappears and GitHub remains", async () => {
    await expect(docs).toHaveCount(0);
    await expect(result(page, repoTitle)).toBeVisible();
  });
  await when("I undo the block", async () => {
    await page.getByRole("button", { name: "Undo", exact: true }).click();
  });
  await then("Docs.rs comes back", async () => {
    await expect(docs).toBeVisible();
  });
  await when("I block Docs.rs again and open Settings after it saves", async () => {
    await block();
    await expect(page.getByRole("button", { name: "Undo", exact: true })).toBeEnabled();
    await settings(page);
  });
  await then("Site rules shows the saved block", async () => {
    await expect(siteRules(page).getByRole("combobox", { name: "Action for docs.rs" })).toHaveText(
      "Block",
    );
  });
  await when("I remove the rule and return to the search", async () => {
    await remove.click();
    await expect(remove).toHaveCount(0);
    await page.getByRole("link", { name: "Back", exact: true }).click();
  });
  await then("the Docs.rs result is back", async () => {
    await expect(docs).toBeVisible();
  });
});

test("raising and lowering a site changes where its results appear", async ({ page }) => {
  const rows = page
    .getByRole("article")
    .filter({ has: result(page, docsTitle).or(result(page, repoTitle)) });
  await given("Docs.rs normally appears before GitHub", async () => {
    await page.goto(searchURL);
    await expect(rows.first().getByRole("link", { name: docsTitle, exact: true })).toBeVisible();
  });
  await when("I raise GitHub from its site menu", async () => {
    await siteMenu(page, "github.com").click();
    await page.getByRole("menuitemradio", { name: "Raise", exact: true }).click();
  });
  await then("GitHub moves up and is marked Raised", async () => {
    await expect(rows.first().getByRole("link", { name: repoTitle, exact: true })).toBeVisible();
    await expect(rows.first().getByText("Raised", { exact: true })).toBeVisible();
  });
  await when("I lower GitHub from its site menu", async () => {
    await siteMenu(page, "github.com").click();
    await page.getByRole("menuitemradio", { name: "Lower", exact: true }).click();
  });
  await then("GitHub moves below Docs.rs and is marked Lowered", async () => {
    await expect(rows.first().getByRole("link", { name: docsTitle, exact: true })).toBeVisible();
    await expect(rows.last().getByText("Lowered", { exact: true })).toBeVisible();
  });
  await when("I remove the ranking rule from GitHub's menu", async () => {
    await siteMenu(page, "github.com").click();
    await page.getByRole("menuitem", { name: "Remove rule", exact: true }).click();
  });
  await then("the ranking label is gone", async () => {
    await expect(rows.last().getByText("Lowered", { exact: true })).toHaveCount(0);
  });
});

test("my site tag labels results until I remove it in Settings", async ({ page }) => {
  const docs = page.getByRole("article").filter({ has: result(page, docsTitle) });
  const tag = docs.getByText(/\bTrusted$/);
  await given("an untagged result from Docs.rs", async () => {
    await page.goto(searchURL);
    await expect(docs).toBeVisible();
    await expect(tag).toHaveCount(0);
  });
  await when("I mark Docs.rs as Trusted in its site menu", async () => {
    await siteMenu(page, "docs.rs").click();
    const trusted = page.getByRole("menuitemcheckbox", { name: "Trusted", exact: true });
    await trusted.click();
    await expect(trusted).toBeChecked();
    await expect(trusted).toBeEnabled();
    await trusted.press("Escape");
  });
  await then("the result displays my Trusted tag", async () => {
    await expect(tag).toBeVisible();
  });
  await when("I remove the tag in Settings and return to the search", async () => {
    await settings(page);
    const remove = siteRules(page).getByRole("button", { name: "Remove Trusted from docs.rs" });
    await remove.click();
    await expect(remove).toHaveCount(0);
    await page.getByRole("link", { name: "Back", exact: true }).click();
  });
  await then("Docs.rs is still visible and its tag is gone", async () => {
    await expect(docs).toBeVisible();
    await expect(tag).toHaveCount(0);
  });
});

test("Settings adds a site rule and a site tag, each with its own Add button", async ({ page }) => {
  const github = page.getByRole("article").filter({ has: result(page, repoTitle) });
  await given("Site rules in Settings", async () => {
    await page.goto("/settings#domains");
    await expect(siteRules(page).getByText(/No site rules yet/)).toBeVisible();
    for (const label of ["Site domain", "Site to tag"]) {
      const input = siteRules(page).getByLabel(label, { exact: true });
      const { height, buttons } = await input.evaluate((field: HTMLInputElement) => ({
        height: field.offsetHeight,
        buttons: Array.from(
          field.form!.querySelectorAll("button"),
          (button) => button.offsetHeight,
        ),
      }));
      expect(buttons).toEqual([height, height]);
    }
  });
  await when("I block docs.rs from the site rules form", async () => {
    await siteRules(page).getByLabel("Site domain").fill("docs.rs");
    await siteRules(page).getByRole("button", { name: "Add site rule" }).click();
  });
  await then("the rule is listed", async () => {
    await expect(siteRules(page).getByText(/No site rules yet/)).toHaveCount(0);
    await expect(siteRules(page).getByRole("combobox", { name: "Action for docs.rs" })).toHaveText(
      "Block",
    );
  });
  await when("I tag github.com as Trusted from the tagged sites form", async () => {
    await siteRules(page).getByLabel("Site to tag").fill("github.com");
    await choose(page, "Tag for new site", "Trusted");
    await siteRules(page).getByRole("button", { name: "Add tagged site" }).click();
  });
  await then("the tag is listed", async () => {
    await expect(
      siteRules(page).getByRole("button", { name: "Remove Trusted from github.com" }),
    ).toBeVisible();
  });
  await when("I search", async () => {
    await page.goto(searchURL);
  });
  await then("Docs.rs is blocked and GitHub carries my tag", async () => {
    await expect(github.getByText(/\bTrusted$/)).toBeVisible();
    await expect(result(page, docsTitle)).toHaveCount(0);
  });
});

test("reputation lists switch independently and label matching results", async ({ page }) => {
  const wikipedia = page.getByRole("switch", { name: "Wikipedia perennial sources" });
  const paywalls = page.getByRole("switch", { name: "Bypass Paywalls Clean" });
  const afp = page.getByRole("article").filter({
    has: result(page, "Phison Launches Purpose-Built Storage Solutions for New Space Economy"),
  });
  const tag = afp.getByText(/\bTrusted$/);
  await given("a News result from AFP and reputation lists off by default", async () => {
    await page.goto("/search?q=space&type=news");
    await expect(afp).toBeVisible();
    await expect(tag).toHaveCount(0);
    await settings(page);
    await expect(wikipedia).not.toBeChecked();
    await expect(paywalls).not.toBeChecked();
  });
  await when("I enable Wikipedia's list and leave the paywall list off", async () => {
    await wikipedia.click();
    await expect(wikipedia).toBeChecked();
    await expect(wikipedia).toBeEnabled();
    await expect(paywalls).not.toBeChecked();
    await page.getByRole("link", { name: "Back", exact: true }).click();
  });
  await then("AFP carries the Trusted label from Wikipedia", async () => {
    await expect(tag).toBeVisible();
    await siteMenu(page, "afp.com").click();
    await expect(
      page.getByRole("menuitemcheckbox", { name: /Trusted.*from Wikipedia/ }),
    ).toBeChecked();
    await page.keyboard.press("Escape");
  });
  await when("I enable the paywall list and switch Wikipedia off", async () => {
    await settings(page);
    await paywalls.click();
    await expect(paywalls).toBeChecked();
    await expect(wikipedia).toBeChecked();
    await wikipedia.click();
    await expect(wikipedia).not.toBeChecked();
    await expect(paywalls).toBeChecked();
    await expect(paywalls).toBeEnabled();
    await page.getByRole("link", { name: "Back", exact: true }).click();
  });
  await then("AFP loses the Wikipedia label", async () => {
    await expect(afp).toBeVisible();
    await expect(tag).toHaveCount(0);
  });
  await when("I switch the paywall list back off", async () => {
    await settings(page);
    await paywalls.click();
  });
  await then("both lists are off again", async () => {
    await expect(wikipedia).not.toBeChecked();
    await expect(paywalls).not.toBeChecked();
    await expect(paywalls).toBeEnabled();
  });
});

test("a saved lens narrows results across reload and pagination and can be edited or deleted", async ({
  page,
}) => {
  const docs = result(page, docsTitle);
  const repo = result(page, repoTitle);
  const lens = page.getByRole("combobox", { name: "Lens", exact: true });
  const name = page.getByLabel("Name (required)");
  const domains = page.getByLabel("Domains (required)");
  const edit = page.getByRole("button", { name: "Edit Rust docs", exact: true });

  await given("unfiltered results from Docs.rs and GitHub", async () => {
    await page.goto(searchURL);
    await expect(docs).toBeVisible();
    await expect(repo).toBeVisible();
  });
  await when("I submit a lens with an invalid domain in Settings", async () => {
    await settings(page);
    await name.fill("Rust docs");
    await domains.fill("bad domain");
    await page.getByRole("button", { name: "Create lens", exact: true }).click();
  });
  await then("Settings explains how to fix the domain and focuses the field", async () => {
    await expect(
      page.getByRole("alert").filter({ hasText: "Enter domains like example.com or paste URLs." }),
    ).toBeVisible();
    await expect(domains).toHaveAttribute("aria-invalid", "true");
    await expect(domains).toBeFocused();
  });
  await when("I save a Docs.rs lens and select it on the results page", async () => {
    await domains.fill("https://docs.rs/axum/latest/axum/\n\nsub.docs.rs");
    await expect(domains).not.toHaveAttribute("aria-invalid", "true");
    await page.getByRole("button", { name: "Create lens", exact: true }).click();
    await expect(edit).toBeVisible();
    await page.getByRole("link", { name: "Back", exact: true }).click();
    await choose(page, "Lens", "Rust docs");
  });
  await then("only the Docs.rs result remains", async () => {
    await expect(lens).toHaveText("Rust docs");
    await expect(docs).toBeVisible();
    await expect(repo).toHaveCount(0);
  });
  await when("I reload and go to the next page", async () => {
    await page.reload();
    await expect(lens).toHaveText("Rust docs");
    await expect(docs).toBeVisible();
    await expect(repo).toHaveCount(0);
    await page
      .getByRole("navigation", { name: "Pagination" })
      .getByRole("link", { name: "Next" })
      .click();
  });
  await then("the next page is still narrowed to Docs.rs", async () => {
    await expect(page.getByRole("link", { name: "Previous", exact: true })).toBeVisible();
    await expect(lens).toHaveText("Rust docs");
    await expect(docs).toBeVisible();
    await expect(repo).toHaveCount(0);
  });
  await when("I edit the lens to match GitHub instead", async () => {
    await settings(page);
    await edit.click();
    await expect(name).toHaveValue("Rust docs");
    await expect(domains).toHaveValue("docs.rs\nsub.docs.rs");
    await name.fill("Rust code");
    await domains.fill("github.com");
    await page.getByRole("button", { name: "Save lens", exact: true }).click();
    await expect(page.getByRole("button", { name: "Create lens", exact: true })).toBeVisible();
    await page.getByRole("link", { name: "Back", exact: true }).click();
  });
  await then("the same lens now keeps GitHub and filters out Docs.rs", async () => {
    await expect(lens).toHaveText("Rust code");
    await expect(repo).toBeVisible();
    await expect(docs).toHaveCount(0);
  });
  await when("I delete the lens and return to an unfiltered search", async () => {
    await settings(page);
    const remove = page.getByRole("button", { name: "Delete Rust code", exact: true });
    await remove.click();
    await expect(remove).toHaveCount(0);
    await page.getByRole("link", { name: "Back", exact: true }).click();
    await page.getByRole("link", { name: "Search all sites", exact: true }).click();
  });
  await then("both sites are visible and the lens is gone", async () => {
    await expect(docs).toBeVisible();
    await expect(repo).toBeVisible();
    await expect(lens).toHaveCount(0);
  });
});

test("a custom bang opens my destination and deleting it restores normal search", async ({
  page,
  external,
}) => {
  const remove = page.getByRole("button", { name: "Delete !zz-docs", exact: true });
  const search = page.getByRole("combobox", { name: "Search", exact: true });
  await given("the Bangs settings", async () => {
    await page.goto("/settings");
  });
  await when("I save a custom keyword for a documentation search", async () => {
    const bangs = page.getByRole("region", { name: "Bangs", exact: true });
    await bangs.getByLabel("Trigger", { exact: true }).fill("zz-docs");
    await bangs
      .getByLabel("URL with {q}", { exact: true })
      .fill("https://docs.example/search?q={q}");
    await bangs.getByRole("button", { name: "Add", exact: true }).click();
    await expect(remove).toBeVisible();
    await page.getByRole("link", { name: "Back", exact: true }).click();
  });
  await when("I submit a search ending in my bang", async () => {
    await search.fill("rust axum !zz-docs");
    await search.press("Enter");
  });
  await then("the browser attempts to open the destination with my query", async () => {
    await expect.poll(() => [...external]).toEqual(["https://docs.example/search?q=rust+axum"]);
    external.length = 0;
    // The guard records the redirect before the blocked page commits; let it
    // land so the next goto isn't interrupted by it.
    await page.waitForURL(/\/search\?/);
  });
  await when("I delete that bang and submit the same search again", async () => {
    await page.goto("/settings");
    await remove.click();
    await expect(remove).toHaveCount(0);
    await page.goto("/");
    await search.fill("rust axum !zz-docs");
    await search.press("Enter");
  });
  await then("the search stays on ze-search and shows results", async () => {
    await expect(result(page, docsTitle)).toBeVisible();
  });
});

test("I can hide a search tab on this device and bring it back", async ({ page }) => {
  const tabs = page.getByRole("navigation", { name: "Search type" });
  const images = tabs.getByRole("link", { name: "Images", exact: true });
  const web = tabs.getByRole("link", { name: "Web", exact: true });
  const appearance = page.getByRole("region", { name: "Appearance", exact: true });
  const toggle = appearance.getByRole("switch", { name: "Images", exact: true });
  await given("results with an Images tab", async () => {
    await page.goto(searchURL);
    await expect(images).toBeVisible();
  });
  await when("I hide Images in this device's Appearance settings", async () => {
    await settings(page);
    await expect(appearance.getByText("Always on (locked)", { exact: true })).toBeVisible();
    await expect(appearance.getByRole("switch", { name: "Web", exact: true })).toHaveCount(0);
    await expect(toggle).toBeChecked();
    await toggle.click();
    await page.getByRole("link", { name: "Back", exact: true }).click();
  });
  await then("the Images tab is gone after reloading and Web is still there", async () => {
    await page.reload();
    await expect(web).toBeVisible();
    await expect(images).toHaveCount(0);
  });
  await when("I turn the Images tab back on", async () => {
    await settings(page);
    await expect(toggle).not.toBeChecked();
    await toggle.click();
    await page.getByRole("link", { name: "Back", exact: true }).click();
  });
  await then("Images is available again", async () => {
    await expect(images).toBeVisible();
  });
});

test("settings accents update immediately and persist across themes and reloads", async ({
  page,
}) => {
  await page.goto("/settings");
  const picker = page.getByRole("radiogroup", { name: "Accent color" });
  const theme = page.getByRole("radiogroup", { name: "Theme" });
  const active = page.locator('nav [aria-current="location"]');
  const toggle = page
    .getByRole("region", { name: "Appearance" })
    .getByRole("switch", { name: "Images", exact: true });
  await expect(picker.getByRole("radio", { name: /vermilion/i })).toBeChecked();
  await theme.getByText("Dark", { exact: true }).click();
  await expect(toggle).toHaveCSS("background-color", "rgb(255, 128, 105)");
  await picker.getByText(/^ember$/i).click();
  await expect(toggle).toHaveCSS("background-color", "rgb(255, 158, 89)");
  await expect(active).toHaveCSS("color", "rgb(255, 158, 89)");
  await page.keyboard.press("ArrowRight");
  await expect(picker.getByRole("radio", { name: /coral/i })).toBeChecked();
  await theme.getByText("Light", { exact: true }).click();
  await page.reload();
  await expect(picker.getByRole("radio", { name: /coral/i })).toBeChecked();
  await expect(toggle).toHaveCSS("background-color", "rgb(177, 37, 68)");
  await picker.getByText(/^blue$/i).click();
  await expect(toggle).toHaveCSS("background-color", "oklch(0.48 0.14 255)");
});

test("my results language and light, dark and black themes survive a reload", async ({ page }) => {
  const language = page.getByRole("combobox", { name: "Results language", exact: true });
  const theme = page.getByRole("radiogroup", { name: "Theme", exact: true });
  await given("the default results language is Automatic", async () => {
    await page.goto(searchURL);
    await expect(language).toHaveText("Automatic (default)");
    await settings(page);
  });
  await when("I save Deutsch as my default results language", async () => {
    await choose(page, "Results language", "Deutsch");
    await expect(
      page.getByRole("region", { name: "Search", exact: true }).getByText("Saved", { exact: true }),
    ).toBeVisible();
  });
  for (const [name, background] of [
    ["Light", "oklch(0.985 0.003 85)"],
    ["Dark", "oklch(0.17 0.006 260)"],
    ["Black", "oklch(0 0 0)"],
  ]) {
    await when(`I choose ${name} and reload the results`, async () => {
      await theme.getByText(name, { exact: true }).click();
      await page.getByRole("link", { name: "Back", exact: true }).click();
      await page.reload();
    });
    await then(`the results still use ${name} and Deutsch`, async () => {
      await expect(page.getByRole("banner")).toHaveCSS("background-color", background);
      await expect(language).toHaveText("Deutsch (default)");
      await settings(page);
      await expect(theme.getByRole("radio", { name, exact: true })).toBeChecked();
    });
  }
});
