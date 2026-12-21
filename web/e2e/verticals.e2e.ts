import { expect, given, test, then, when } from "./fixtures.ts";

test("switching tabs keeps the query and updates the URL", async ({ page }) => {
  await given("a Web search", async () => {
    await page.goto("/search?q=space");
    await expect(page.getByRole("link", { name: "axum - Rust - Docs.rs" })).toBeVisible();
  });

  const tabs = page.getByRole("navigation", { name: "Search type" });
  await expect(tabs.getByRole("link", { name: "Web" })).toHaveAttribute("aria-current", "page");

  await when("I switch to Images", async () => {
    await tabs.getByRole("link", { name: "Images" }).click();
  });
  await then("the URL carries type=images and the image grid renders", async () => {
    await expect(page).toHaveURL(/\/search\?.*q=space/);
    await expect(page).toHaveURL(/type=images/);
    await expect(tabs.getByRole("link", { name: "Images" })).toHaveAttribute(
      "aria-current",
      "page",
    );
    await expect(page.getByRole("list", { name: "Images" })).toBeVisible();
  });

  await when("I switch to News", async () => {
    await tabs.getByRole("link", { name: "News" }).click();
  });
  await then("the URL carries type=news and news results render", async () => {
    await expect(page).toHaveURL(/q=space/);
    await expect(page).toHaveURL(/type=news/);
    await expect(tabs.getByRole("link", { name: "News" })).toHaveAttribute("aria-current", "page");
    await expect(
      page.getByRole("link", { name: /ISS astronauts 3D print human cells/ }),
    ).toBeVisible();
  });

  await when("I switch to Videos", async () => {
    await tabs.getByRole("link", { name: "Videos" }).click();
  });
  await then("the URL carries type=videos and video results render", async () => {
    await expect(page).toHaveURL(/q=space/);
    await expect(page).toHaveURL(/type=videos/);
    await expect(tabs.getByRole("link", { name: "Videos" })).toHaveAttribute(
      "aria-current",
      "page",
    );
    await expect(page.getByRole("link", { name: /Ascent \(2012\)/ })).toBeVisible();
  });

  await when("I switch to Maps", async () => {
    await tabs.getByRole("link", { name: "Maps" }).click();
  });
  await then("the URL carries type=maps and places render", async () => {
    await expect(page).toHaveURL(/q=space/);
    await expect(page).toHaveURL(/type=maps/);
    await expect(tabs.getByRole("link", { name: "Maps" })).toHaveAttribute("aria-current", "page");
    await expect(page.getByRole("link", { name: "Mayana Bakery" })).toBeVisible();
  });

  await when("I switch back to Web", async () => {
    await tabs.getByRole("link", { name: "Web" }).click();
  });
  await then("the URL returns to Web with the same query", async () => {
    await expect(page).toHaveURL(/q=space/);
    await expect(page).not.toHaveURL(/type=/);
    await expect(page.getByRole("link", { name: "axum - Rust - Docs.rs" })).toBeVisible();
  });
});

test("images render proxied thumbnails and the viewer navigates with arrows and closes with Escape or Back", async ({
  page,
}) => {
  await given("an Images search", async () => {
    await page.goto("/search?q=red+panda&type=images");
  });

  const grid = page.getByRole("list", { name: "Images" });
  const firstTitle = "File:Red Panda (25193861686).jpg - Wikimedia Commons";
  const secondTitle = "Ailurus fulgens (Panda roux) - 128";

  await then("the grid renders thumbnails through the same-origin image proxy", async () => {
    await expect(grid.getByRole("listitem")).toHaveCount(5);
    const firstImg = grid.getByRole("img", { name: firstTitle });
    await expect(firstImg).toBeVisible();
    await expect(firstImg).toHaveAttribute("src", /^\/img\?/);
    await expect
      .poll(() => firstImg.evaluate((el: HTMLImageElement) => el.complete && el.naturalWidth > 0))
      .toBe(true);
  });

  await when("I open the first image", async () => {
    await grid
      .getByRole("link", { name: new RegExp(firstTitle.replace(/[().]/g, "\\$&")) })
      .click();
  });

  const viewer = page.getByRole("dialog");
  await then("the viewer opens with the image details and updates the URL", async () => {
    await expect(viewer).toBeVisible();
    await expect(viewer).toHaveAccessibleName(firstTitle);
    await expect(viewer.getByText("1 / 5")).toBeVisible();
    await expect(viewer.getByText("4535 × 3004 · JPEG")).toBeVisible();
    await expect(viewer.getByRole("link", { name: "Visit page" })).toBeVisible();
    await expect(viewer.getByRole("link", { name: "Open image" })).toBeVisible();
    await expect(page).toHaveURL(/img=/);
  });

  const firstUrl = page.url();
  await when("I press ArrowRight", async () => {
    await page.keyboard.press("ArrowRight");
  });
  await then("the viewer advances to the second image", async () => {
    await expect(viewer).toHaveAccessibleName(secondTitle);
    await expect(viewer.getByText("2 / 5")).toBeVisible();
    expect(page.url()).not.toBe(firstUrl);
  });

  await when("I press ArrowLeft", async () => {
    await page.keyboard.press("ArrowLeft");
  });
  await then("the viewer returns to the first image", async () => {
    await expect(viewer).toHaveAccessibleName(firstTitle);
    await expect(viewer.getByText("1 / 5")).toBeVisible();
  });

  await when("I press Escape", async () => {
    await page.keyboard.press("Escape");
  });
  await then("the viewer closes and removes img from the URL", async () => {
    await expect(viewer).toBeHidden();
    await expect(page).not.toHaveURL(/img=/);
  });

  await when("I open the second image and go Back", async () => {
    await grid.getByRole("link", { name: /Ailurus fulgens \(Panda roux\) - 128/ }).click();
    await expect(viewer).toHaveAccessibleName(secondTitle);
    await page.goBack();
  });
  await then("Back closes the viewer and returns to the grid", async () => {
    await expect(viewer).toBeHidden();
    await expect(page).not.toHaveURL(/img=/);
  });
});

test("reloading an image viewer deep link reopens the same image", async ({ page }) => {
  const secondTitle = "Ailurus fulgens (Panda roux) - 128";
  await given("an open image viewer URL", async () => {
    await page.goto("/search?q=red+panda&type=images");
    await page
      .getByRole("list", { name: "Images" })
      .getByRole("link", { name: /Ailurus fulgens \(Panda roux\) - 128/ })
      .click();
    await expect(page.getByRole("dialog", { name: secondTitle })).toBeVisible();
  });

  await when("I reload the page", async () => {
    await page.reload();
  });
  await then("the same image reopens in the viewer", async () => {
    const viewer = page.getByRole("dialog", { name: secondTitle });
    await expect(viewer).toBeVisible();
    await expect(viewer.getByText("2 / 5")).toBeVisible();
  });

  await when("I close the viewer", async () => {
    await page.getByRole("dialog").getByRole("button", { name: "Close" }).click();
  });
  await then("I stay on the Images grid without img in the URL", async () => {
    await expect(page.getByRole("dialog")).toBeHidden();
    await expect(page).toHaveURL(/type=images/);
    await expect(page).not.toHaveURL(/img=/);
  });
});

test("images from a second provider, Brave, are credited in the viewer and under the grid", async ({
  page,
}) => {
  const providers = page.getByRole("region", { name: "Providers" });
  const grid = page.getByRole("list", { name: "Images" });
  const viewer = page.getByRole("dialog");
  const braveTitle = "Aurora over & Tromsø";
  await given("a Brave Search provider serving Images next to my SearXNG", async () => {
    await page.goto("/settings#providers");
    await providers.getByRole("button", { name: "Add provider" }).click();
    await providers.getByRole("radio", { name: /^Brave Search/ }).check();
    await providers.getByLabel("Name").fill("Brave");
    await providers.getByLabel("API key").fill("stub-key");
    await providers.getByRole("checkbox", { name: "Images" }).check();
    // Paid providers start as fallback-only; ask Brave on every search.
    await providers.getByRole("switch", { name: /^Fallback only/ }).uncheck();
    await providers.getByRole("button", { name: "Add provider" }).click();
    await expect(providers.getByRole("switch", { name: "Enable Brave" })).toBeChecked();
  });
  await when("I search Images", async () => {
    await page.goto("/search?q=red+panda&type=images");
  });
  await then("Brave's images join SearXNG's and the grid credits Brave", async () => {
    await expect(grid.getByRole("link", { name: /Red Panda \(25193861686\)/ })).toBeVisible();
    await expect(grid.getByRole("link", { name: new RegExp(braveTitle) })).toBeVisible();
    await expect(page.getByText("Results include Brave Search.")).toBeVisible();
  });
  await when("I open a Brave image", async () => {
    await grid.getByRole("link", { name: new RegExp(braveTitle) }).click();
  });
  await then("the viewer says it came via Brave Search", async () => {
    await expect(viewer).toHaveAccessibleName(braveTitle);
    await expect(viewer.getByText("via Brave Search")).toBeVisible();
  });
  await when("I move to an image from SearXNG", async () => {
    await page.keyboard.press("Escape");
    await grid.getByRole("link", { name: /Red Panda \(25193861686\)/ }).click();
  });
  await then("the viewer credits SearXNG's engine instead", async () => {
    await expect(viewer).toHaveAccessibleName(/Red Panda \(25193861686\)/);
    await expect(viewer.getByText(/^via /)).not.toHaveText(/Brave/);
  });
});

test("news shows publisher and age above titles, filters by time, and finds other coverage", async ({
  page,
}) => {
  const firstStory =
    "ISS astronauts 3D print human cells and tissues | Space photo of the day for Nov. 17, 2026";
  await given("a News search", async () => {
    await page.goto("/search?q=space&type=news");
  });

  await then("publisher and age appear above the article title", async () => {
    const firstArticle = page.getByRole("article").first();
    await expect(firstArticle.getByRole("link", { name: firstStory })).toBeVisible();
    await expect(firstArticle.getByText("Space.com")).toBeVisible();
    const publisherBox = await firstArticle.getByText("Space.com").boundingBox();
    const titleBox = await firstArticle.getByRole("heading", { name: firstStory }).boundingBox();
    expect(publisherBox && titleBox && publisherBox.y < titleBox.y).toBe(true);

    const datedArticle = page.getByRole("article").filter({ hasText: "Musique Libre Femmes" });
    await expect(datedArticle.getByText("May 4, 2026")).toBeVisible();
    const dateBox = await datedArticle.getByText("May 4, 2026").boundingBox();
    const datedTitleBox = await datedArticle.getByRole("heading").boundingBox();
    expect(dateBox && datedTitleBox && dateBox.y < datedTitleBox.y).toBe(true);
  });

  await when("I filter to the past week", async () => {
    await page.getByRole("combobox", { name: "Time range" }).click();
    await page.getByRole("option", { name: "Past week" }).click();
  });
  await then("the URL includes time=week", async () => {
    await expect(page).toHaveURL(/type=news/);
    await expect(page).toHaveURL(/time=week/);
  });

  await when("I choose Find other coverage from the first result's site menu", async () => {
    await page.getByRole("button", { name: "Site rules for space.com" }).first().click();
    await page.getByRole("menuitem", { name: "Find other coverage" }).click();
  });
  await then("the search omits space.com and shows an exclusion chip", async () => {
    await expect(page).toHaveURL(/type=news/);
    await expect(page).toHaveURL(/omit=space\.com/);
    await expect(page.getByRole("link", { name: /Excluding space\.com/ })).toBeVisible();
    await expect(page.getByRole("link", { name: firstStory })).toBeHidden();
    await expect(
      page.getByRole("link", { name: /Phison Launches Purpose-Built Storage Solutions/ }),
    ).toBeVisible();
  });

  await when("I remove the exclusion chip", async () => {
    await page.getByRole("link", { name: /Excluding space\.com/ }).click();
  });
  await then("omit is cleared and space.com stories reappear", async () => {
    await expect(page).not.toHaveURL(/omit=/);
    await expect(page.getByRole("link", { name: firstStory })).toBeVisible();
  });
});

test("videos render titles, durations and proxied thumbnails with a Show more button", async ({
  page,
}) => {
  await given("a Videos search", async () => {
    await page.goto("/search?q=space&type=videos");
  });

  await then(
    "the first batch renders with titles, durations, proxied thumbnails and Show more",
    async () => {
      const articles = page.getByRole("article");
      await expect(articles).toHaveCount(8);
      const first = articles.first();
      await expect(first.getByRole("link", { name: /Ascent \(2012\)/ })).toBeVisible();
      await expect(first.getByText("45:22")).toBeVisible();
      await expect(page.getByText("1:20:13")).toBeVisible();
      await expect(page.getByRole("button", { name: "Show more" })).toBeVisible();
    },
  );
});

test("videos Show more reveals additional results from the next page", async ({ page }) => {
  await given("a Videos search with more than one batch", async () => {
    await page.goto("/search?q=space&type=videos");
    await expect(page.getByRole("article")).toHaveCount(8);
  });
  await when("I click Show more", async () => {
    await page.getByRole("button", { name: "Show more" }).click();
  });
  await then("more video results appear", async () => {
    await expect.poll(() => page.getByRole("article").count()).toBeGreaterThan(8);
  });
});

test.describe("touch Maps", () => {
  test.use({ hasTouch: true });
  test("mobile Maps keeps the list usable and retries unavailable tiles", async ({ page }) => {
    await given("a narrow screen with a temporary tile outage", async () => {
      await page.setViewportSize({ width: 360, height: 740 });
      await page.route("**/api/tiles/**", (route) => route.fulfill({ status: 503 }));
      await page.goto("/search?q=bakery+ghent&type=maps");
    });
    const map = page.getByRole("region", { name: "Map of results" });
    await then("the address and directions are still available", async () => {
      await expect(map.getByText("Map tiles unavailable")).toBeVisible();
      const row = page.getByRole("article").filter({ hasText: "Mayana Bakery" });
      await expect(row.getByText(/Sint-Pietersnieuwstraat/)).toBeVisible();
      await expect(row.getByRole("link", { name: "Directions" })).toBeVisible();
    });
    await when("the service recovers and I retry", async () => {
      await page.unroute("**/api/tiles/**");
      await map.getByRole("button", { name: "Retry" }).click();
    });
    await then("the map loads without overflowing the screen", async () => {
      await expect(map.locator(".leaflet-tile-loaded").first()).toBeVisible();
      await expect(map.getByText("Map tiles unavailable")).toBeHidden();
      await expect(map.getByRole("group", { name: "Interactive map" })).toHaveCSS(
        "touch-action",
        "pan-x pan-y",
      );
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
        360,
      );
    });
    const pin = map.getByRole("button", { name: "Show Mayana Bakery in list" });
    const start = (await pin.boundingBox())!.x;
    await when("I drag with a mouse before enabling touch panning", async () => {
      const box = (await map.boundingBox())!;
      await page.mouse.move(box.x + 45, box.y + 120);
      await page.mouse.down();
      await page.mouse.move(box.x + 85, box.y + 120, { steps: 6 });
      await page.mouse.up();
    });
    await then("the pin moves with the mouse", async () => {
      await expect.poll(async () => (await pin.boundingBox())!.x).toBeGreaterThan(start + 20);
    });
    await when("I enable one-finger panning", async () => {
      await map.getByRole("button", { name: "Pan map with one finger" }).tap();
    });
    await then("the pan control stays highlighted and the map takes touch gestures", async () => {
      const pan = map.getByRole("button", { name: "Pan map with one finger" });
      await pan.hover();
      await expect(pan).toHaveAttribute("aria-pressed", "true");
      const link = page.getByRole("link", { name: "Mayana Bakery" });
      await expect(pan).toHaveCSS(
        "background-color",
        await link.evaluate((el) => getComputedStyle(el).color),
      );
      await expect(map.getByRole("group", { name: "Interactive map" })).toHaveCSS(
        "touch-action",
        "none",
      );
    });
  });
});

test("maps renders places, filters by Open at, and opens and closes the directions QR dialog", async ({
  page,
}) => {
  await given("a Maps search", async () => {
    await page.goto("/search?q=bakery+ghent&type=maps");
  });

  await then("places render with addresses and actions", async () => {
    await expect(page.getByRole("link", { name: "Mayana Bakery" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Norman bakery" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Kultur Bakery" })).toBeVisible();
    await expect(page.getByRole("article")).toHaveCount(5);
  });

  const map = page.getByRole("region", { name: "Map of results" });
  const mayanaPin = map.getByRole("button", { name: "Show Mayana Bakery in list" });
  await when("I select a place on the map", async () => {
    await mayanaPin.click();
  });
  await then("the matching result receives focus", async () => {
    await expect(page.getByRole("link", { name: "Mayana Bakery" })).toBeFocused();
    await expect(page.getByRole("button", { name: "Show Mayana Bakery on map" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
  });
  await when("I choose another place from the list", async () => {
    await page.getByRole("button", { name: "Show Norman bakery on map" }).click();
  });
  await then("the selection moves to that place", async () => {
    await expect(page.getByRole("button", { name: "Show Norman bakery on map" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    await expect(page.getByRole("button", { name: "Show Mayana Bakery on map" })).toHaveAttribute(
      "aria-pressed",
      "false",
    );
  });

  await when("I filter places with Open at for Sunday 10:00", async () => {
    await page.getByRole("button", { name: "Open at…" }).click();
    await page.getByLabel("Date").fill("2026-11-22");
    await page.getByRole("combobox", { name: "Hour" }).click();
    await page.getByRole("option", { name: "10" }).click();
    const minute = page.getByRole("combobox", { name: "Minute" });
    await minute.click();
    await expect(minute).toHaveAttribute("aria-expanded", "true");
    // Straight from Hour: the closing Hour list must not expose its own "00".
    expect(await page.getByRole("listbox").count()).toBe(1);
    await page.getByRole("option", { name: "00" }).click();
    await page.getByRole("button", { name: "Apply" }).click();
  });

  await then("open and unknown places are grouped and closed places are hidden", async () => {
    await expect(page).toHaveURL(/openAt=2026-11-22T10%3A00/);
    const openSection = page.getByRole("region", { name: /Open at 10:00/ });
    await expect(openSection.getByRole("link", { name: "Norman bakery" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Mayana Bakery" })).toBeHidden();
    await expect(mayanaPin).toHaveCount(0);
    await expect(map.getByRole("button", { name: "Show Norman bakery in list" })).toBeVisible();
    const unknownSection = page.getByRole("region", { name: /Hours unknown/ });
    await expect(unknownSection.getByRole("link", { name: "Kultur Bakery" })).toBeVisible();
    await expect(page.getByText("1 closed place hidden.")).toBeVisible();
  });

  await when("I clear the time filter", async () => {
    await page.getByRole("button", { name: "Clear time filter" }).click();
  });
  await then("all places return and openAt is removed from the URL", async () => {
    await expect(page).not.toHaveURL(/openAt=/);
    await expect(page.getByRole("link", { name: "Mayana Bakery" })).toBeVisible();
    await expect(page.getByRole("article")).toHaveCount(5);
  });

  const mayana = page.getByRole("article").filter({ hasText: "Mayana Bakery" });
  const openInTrigger = mayana.getByRole("button", { name: "Open in…" });
  await when("I open the directions QR dialog for Mayana Bakery", async () => {
    await openInTrigger.click();
    await page.getByRole("menuitem", { name: "Show directions QR" }).click();
  });

  const dialog = page.getByRole("dialog", { name: "Directions on your phone" });
  await then("the QR dialog shows the code, place name, and directions link", async () => {
    await expect(dialog).toBeVisible();
    await expect(dialog.getByText("Mayana Bakery")).toBeVisible();
    await expect(
      dialog.getByRole("img", { name: "QR code for Google Maps directions" }),
    ).toBeVisible();
    await expect(
      dialog.getByRole("link", {
        name: /google\.com\/maps\/dir\/\?api=1&destination=51\.0445594,3\.7266116/,
      }),
    ).toBeVisible();
    await expect(dialog.getByRole("button", { name: "Copy directions link" })).toBeVisible();
  });

  await when("I press Escape", async () => {
    await page.keyboard.press("Escape");
  });
  await then("the QR dialog closes and focus returns to Open in…", async () => {
    await expect(dialog).toBeHidden();
    await expect(openInTrigger).toBeFocused();
  });
});

test("maps local category and distance filters narrow pins and list consistently, open by keyboard, restore on Back, and fit mobile", async ({
  page,
}) => {
  const searchRequests: string[] = [];
  page.on("request", (req) => {
    if (req.url().includes("/api/search?") && req.url().includes("type=maps")) {
      searchRequests.push(req.url());
    }
  });

  await given("Ghent configured as my home area", async () => {
    await page.goto("/settings#search");
    const homeInput = page.getByRole("searchbox", { name: "Home area" });
    await homeInput.fill("Ghent");
    await page.getByRole("button", { name: "Find", exact: true }).click();
    await page
      .getByRole("list", { name: "Home area matches" })
      .getByRole("button", { name: /Ghent, Gent, East Flanders/ })
      .click();
    await expect(page.getByText("Ghent", { exact: true }).first()).toBeVisible();
  });

  await given("a Maps search with home-area distances computed by the backend", async () => {
    searchRequests.length = 0;
    await page.goto("/search?q=bakery+ghent&type=maps");
    await expect(page.getByRole("link", { name: "Mayana Bakery" })).toBeVisible();
    await expect(page.getByRole("article")).toHaveCount(5);
    expect(searchRequests.length).toBe(1);
    // Ghent itself is 0 m from the configured home area and remains visible.
    await expect(
      page
        .getByRole("article")
        .filter({ hasText: "Ghent, Gent, East Flanders" })
        .getByText(/· 0 m\b/),
    ).toBeVisible();
  });

  const map = page.getByRole("region", { name: "Map of results" });
  const activeFilters = page.getByRole("group", { name: "Active place filters" });

  await when("I open Filters by keyboard and filter to Bakery within 1 km", async () => {
    const filtersTrigger = page.getByRole("button", { name: "Filters" });
    await filtersTrigger.focus();
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog", { name: "Filter places" });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByText("From Ghent.")).toBeVisible();
    await dialog.getByLabel(/Bakery/).check();
    await dialog.getByLabel("Within 1 km").check();
    await dialog.getByRole("button", { name: "Apply" }).click();
  });

  await then(
    "only in-radius bakeries remain with matching pin/list numbers and no extra search request",
    async () => {
      await expect(page).toHaveURL(/category=bakery/);
      await expect(page).toHaveURL(/radiusKm=1/);
      expect(searchRequests.length).toBe(1);
      await expect(activeFilters.getByText("Showing 2 of 5 places")).toBeVisible();
      // Mayana Bakery is ~1.04 km from Ghent so it is excluded at the 1 km boundary.
      await expect(page.getByRole("link", { name: "Mayana Bakery" })).toBeHidden();
      await expect(page.getByRole("link", { name: "Norman bakery" })).toBeVisible();
      await expect(page.getByRole("link", { name: "Kultur Bakery" })).toBeVisible();
      // Consistent pin & list numbering: 1 = Norman bakery, 2 = Kultur Bakery.
      await expect(page.getByRole("button", { name: "Show Norman bakery on map" })).toHaveText("1");
      await expect(map.getByRole("button", { name: "Show Norman bakery in list" })).toHaveText("1");
      await expect(page.getByRole("button", { name: "Show Kultur Bakery on map" })).toHaveText("2");
      await expect(map.getByRole("button", { name: "Show Kultur Bakery in list" })).toHaveText("2");
    },
  );

  await when("I combine with Open at Sunday 10:00", async () => {
    await page.getByRole("button", { name: "Open at…" }).click();
    await page.getByLabel("Date").fill("2026-11-22");
    await page.getByRole("combobox", { name: "Hour" }).click();
    await page.getByRole("option", { name: "10" }).click();
    await page.getByRole("combobox", { name: "Minute" }).click();
    await page.getByRole("option", { name: "00" }).click();
    await page.getByRole("button", { name: "Apply" }).click();
  });

  await then("Open at composes on top of category and radius filters", async () => {
    await expect(page).toHaveURL(/openAt=2026-11-22T10%3A00/);
    await expect(activeFilters.getByText("Showing 2 of 5 places")).toBeVisible();
    await expect(
      page
        .getByRole("region", { name: /Open at 10:00/ })
        .getByRole("link", { name: "Norman bakery" }),
    ).toBeVisible();
    await expect(
      page
        .getByRole("region", { name: /Hours unknown/ })
        .getByRole("link", { name: "Kultur Bakery" }),
    ).toBeVisible();
    expect(searchRequests.length).toBe(1);
  });

  await when("I clear category/distance filters and then clear the time filter", async () => {
    await page.getByRole("button", { name: "Clear filters" }).click();
    await expect(page).not.toHaveURL(/category=/);
    await expect(page).not.toHaveURL(/radiusKm=/);
    await expect(page).toHaveURL(/openAt=2026-11-22T10%3A00/);
    await page.getByRole("button", { name: "Clear time filter" }).click();
    await expect(page).not.toHaveURL(/openAt=/);
    await expect(page.getByRole("article")).toHaveCount(5);
    await page.goBack();
    await page.goBack();
  });

  await then("Back restores the combined filters without an extra search request", async () => {
    await expect(page).toHaveURL(/category=bakery/);
    await expect(page).toHaveURL(/radiusKm=1/);
    await expect(page).toHaveURL(/openAt=2026-11-22T10%3A00/);
    await expect(activeFilters.getByText("Showing 2 of 5 places")).toBeVisible();
    expect(searchRequests.length).toBe(1);
  });

  await when("I view the filtered map on a narrow mobile viewport", async () => {
    await page.setViewportSize({ width: 390, height: 844 });
  });

  await then("active filters and map stay usable without horizontal overflow", async () => {
    await expect(page.getByRole("group", { name: "Active place filters" })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
      390,
    );
  });
});

test("maps place details: pin → details → QR → return, row → details preserving pan, raw hours, incomplete data, and filter close", async ({
  page,
}) => {
  await given("a desktop Maps search", async () => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto("/search?q=bakery+ghent&type=maps");
    await expect(page.getByRole("link", { name: "Mayana Bakery" })).toBeVisible();
  });

  const map = page.getByRole("region", { name: "Map of results" });
  const mayanaPin = map.getByRole("button", { name: "Show Mayana Bakery in list" });
  const mapDetailsBtn = map.getByRole("button", { name: "Details for Mayana Bakery" });

  await when("I select a pin and open Details from the selected-place control", async () => {
    await mayanaPin.click();
    await expect(mapDetailsBtn).toBeVisible();
    await mapDetailsBtn.click();
  });

  const details = page.getByRole("dialog", { name: "Mayana Bakery" });
  await then("the details panel opens with address, weekly hours, and focus inside", async () => {
    await expect(details).toBeVisible();
    await expect(details).toHaveAttribute("aria-modal", "false");
    await expect(details.getByText(/Sint-Pietersnieuwstraat/)).toBeVisible();
    await expect(details.getByText("11:00–18:00").first()).toBeVisible();
    await expect(details.getByRole("button", { name: "Close place details" })).toBeFocused();
  });

  const detailsOpenIn = details.getByRole("button", { name: "Open in…" });
  await when("I open the directions QR dialog from details and press Escape twice", async () => {
    await detailsOpenIn.click();
    await page.getByRole("menuitem", { name: "Show directions QR" }).click();
    const qrDialog = page.getByRole("dialog", { name: "Directions on your phone" });
    await expect(qrDialog).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(qrDialog).toBeHidden();
    await expect(details).toBeVisible();
    await expect(detailsOpenIn).toBeFocused();
    await page.keyboard.press("Escape");
  });
  await then("details closes and focus returns to the selected-place Details button", async () => {
    await expect(details).toBeHidden();
    await expect(mapDetailsBtn).toBeFocused();
    await expect(page.getByRole("button", { name: "Show Mayana Bakery on map" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
  });

  await when("I pan the map away and open Details from a row", async () => {
    const box = (await map.boundingBox())!;
    await page.mouse.move(box.x + box.width * 0.5, box.y + box.height * 0.5);
    await page.mouse.down();
    await page.mouse.move(box.x + box.width * 0.5 + 80, box.y + box.height * 0.5, { steps: 6 });
    await page.mouse.up();
    const pinCenter = async () => {
      const p = (await mayanaPin.boundingBox())!;
      return p.x + p.width / 2;
    };
    const pinBefore = await pinCenter();
    const rowDetails = page
      .getByRole("article")
      .filter({ hasText: "Kultur Bakery" })
      .getByRole("button", { name: "Details for Kultur Bakery" });
    await rowDetails.click();
    const kulturDetails = page.getByRole("dialog", { name: "Kultur Bakery" });
    await expect(kulturDetails).toBeVisible();
    await expect(
      kulturDetails.getByText("Tu-Fr 08:30-18:00, Sa 08:00-18:00, Su 08:00-13:00"),
    ).toBeVisible();
    // Selected pin scales slightly (1.2x), so compare center coordinates to verify zero pan.
    expect(await pinCenter()).toBeCloseTo(pinBefore, 0);
    await kulturDetails.getByRole("button", { name: "Close place details" }).click();
    await expect(rowDetails).toBeFocused();
    expect(await pinCenter()).toBeCloseTo(pinBefore, 0);
  });

  await when("I open Details for a place with incomplete data", async () => {
    const ghentDetails = page
      .getByRole("article")
      .filter({ hasText: "Ghent, Gent, East Flanders" })
      .getByRole("button", { name: /Details for Ghent/ });
    await ghentDetails.click();
    const dialog = page.getByRole("dialog", { name: /Ghent, Gent, East Flanders/ });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByText("Address")).toHaveCount(0);
    await expect(dialog.getByText("Hours")).toHaveCount(0);
    await expect(dialog.getByText("Phone")).toHaveCount(0);
    await dialog.getByRole("button", { name: "Close place details" }).click();
  });

  await when("I press / to focus search and press Escape", async () => {
    await page
      .getByRole("article")
      .filter({ hasText: "Mayana Bakery" })
      .getByRole("button", { name: "Details for Mayana Bakery" })
      .click();
    await expect(details).toBeVisible();
    await page.keyboard.press("/");
    await expect(page.getByRole("combobox", { name: "Search" })).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(details).toBeVisible();
    await details.getByRole("button", { name: "Close place details" }).click();
    await expect(details).toBeHidden();
  });

  await when(
    "I open Norman bakery details, apply Open at keeping it visible, and close",
    async () => {
      await page
        .getByRole("article")
        .filter({ hasText: "Norman bakery" })
        .getByRole("button", { name: "Details for Norman bakery" })
        .click();
      const normanDetails = page.getByRole("dialog", { name: "Norman bakery" });
      await expect(normanDetails).toBeVisible();
      await page.getByRole("button", { name: "Open at…" }).click();
      await page.getByLabel("Date").fill("2026-11-22");
      await page.getByRole("combobox", { name: "Hour" }).click();
      await page.getByRole("option", { name: "10" }).click();
      await page.getByRole("combobox", { name: "Minute" }).click();
      await page.getByRole("option", { name: "00" }).click();
      await page.getByRole("button", { name: "Apply" }).click();
      await expect(normanDetails).toBeVisible();
      await normanDetails.getByRole("button", { name: "Close place details" }).click();
      await expect(
        page
          .getByRole("article")
          .filter({ hasText: "Norman bakery" })
          .getByRole("button", { name: "Details for Norman bakery" }),
      ).toBeFocused();
      await page.getByRole("button", { name: "Clear time filter" }).click();
    },
  );

  await when("I open Mayana Bakery details and apply an Open at filter that hides it", async () => {
    await page
      .getByRole("article")
      .filter({ hasText: "Mayana Bakery" })
      .getByRole("button", { name: "Details for Mayana Bakery" })
      .click();
    await expect(details).toBeVisible();
    await page.getByRole("button", { name: "Open at…" }).click();
    await page.getByLabel("Date").fill("2026-11-22");
    await page.getByRole("combobox", { name: "Hour" }).click();
    await page.getByRole("option", { name: "10" }).click();
    await page.getByRole("combobox", { name: "Minute" }).click();
    await page.getByRole("option", { name: "00" }).click();
    await page.getByRole("button", { name: "Apply" }).click();
  });
  await then("the stale details panel closes automatically", async () => {
    await expect(details).toBeHidden();
    await expect(page.getByText("1 closed place hidden.")).toBeVisible();
  });
});

test.describe("touch Maps place details", () => {
  test.use({ hasTouch: true });
  test("narrow mobile opens an accessible bottom sheet without overflow", async ({ page }) => {
    await given("a narrow touch screen on Maps", async () => {
      await page.setViewportSize({ width: 360, height: 740 });
      await page.goto("/search?q=bakery+ghent&type=maps");
      await expect(page.getByRole("link", { name: "Mayana Bakery" })).toBeVisible();
    });
    const rowBtn = page
      .getByRole("article")
      .filter({ hasText: "Mayana Bakery" })
      .getByRole("button", { name: "Details for Mayana Bakery" });
    await when("I tap Details on a row", async () => {
      await rowBtn.tap();
    });
    const sheet = page.getByRole("dialog", { name: "Mayana Bakery" });
    const closeBtn = sheet.getByRole("button", { name: "Close place details" });
    await then("the sheet opens modally with inert background and no overflow", async () => {
      await expect(sheet).toBeVisible();
      await expect(sheet).toHaveAttribute("aria-modal", "true");
      await expect(closeBtn).toBeFocused();
      expect(await page.evaluate(() => document.getElementById("root")?.inert ?? false)).toBe(true);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
        360,
      );
    });
    await when("I press /, j, k, Shift+Tab and Tab from the Close button", async () => {
      for (const key of ["/", "j", "k"]) {
        await page.keyboard.press(key);
        await expect(closeBtn).toBeFocused();
      }
      await page.keyboard.press("Shift+Tab");
      expect(await sheet.evaluate((el) => el.contains(document.activeElement))).toBe(true);
      for (let i = 0; i < 6; i++) {
        await page.keyboard.press("Tab");
        expect(await sheet.evaluate((el) => el.contains(document.activeElement))).toBe(true);
      }
    });
    await when("I open Open in… and tap the dimmed backdrop", async () => {
      const sheetOpenIn = sheet.getByRole("button", { name: "Open in…" });
      await sheetOpenIn.tap();
      await expect(page.getByRole("menu")).toBeVisible();
      // Tap above the bottom sheet so only the menu closes, not the sheet.
      await page.touchscreen.tap(180, 120);
      await expect(page.getByRole("menu")).toBeHidden();
      await expect(sheet).toBeVisible();
    });
    await when("I open the nested QR dialog from the sheet and press Escape twice", async () => {
      const sheetOpenIn = sheet.getByRole("button", { name: "Open in…" });
      await sheetOpenIn.tap();
      await page.getByRole("menuitem", { name: "Show directions QR" }).tap();
      const qrDialog = page.getByRole("dialog", { name: "Directions on your phone" });
      await expect(qrDialog).toBeVisible();
      await page.keyboard.press("Escape");
      await expect(qrDialog).toBeHidden();
      await expect(sheet).toBeVisible();
      await expect(sheetOpenIn).toBeFocused();
      await page.keyboard.press("Escape");
    });
    await then(
      "the sheet closes, background is interactive and focus returns to Details",
      async () => {
        await expect(sheet).toBeHidden();
        expect(await page.evaluate(() => document.getElementById("root")?.inert ?? false)).toBe(
          false,
        );
        await expect(rowBtn).toBeFocused();
      },
    );
    await when("I reopen and dismiss the sheet via Close", async () => {
      await rowBtn.tap();
      await expect(sheet).toBeVisible();
      await closeBtn.tap();
    });
    await then("the sheet closes and focus returns to Details", async () => {
      await expect(sheet).toBeHidden();
      await expect(rowBtn).toBeFocused();
    });
  });
});

test("turning a tab off in Settings hides it from search until turned back on", async ({
  page,
}) => {
  await given("Settings with all tabs enabled", async () => {
    await page.goto("/settings");
  });

  const appearance = page.getByRole("region", { name: "Appearance" });
  await when("I turn off the Videos tab", async () => {
    const videosSwitch = appearance.getByRole("switch", { name: "Videos" });
    await expect(videosSwitch).toHaveAttribute("aria-checked", "true");
    await videosSwitch.click();
    await expect(videosSwitch).toHaveAttribute("aria-checked", "false");
  });

  await then("Videos is hidden from the search tabs bar", async () => {
    await page.goto("/search?q=space");
    const tabs = page.getByRole("navigation", { name: "Search type" });
    await expect(tabs.getByRole("link", { name: "Web" })).toBeVisible();
    await expect(tabs.getByRole("link", { name: "Images" })).toBeVisible();
    await expect(tabs.getByRole("link", { name: "Videos" })).toBeHidden();
  });

  await when("I return to Settings and turn Videos back on", async () => {
    await page.goto("/settings");
    const videosSwitch = appearance.getByRole("switch", { name: "Videos" });
    await expect(videosSwitch).toHaveAttribute("aria-checked", "false");
    await videosSwitch.click();
    await expect(videosSwitch).toHaveAttribute("aria-checked", "true");
  });

  await then("Videos reappears in the search tabs bar", async () => {
    await page.goto("/search?q=space");
    const tabs = page.getByRole("navigation", { name: "Search type" });
    await expect(tabs.getByRole("link", { name: "Videos" })).toBeVisible();
  });
});
