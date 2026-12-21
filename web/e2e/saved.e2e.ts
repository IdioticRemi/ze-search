import type { Page } from "@playwright/test";
import { expect, given, test, then, when } from "./fixtures.ts";

const q = "rust axum";
const docsTitle = "axum - Rust - Docs.rs";

const saveButton = (page: Page, name: string) =>
  page.getByRole("button", { name: `Save ${name}`, exact: true });

/** Clicks a save toggle and waits until the server has stored it. */
async function save(page: Page, name: string | RegExp) {
  const button =
    typeof name === "string"
      ? saveButton(page, name)
      : page.getByRole("button", { name, pressed: false }).first();
  await Promise.all([
    page.waitForResponse((r) => r.url().endsWith("/api/saved") && r.request().method() === "POST"),
    button.click(),
  ]);
}

const library = (page: Page) => page.getByRole("main");
/** A collection in the Collections sidebar (name followed by its count). */
const collection = (page: Page, name: string) =>
  page
    .getByRole("navigation", { name: "Collections" })
    .getByRole("link", { name: new RegExp(`^${name} \\d+$`) });
/** The live item count above the library list. */
const count = (page: Page) => library(page).getByRole("status");
const card = (page: Page, title: string | RegExp) =>
  library(page).getByRole("article", { name: title });

test("I save one of each kind, organise them and find them again with !saved", async ({ page }) => {
  await given("one web, image, place, news and video result saved", async () => {
    await page.goto(`/search?q=${encodeURIComponent(q)}`);
    await save(page, docsTitle);
    await expect(saveButton(page, docsTitle)).toHaveAttribute("aria-pressed", "true");

    await page.goto(`/search?q=${encodeURIComponent(q)}&type=images`);
    await page.locator("[data-image-id]").first().click();
    const viewer = page.locator("dialog[open]");
    await Promise.all([
      page.waitForResponse(
        (r) => r.url().endsWith("/api/saved") && r.request().method() === "POST",
      ),
      viewer.getByRole("button", { name: /^Save / }).click(),
    ]);
    // Filing works inside the modal viewer, and Escape closes only the popover.
    await viewer.getByRole("button", { name: /^Collections for / }).click();
    await viewer.getByRole("textbox", { name: "New collection" }).fill("Wallpapers");
    await Promise.all([
      page.waitForResponse(
        (r) => r.url().endsWith("/api/saved/collections") && r.request().method() === "POST",
      ),
      viewer.getByRole("button", { name: "Add", exact: true }).click(),
    ]);
    await expect(viewer.getByRole("checkbox", { name: "Wallpapers" })).toBeChecked();
    await page.keyboard.press("Escape");
    await expect(viewer.getByRole("checkbox", { name: "Wallpapers" })).toHaveCount(0);
    await expect(viewer).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(viewer).toHaveCount(0);

    await page.goto(`/search?q=${encodeURIComponent(q)}&type=maps`);
    await save(page, "Mayana Bakery");
    await save(page, "Kultur Bakery");

    await page.goto(`/search?q=${encodeURIComponent(q)}&type=news`);
    await save(page, /^Save ISS astronauts/);

    await page.goto(`/search?q=${encodeURIComponent(q)}&type=videos`);
    await save(page, /^Save Ascent \(2012\)/);
  });

  await when("I reload the library", async () => {
    await page.goto("/saved");
    await page.reload();
  });
  await then("every kind is there, newest first", async () => {
    await expect(page.getByRole("heading", { name: "Saved", level: 1 })).toBeVisible();
    await expect(count(page)).toHaveText("6 items");
    for (const kind of ["Web", "News", "Images", "Places", "Videos"]) {
      await expect(page.getByRole("button", { name: new RegExp(`^${kind} \\d`) })).toBeVisible();
    }
  });

  await when("I add notes and tags to the Docs.rs page", async () => {
    await page.getByRole("button", { name: `Edit ${docsTitle}` }).click();
    await page.getByRole("textbox", { name: "Notes" }).fill("Start with the routing chapter.");
    await page.getByRole("textbox", { name: /^Tags/ }).fill("docs, weekend");
    await page.getByRole("button", { name: "Save", exact: true }).click();
  });
  await then("they show on the item and survive a reload", async () => {
    await page.reload();
    await expect(card(page, docsTitle).getByText("Start with the routing chapter.")).toBeVisible();
    await expect(
      card(page, docsTitle).getByRole("button", { name: "Show items tagged weekend" }),
    ).toBeVisible();
  });

  await when("I share Mayana Bakery between two new collections", async () => {
    for (const name of ["Ghent trip", "Bakeries"]) {
      await page.getByRole("button", { name: "New collection" }).click();
      await page.getByRole("textbox", { name: "Collection name" }).fill(name);
      await page.getByRole("button", { name: "Add", exact: true }).click();
      await expect(collection(page, name)).toBeVisible();
    }
    await page.getByRole("button", { name: "Edit Mayana Bakery" }).click();
    await card(page, "Mayana Bakery").getByRole("checkbox", { name: "Ghent trip" }).check();
    await card(page, "Mayana Bakery").getByRole("checkbox", { name: "Bakeries" }).check();
    await card(page, "Mayana Bakery").getByRole("button", { name: "Save", exact: true }).click();
  });
  await then("each collection holds it, and only that saved place is mapped", async () => {
    await collection(page, "Bakeries").click();
    await expect(count(page)).toHaveText("1 item");
    await collection(page, "Ghent trip").click();
    await expect(card(page, "Mayana Bakery")).toBeVisible();
    await page.getByRole("button", { name: "Map", exact: true }).click();
    await expect(count(page)).toHaveText("1 item · 1 on the map");
    await expect(page.locator(".ze-map-pin")).toHaveCount(1);
    await expect(page.locator(".ze-map-pin")).toHaveAttribute(
      "aria-label",
      "Show Mayana Bakery in list",
    );
  });

  await when("I delete one collection", async () => {
    await page.getByRole("button", { name: "Delete", exact: true }).click();
    await page.getByRole("button", { name: "Delete collection" }).click();
  });
  await then("its item stays in All saved and the other collection", async () => {
    await expect(collection(page, "Ghent trip")).toHaveCount(0);
    await collection(page, "Bakeries").click();
    // The map view stays on while switching collections.
    await expect(count(page)).toHaveText("1 item · 1 on the map");
    await expect(page.getByRole("link", { name: "Mayana Bakery", exact: true })).toBeVisible();
  });

  const searches: string[] = [];
  await when("I search !saved routing from the search box", async () => {
    await page.goto("/");
    page.on("request", (r) => {
      if (new URL(r.url()).pathname.startsWith("/api/search")) searches.push(r.url());
    });
    await page.getByRole("combobox", { name: "Search" }).fill("!saved routing");
    await page.keyboard.press("Enter");
  });
  await then("the library opens filtered to my note, without asking a provider", async () => {
    await expect(page).toHaveURL(/\/saved\?q=routing$/);
    await expect(page.getByRole("searchbox", { name: "Search saved items" })).toHaveValue(
      "routing",
    );
    await expect(count(page)).toHaveText("1 item");
    await expect(card(page, docsTitle)).toBeVisible();
    expect(searches).toEqual([]);
  });

  await when("I remove it, confirming that its notes go too", async () => {
    await page.getByRole("button", { name: `Remove ${docsTitle}` }).click();
    await expect(page.getByText("Notes and tags will be deleted.")).toBeVisible();
    await card(page, docsTitle).getByRole("button", { name: "Remove", exact: true }).click();
  });
  await then("it is gone after a reload and the result is no longer marked saved", async () => {
    await page.reload();
    await expect(page.getByText("Nothing matches")).toBeVisible();
    await page.goto(`/search?q=${encodeURIComponent(q)}`);
    await expect(saveButton(page, docsTitle)).toHaveAttribute("aria-pressed", "false");
  });
});

test("!saved from the address bar opens the library; a failed save rolls back", async ({
  page,
}) => {
  await given("the address bar search !saved bakery", async () => {
    await page.goto("/search?q=!saved+bakery");
  });
  await then("the library opens with that search", async () => {
    await expect(page).toHaveURL(/\/saved\?q=bakery$/);
    await expect(page.getByText("Nothing saved yet")).toBeVisible();
  });

  await given("the server refuses the next save", async () => {
    await page.goto(`/search?q=${encodeURIComponent(q)}`);
    let failed = false;
    await page.route("**/api/saved", async (route) => {
      if (route.request().method() === "POST" && !failed) {
        failed = true;
        await route.fulfill({
          status: 500,
          json: { error: "internal error", code: "internal" },
        });
        return;
      }
      await route.fallback();
    });
  });
  await when("I save with the keyboard", async () => {
    await saveButton(page, docsTitle).focus();
    await page.keyboard.press("Enter");
  });
  await then("the toggle rolls back and says why", async () => {
    await expect(page.getByRole("alert")).toHaveText("Couldn't save.");
    await expect(saveButton(page, docsTitle)).toHaveAttribute("aria-pressed", "false");
  });
  await when("I try again", async () => {
    await Promise.all([
      page.waitForResponse(
        (r) => r.url().endsWith("/api/saved") && r.request().method() === "POST",
      ),
      page.keyboard.press("Space"),
    ]);
  });
  await then("it is saved", async () => {
    await expect(saveButton(page, docsTitle)).toHaveAttribute("aria-pressed", "true");
    await page.reload();
    await expect(saveButton(page, docsTitle)).toHaveAttribute("aria-pressed", "true");
  });
});

test.describe("touch", () => {
  test.use({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 844 } });

  test("a place can be saved and filed with taps in dark mode", async ({ page }) => {
    await given("dark mode on a phone with map results", async () => {
      await page.goto("/");
      await page.evaluate(() => localStorage.setItem("ze.theme", "dark"));
      await page.goto(`/search?q=${encodeURIComponent(q)}&type=maps`);
    });
    await when("I tap save, then file it in a new collection", async () => {
      await Promise.all([
        page.waitForResponse(
          (r) => r.url().endsWith("/api/saved") && r.request().method() === "POST",
        ),
        saveButton(page, "Mayana Bakery").tap(),
      ]);
      await page.getByRole("button", { name: "Collections for Mayana Bakery" }).tap();
      await page.getByRole("textbox", { name: "New collection" }).fill("Weekend");
      await Promise.all([
        page.waitForResponse(
          (r) => r.url().endsWith("/api/saved/collections") && r.request().method() === "POST",
        ),
        page.getByRole("button", { name: "Add", exact: true }).tap(),
      ]);
    });
    await then("the controls are large enough and the collection holds it", async () => {
      await expect(page.getByRole("checkbox", { name: "Weekend" })).toBeChecked();
      const box = await saveButton(page, "Mayana Bakery").boundingBox();
      expect(box!.height).toBeGreaterThanOrEqual(44);
      await page.goto("/saved");
      await collection(page, "Weekend").tap();
      await expect(card(page, "Mayana Bakery")).toBeVisible();
    });
  });
});
