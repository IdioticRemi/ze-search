import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import type { Page } from "@playwright/test";
import { expect, given, test, then, when } from "./fixtures.ts";

const block = (page: Page) => page.getByRole("region", { name: "From your library" });
const docsRs = (page: Page) => page.getByRole("link", { name: "axum - Rust - Docs.rs" });

/** Saves an item with private words in its title, note and tag. */
async function seed(page: Page) {
  const created = await page.request.post("/api/saved", {
    data: {
      kind: "web",
      url: "https://blog.example/extractors",
      title: "Axum extractors privtitle",
      sources: [{ provider: "searxng" }],
    },
  });
  expect(created.ok()).toBe(true);
  const { id } = (await created.json()) as { id: number };
  const edited = await page.request.patch(`/api/saved/${id}`, {
    data: {
      title: "Axum extractors privtitle",
      notes: "privnote: order matters",
      tags: ["privtag"],
    },
  });
  expect(edited.ok()).toBe(true);
}

/** Loads the library into the page's cache, then searches without a reload. */
async function searchWithLibrary(page: Page, q: string) {
  await page.goto("/saved");
  await expect(page.getByRole("article").first()).toBeVisible();
  await page.getByRole("link", { name: "ze-search", exact: false }).first().click();
  await search(page, q);
}
async function search(page: Page, q: string) {
  const box = page.getByRole("combobox", { name: "Search" });
  await box.fill(q);
  await box.press("Enter");
  await expect(docsRs(page)).toBeVisible();
}

test("a saved item with a note shows above matching web results and never reaches a provider", async ({
  page,
}) => {
  const upstream: string[] = [];
  const recorder = createServer((req, res) => {
    let body = "";
    req.on("data", (b: Buffer) => (body += b.toString()));
    req.on("end", () => {
      upstream.push(`${req.url} ${JSON.stringify(req.headers)} ${body}`);
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(req.url?.startsWith("/search") ? '{"query":"","results":[]}' : "{}");
    });
  });
  await new Promise<void>((done) => recorder.listen(0, "127.0.0.1", done));
  try {
    await given("a saved item and a provider that records what it is sent", async () => {
      const { port } = recorder.address() as AddressInfo;
      const added = await page.request.post("/api/providers", {
        data: {
          type: "searxng",
          name: "Recorder",
          enabled: true,
          config: { url: `http://127.0.0.1:${port}` },
        },
      });
      expect(added.ok()).toBe(true);
      await seed(page);
    });
    const sent: string[] = [];
    page.on("request", (r) => {
      if (!new URL(r.url()).pathname.startsWith("/api/saved"))
        sent.push(`${r.url()} ${r.postData() ?? ""}`);
    });

    await when("I search for words in it", () =>
      searchWithLibrary(page, "axum extractors tutorial"),
    );
    await then("no block shows, because one word isn't in the item", () =>
      expect(block(page)).toHaveCount(0),
    );
    await when("I search for only its words", () => search(page, "the axum extractors"));
    await then("it shows above the web results with its host and note", async () => {
      await expect(block(page)).toContainText("Axum extractors privtitle");
      await expect(block(page)).toContainText("blog.example");
      await expect(block(page)).toContainText("privnote: order matters");
      const card = (await block(page).boundingBox())!;
      expect(card.y + card.height).toBeLessThanOrEqual((await docsRs(page).boundingBox())!.y);
    });
    await then("j steps through it before the web results", async () => {
      await page.locator("body").click({ position: { x: 2, y: 400 } });
      await page.keyboard.press("j");
      await expect(block(page).getByRole("link", { name: /privtitle/ })).toBeFocused();
      await page.keyboard.press("j");
      await expect(page.locator("[data-result] [data-result-link]").first()).toBeFocused();
    });
    await then("an unrelated search, a bang, a lens and page two leave it out", async () => {
      await search(page, "tokio");
      await expect(block(page)).toHaveCount(0);
      await search(page, "axum !extractors");
      await expect(block(page)).toHaveCount(0);

      const lens = await page.request.post("/api/lenses", {
        data: { name: "Docs", domains: ["docs.rs"] },
      });
      expect(lens.ok()).toBe(true);
      await searchWithLibrary(page, "axum");
      await expect(block(page)).toBeVisible();
      await page.getByRole("link", { name: "Next" }).click();
      await expect(page).toHaveURL(/page=/);
      await expect(page.getByRole("link", { name: "Previous" })).toBeVisible();
      await expect(block(page)).toHaveCount(0);
      await page.goBack();
      await expect(block(page)).toBeVisible();
      await page.getByRole("combobox", { name: "Lens", exact: true }).click();
      await page.getByRole("option", { name: "Docs", exact: true }).click();
      await expect(page).toHaveURL(/lens=/);
      await expect(docsRs(page)).toBeVisible();
      await expect(block(page)).toHaveCount(0);
      await page.goBack();
    });
    await then("All matches opens the library on the same words", async () => {
      await block(page).getByRole("link", { name: "All matches" }).click();
      await expect(page).toHaveURL(/\/saved\?q=axum$/);
      await expect(page.getByRole("article", { name: /privtitle/ })).toBeVisible();
    });
    await then("nothing saved was sent to a provider or in a search request", () => {
      expect(upstream.some((r) => r.startsWith("/search?") && r.includes("extractors"))).toBe(true);
      expect(upstream.join("\n")).not.toMatch(/priv(title|note|tag)|blog\.example/);
      expect(sent.join("\n")).not.toMatch(/priv(title|note|tag)|blog\.example/);
      return Promise.resolve();
    });
  } finally {
    recorder.close();
  }
});

test("a library that loads late doesn't move results, and the switch removes the block", async ({
  page,
}) => {
  await given("a saved item and a slow library", async () => {
    await seed(page);
  });
  let release!: () => void;
  const held = new Promise<void>((done) => (release = done));
  await page.route("**/api/saved", async (route) => {
    await held;
    await route.fallback();
  });
  await when("results render before the library", async () => {
    await page.goto("/search?q=axum");
    await expect(docsRs(page)).toBeVisible();
  });
  await then("results stay where they are when it arrives", async () => {
    const before = await docsRs(page).boundingBox();
    const loaded = page.waitForResponse((r) => new URL(r.url()).pathname === "/api/saved");
    release();
    await (await loaded).finished();
    await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => setTimeout(r, 50))));
    expect(await docsRs(page).boundingBox()).toEqual(before);
    await expect(block(page)).toHaveCount(0);
  });
  await then("the next search shows it", async () => {
    await search(page, "extractors");
    await expect(block(page)).toBeVisible();
  });
  await when("I turn it off in Settings", async () => {
    await page.goto("/settings");
    await page.getByRole("switch", { name: "Show saved items in results" }).click();
  });
  await then("the block is gone", async () => {
    await searchWithLibrary(page, "axum extractors");
    await expect(block(page)).toHaveCount(0);
  });
});

test.describe("phone", () => {
  test.use({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 844 } });

  test("the block fits a phone and its rows are easy to tap", async ({ page }) => {
    await given("a saved item with a long title and note", async () => {
      await seed(page);
      const { items } = (await (await page.request.get("/api/saved")).json()) as {
        items: { id: number }[];
      };
      const edited = await page.request.patch(`/api/saved/${items[0].id}`, {
        data: { title: `Axum ${"extractors ".repeat(20)}`, notes: "Read this first. ".repeat(30) },
      });
      expect(edited.ok()).toBe(true);
    });
    await when("I search for it", () => searchWithLibrary(page, "axum"));
    await then("nothing overflows and each target is at least 44px tall", async () => {
      await expect(block(page)).toBeVisible();
      const card = (await block(page).boundingBox())!;
      expect(card.x).toBeGreaterThanOrEqual(0);
      expect(card.x + card.width).toBeLessThanOrEqual(390);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
      for (const target of [
        block(page).getByRole("listitem"),
        block(page).getByRole("link", { name: "All matches" }),
      ])
        expect((await target.boundingBox())!.height).toBeGreaterThanOrEqual(44);
    });
  });
});
