import type { Page } from "@playwright/test";
import { expect, given, test, then, when } from "./fixtures.ts";

async function addNominatim(page: Page, stub: string) {
  const res = await page.request.post("/api/providers", {
    data: {
      type: "nominatim",
      name: "Nominatim",
      enabled: true,
      useMode: "always",
      config: { url: `${stub}/nominatim` },
    },
  });
  expect(res.ok()).toBe(true);
}

async function dragMap(page: Page, dx: number, dy: number) {
  const map = page.getByRole("region", { name: "Map of results" });
  const box = (await map.boundingBox())!;
  const startX = box.x + box.width / 2;
  const startY = box.y + box.height / 2;
  await page.mouse.move(startX, startY);
  await page.mouse.down();
  await page.mouse.move(startX + dx, startY + dy, { steps: 10 });
  await page.mouse.up();
}

test("maps hides Search this area when no bounded provider is configured", async ({ page }) => {
  const searchRequests: string[] = [];
  page.on("request", (req) => {
    if (req.url().includes("/api/search")) searchRequests.push(req.url());
  });

  await given("a default stack without a bounded maps provider", async () => {
    await page.goto("/search?q=bakery&type=maps");
    await expect(page.getByRole("link", { name: "Mayana Bakery" })).toBeVisible();
    await expect(page.locator(".leaflet-tile-loaded").first()).toBeVisible();
  });

  const baselineCount = searchRequests.length;

  await when("I pan and zoom the map", async () => {
    await dragMap(page, -180, -60);
    await page.getByRole("button", { name: "Zoom in" }).click();
  });

  await then("Search this area stays hidden and no new search fires", async () => {
    await expect(page.getByRole("button", { name: "Search this area" })).toBeHidden();
    expect(searchRequests.length).toBe(baselineCount);
  });

  await when("I visit a URL with bbox directly", async () => {
    await page.goto("/search?q=bakery&type=maps&bbox=3.74,51.05,3.76,51.065");
  });

  await then("the page explains area search is not configured and offers Clear area", async () => {
    await expect(page.getByText("Area search isn't configured")).toBeVisible();
    await page.getByRole("button", { name: "Clear area" }).first().click();
    await expect(page).not.toHaveURL(/bbox=/);
    await expect(page.getByRole("link", { name: "Mayana Bakery" })).toBeVisible();
  });
});

test("maps area search keeps Leaflet mounted, prevents stale bounds, supports Back/Forward, empty area, retry, clear, fresh query, and invalid bounds", async ({
  page,
  stack,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const searchRequests: string[] = [];
  page.on("request", (req) => {
    if (req.url().includes("/api/search")) searchRequests.push(req.url());
  });

  await given("a self-hosted Nominatim provider pointing at the loopback stub", async () => {
    await page.goto("/");
    await addNominatim(page, stack.stub);
    await page.goto("/search?q=bakery&type=maps");
    await expect(page.getByRole("link", { name: "Mayana Bakery" })).toBeVisible();
    await expect(page.locator(".leaflet-tile-loaded").first()).toBeVisible();
  });

  const map = page.getByRole("region", { name: "Map of results" });
  const afterLoad = searchRequests.length;

  await when(
    "I select an off-center marker, nudge slightly, resize, and fit all places",
    async () => {
      await map.getByRole("button", { name: "Show Mayana Bakery in list" }).click();
      await expect(page.getByRole("link", { name: "Mayana Bakery" })).toBeFocused();
      await dragMap(page, 6, 4);
      await page.setViewportSize({ width: 1280, height: 860 });
      await page.waitForTimeout(150);
      await map.getByRole("button", { name: "Show all places" }).click();
    },
  );

  await then("Search this area stays hidden and no extra search runs", async () => {
    await expect(map.getByRole("button", { name: "Search this area" })).toBeHidden();
    expect(searchRequests.length).toBe(afterLoad);
  });

  await when("I pan away and then select a place from the list", async () => {
    await dragMap(page, -240, 80);
    await expect(map.getByRole("button", { name: "Search this area" })).toBeVisible();
    await page.getByRole("button", { name: "Show Mayana Bakery on map" }).click();
  });

  await then("the stale moved state clears so clicking cannot search the old area", async () => {
    await expect(map.getByRole("button", { name: "Search this area" })).toBeHidden();
    expect(searchRequests.length).toBe(afterLoad);
  });

  await when(
    "I zoom out and click Search this area while preserving unrelated Maps params",
    async () => {
      await page.goto("/search?q=bakery&type=maps&openAt=2026-11-22T10:00");
      await expect(page.getByRole("link", { name: "Norman bakery" })).toBeVisible();
      await expect(page.locator(".leaflet-tile-loaded").first()).toBeVisible();
      // Tag the live Leaflet container so we can prove it is never remounted.
      await map.locator(".leaflet-container").evaluate((el) => {
        el.setAttribute("data-ze-instance", "original");
      });
      const beforeClick = searchRequests.length;
      for (let i = 0; i < 4; i++) {
        await map.getByRole("button", { name: "Zoom out" }).click();
        await page.waitForTimeout(300);
      }
      await dragMap(page, -140, 80);
      await expect(map.getByRole("button", { name: "Search this area" })).toBeVisible();
      expect(searchRequests.length).toBe(beforeClick);
      const tilePaneBefore = await map
        .locator(".leaflet-map-pane")
        .evaluate((el) => el.style.transform);
      await map.getByRole("button", { name: "Search this area" }).click();
      await expect(page).toHaveURL(/bbox=/);
      await expect(page).toHaveURL(/openAt=2026-11-22T10%3A00/);
      await expect(page.getByRole("link", { name: "Dampoort Boulangerie" })).toBeVisible();
      expect(searchRequests.length).toBe(beforeClick + 1);
      const tilePaneAfter = await map
        .locator(".leaflet-map-pane")
        .evaluate((el) => el.style.transform);
      expect(tilePaneAfter).toBe(tilePaneBefore);
      await expect(map.locator(".leaflet-container")).toHaveAttribute(
        "data-ze-instance",
        "original",
      );
    },
  );

  await then("Back/Forward restores both areas cleanly", async () => {
    await expect(page.getByRole("button", { name: "Clear area" })).toBeVisible();
    await page.goBack();
    await expect(page).not.toHaveURL(/bbox=/);
    await expect(page).toHaveURL(/openAt=2026-11-22T10(?:%3A|:)00/);
    await expect(page.getByRole("link", { name: "Dampoort Boulangerie" })).toHaveCount(0);
    await page.goForward();
    await expect(page).toHaveURL(/bbox=/);
    await expect(page).toHaveURL(/openAt=2026-11-22T10(?:%3A|:)00/);
    await expect(page.getByRole("link", { name: "Dampoort Boulangerie" })).toBeVisible();
  });

  await when("I open a fresh Maps query in another city from the search box", async () => {
    // Intercept uncached "paris cafe" with a pin far outside Ghent.
    await page.route("**/api/search?*q=paris*", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          query: "paris cafe",
          hidden: 0,
          tookMs: 5,
          answers: [],
          suggestions: [],
          corrections: [],
          degraded: [],
          results: [
            {
              id: "paris-1",
              kind: "place",
              title: "Cafe de Flore",
              url: "https://openstreetmap.org/node/999001",
              host: "openstreetmap.org",
              displayUrl: "https://openstreetmap.org/node/999001",
              snippet: "",
              sources: [{ provider: "nominatim" }],
              place: { lat: 48.854, lon: 2.3325, category: "cafe", address: "Paris, France" },
            },
          ],
        }),
      });
    });
    const box = page.getByRole("combobox", { name: "Search" });
    await box.fill("paris cafe");
    await box.press("Enter");
    await expect(page.getByRole("link", { name: "Cafe de Flore" })).toBeVisible();
    await page.unroute("**/api/search?*q=paris*");
  });

  await then("the map re-fits to the new city pin instead of staying on Ghent", async () => {
    const pin = map.getByRole("button", { name: "Show Cafe de Flore in list" });
    await expect(pin).toBeVisible();
    const mapBox = (await map.boundingBox())!;
    const pinBox = (await pin.boundingBox())!;
    expect(pinBox.x).toBeGreaterThanOrEqual(mapBox.x);
    expect(pinBox.x).toBeLessThanOrEqual(mapBox.x + mapBox.width);
    expect(pinBox.y).toBeGreaterThanOrEqual(mapBox.y);
    expect(pinBox.y).toBeLessThanOrEqual(mapBox.y + mapBox.height);
  });

  await when(
    "I open an empty area outside Ghent and Clear area without cached unbounded results",
    async () => {
      await page.goto("/search?q=freshbakery&type=maps&bbox=4.30,50.80,4.40,50.90");
      await expect(page.getByText(/No places found in this area/)).toBeVisible();
      await expect(map).toBeVisible();
      await map.locator(".leaflet-container").evaluate((el) => {
        el.setAttribute("data-ze-instance", "empty-clear-kept");
      });
      await page.getByRole("button", { name: "Clear area" }).first().click();
    },
  );

  await then("unbounded results load in place and frame properly", async () => {
    await expect(page).not.toHaveURL(/bbox=/);
    await expect(page.getByRole("link", { name: "Mayana Bakery" })).toBeVisible();
    await expect(map.locator(".leaflet-container")).toHaveAttribute(
      "data-ze-instance",
      "empty-clear-kept",
    );
    const pin = map.getByRole("button", { name: "Show Mayana Bakery in list" });
    const mapBox = (await map.boundingBox())!;
    const pinBox = (await pin.boundingBox())!;
    expect(pinBox.x).toBeGreaterThanOrEqual(mapBox.x);
    expect(pinBox.x).toBeLessThanOrEqual(mapBox.x + mapBox.width);
    expect(pinBox.y).toBeGreaterThanOrEqual(mapBox.y);
    expect(pinBox.y).toBeLessThanOrEqual(mapBox.y + mapBox.height);
  });

  await when("an area search fails transiently and I click Try again", async () => {
    let fail = true;
    await page.route("**/api/search?*bbox=*", async (route) => {
      if (fail) {
        await route.fulfill({
          status: 502,
          contentType: "application/json",
          body: JSON.stringify({ code: "upstream_unavailable", error: "area failed" }),
        });
        return;
      }
      await route.continue();
    });
    await page.goto("/search?q=bakery&type=maps&bbox=3.74,51.05,3.76,51.065");
    await expect(page.getByText("area failed")).toBeVisible();
    await expect(map).toBeVisible();
    await map.locator(".leaflet-container").evaluate((el) => {
      el.setAttribute("data-ze-instance", "retry-kept");
    });
    fail = false;
    await page.getByRole("button", { name: "Try again" }).click();
  });

  await then("retrying recovers in place without remounting the map", async () => {
    await expect(page.getByRole("link", { name: "Dampoort Boulangerie" })).toBeVisible();
    await page.unroute("**/api/search?*bbox=*");
    await expect(map.locator(".leaflet-container")).toHaveAttribute(
      "data-ze-instance",
      "retry-kept",
    );
  });

  for (const [label, url] of [
    ["dateline", "/search?q=bakery&type=maps&bbox=170,10,-170,20"],
    ["empty", "/search?q=bakery&type=maps&bbox="],
    [
      "duplicate",
      "/search?q=bakery&type=maps&bbox=3.71,51.04,3.73,51.05&bbox=3.74,51.05,3.76,51.065",
    ],
  ] as const) {
    await when(`I visit a URL with ${label} bounds`, async () => {
      await page.goto(url);
    });
    await then(`an invalid area error renders for ${label} bounds`, async () => {
      await expect(page.getByText("This map area isn't valid")).toBeVisible();
      await expect(
        page.getByRole("main").getByRole("button", { name: "Clear area" }),
      ).toBeVisible();
    });
  }
});
