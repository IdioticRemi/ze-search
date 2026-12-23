import type { Page } from "@playwright/test";
import { expect, given, test, then, when } from "./fixtures.ts";

const row = (page: Page) => page.getByRole("navigation", { name: "Shortcuts" });
const editor = (page: Page) => page.getByRole("region", { name: "Home shortcuts" });
const names = (page: Page) =>
  editor(page)
    .getByRole("list", { name: "Shortcuts", exact: true })
    .getByRole("textbox")
    .evaluateAll((inputs) => inputs.map((i) => (i as HTMLInputElement).value));

async function pickKind(page: Page, kind: string) {
  await editor(page).getByText(kind, { exact: true }).first().click();
  await expect(editor(page).getByRole("radio", { name: kind })).toBeChecked();
}

async function addLink(page: Page, name: string, url: string) {
  await pickKind(page, "Link");
  await editor(page).getByLabel("Link name").fill(name);
  await editor(page).getByLabel("Link address").fill(url);
  await editor(page).getByRole("button", { name: "Add", exact: true }).click();
}

async function createLens(page: Page, name: string) {
  const res = await page.request.post("/api/lenses", {
    data: { name, domains: ["docs.rs"] },
    headers: { "Sec-Fetch-Site": "same-origin" },
  });
  expect(res.ok()).toBe(true);
  return ((await res.json()) as { id: number }).id;
}

const saved = (page: Page) =>
  expect(editor(page).getByText("Saved", { exact: true })).toBeVisible();

test("I choose, rename, reorder and use a bang, a lens and a link", async ({ page, stack }) => {
  await given("a lens and the default shortcuts", async () => {
    await createLens(page, "Rust docs");
    await page.goto("/");
    await expect(row(page).getByRole("button")).toHaveText([
      "Wikipedia!w",
      "YouTube!yt",
      "GitHub!gh",
      "Reddit!r",
    ]);
  });
  await when(
    "I open the editor from the home page and remove all but one by keyboard",
    async () => {
      await page.getByRole("link", { name: "Edit shortcuts" }).press("Enter");
      await expect(editor(page)).toBeInViewport();
      await expect(editor(page)).toBeFocused();
      await editor(page).getByRole("button", { name: "Remove YouTube" }).focus();
      for (const next of ["GitHub", "Reddit", "Wikipedia"]) {
        await page.keyboard.press("Enter");
        await expect(editor(page).getByRole("button", { name: `Remove ${next}` })).toBeFocused();
      }
    },
  );
  await when("I add a bang with symbols, a lens and a link", async () => {
    await editor(page).getByRole("searchbox", { name: "Find a bang" }).fill("!c++");
    await editor(page)
      .getByRole("button", { name: /\(!c\+\+\)$/ })
      .click();
    await pickKind(page, "Lens");
    await editor(page).getByRole("button", { name: "Add Rust docs" }).click();
    await addLink(page, "Media", `${stack.stub}/config`);
    await expect.poll(() => names(page)).toHaveLength(4);
    await expect(editor(page).getByLabel("Link name")).toHaveValue("");
  });
  await when("I rename the bang and move the link to the top by keyboard", async () => {
    const bang = editor(page).getByRole("textbox").nth(1);
    await bang.fill("C plus plus");
    await bang.press("Enter");
    await expect.poll(async () => (await names(page))[1]).toBe("C plus plus");
    await editor(page).getByRole("button", { name: "Move Media up" }).focus();
    await page.keyboard.press("Enter");
    await expect(editor(page).getByRole("button", { name: "Move Media up" })).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(editor(page).getByRole("button", { name: "Move Media up" })).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(editor(page).getByRole("button", { name: "Move Media down" })).toBeFocused();
    await expect(editor(page).getByText("Media moved to position 1 of 4")).toBeAttached();
    await saved(page);
  });
  await then("the home page shows my list after a reload without contacting the link", async () => {
    const contacted: string[] = [];
    page.on("request", (r) => {
      if (r.url().startsWith(stack.stub)) contacted.push(r.url());
    });
    await page.goto("/");
    await expect(row(page).locator("a, button")).toHaveText([
      /^Media/,
      "Wikipedia!w",
      "C plus plus!c++",
      "Rust docs",
    ]);
    expect(contacted).toEqual([]);
  });
  await then("the bang becomes a chip and the lens searches its sites", async () => {
    await row(page).getByRole("button", { name: "C plus plus" }).click();
    await expect(page.getByRole("button", { name: /Bang active/ })).toBeVisible();
    // Focus follows a frame after the chip.
    await expect(page.getByRole("combobox")).toBeFocused();
    await page.keyboard.type("axum");
    await row(page).getByRole("button", { name: "Rust docs" }).click();
    await expect(page.getByRole("button", { name: /Bang active/ })).toHaveCount(0);
    await expect(page.getByRole("combobox", { name: "Search in Rust docs" })).toBeFocused();
    await page.keyboard.type(" router");
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/q=axum\+router&lens=\d+/);
    await expect(page.getByRole("combobox", { name: "Lens" })).toHaveText("Rust docs");
  });
  await then("the link opens its page", async () => {
    await page.goto("/");
    await row(page).getByRole("link", { name: "Media" }).click();
    await expect(page).toHaveURL(`${stack.stub}/config`);
  });
});

test("an emptied list stays empty and a refused link explains why", async ({ page }) => {
  await given("one free place in the editor", async () => {
    await page.goto("/settings#shortcuts");
    for (const [i, name] of ["Google", "YouTube", "DuckDuckGo"].entries()) {
      await editor(page)
        .getByRole("button", { name: new RegExp(`^Add ${name} `) })
        .click();
      await expect.poll(() => names(page)).toHaveLength(5 + i);
    }
  });
  await when("I add a link with a password in it", () =>
    addLink(page, "Router", "http://admin:pw@192.168.1.1/"),
  );
  await then("it is refused and my typing is kept", async () => {
    await expect(editor(page).getByRole("alert")).toContainText("username and password");
    await expect(editor(page).getByLabel("Link name")).toHaveValue("Router");
    await expect(editor(page).getByRole("button", { name: "Add", exact: true })).toBeFocused();
    expect(await names(page)).toHaveLength(7);
  });
  await when("I remove every shortcut", async () => {
    const remove = editor(page).getByRole("button", { name: /^Remove / });
    for (let left = 6; left >= 0; left--) {
      await remove.first().click();
      await expect(remove).toHaveCount(left);
    }
    await expect(editor(page).getByText("No shortcuts.")).toBeVisible();
    await saved(page);
  });
  await then(
    "the home page has no row, and an unrelated setting doesn't bring it back",
    async () => {
      await page.getByRole("switch", { name: "Show site icons" }).click();
      await expect(page.locator("#search").getByText("Saved", { exact: true })).toBeVisible();
      await page.goto("/");
      await expect(page.getByRole("link", { name: "Edit shortcuts" })).toBeVisible();
      await expect(page.getByRole("combobox", { name: "Search" })).toBeFocused();
      await expect(row(page)).toHaveCount(0);
    },
  );
});

test("a shortcut to a deleted lens is hidden at home and marked in the editor", async ({
  page,
}) => {
  let id = 0;
  await given("a lens shortcut and a link to a public site", async () => {
    id = await createLens(page, "Rust docs");
    await page.goto("/settings#shortcuts");
    await addLink(page, "Docs", "https://docs.example.com/");
    await pickKind(page, "Lens");
    await editor(page).getByRole("button", { name: "Add Rust docs" }).click();
    await saved(page);
  });
  await when("the lens is deleted", async () => {
    const res = await page.request.delete(`/api/lenses/${id}`, {
      headers: { "Sec-Fetch-Site": "same-origin" },
    });
    expect(res.ok()).toBe(true);
  });
  await then(
    "the home page hides it, uses only cached icons, and the editor says why",
    async () => {
      const icon = page.waitForRequest((r) => r.url().includes("/fav/"));
      await page.goto("/");
      expect((await icon).url()).toContain("/fav/docs.example.com?cached=1");
      await expect(row(page).getByRole("link", { name: "Docs" })).toBeVisible();
      await expect(row(page).getByRole("button")).toHaveCount(4);
      await expect(row(page).getByText("Rust docs")).toHaveCount(0);
      await page.goto("/settings#shortcuts");
      await expect(editor(page).getByText("Unavailable: this lens was deleted")).toBeVisible();
    },
  );
});

test.describe("on a phone", () => {
  test.use({ hasTouch: true, viewport: { width: 320, height: 640 } });

  test("I can reorder by touch, and loading never moves the search box", async ({ page }) => {
    await given("the editor", () => page.goto("/settings#shortcuts").then(() => undefined));
    await when("I tap a move button", async () => {
      const up = editor(page).getByRole("button", { name: "Move Reddit up" });
      const box = await up.boundingBox();
      expect(Math.min(box!.width, box!.height)).toBeGreaterThanOrEqual(44);
      await up.tap();
      await expect.poll(() => names(page)).toEqual(["Wikipedia", "YouTube", "Reddit", "GitHub"]);
      await saved(page);
    });
    await then("the page fits and the search box keeps its place and focus", async () => {
      const width = () => page.evaluate(() => document.documentElement.scrollWidth);
      expect(await width()).toBeLessThanOrEqual(320);
      let release = () => {};
      const held = new Promise<void>((done) => (release = done));
      await page.route("**/api/prefs", async (route) => {
        await held;
        await route.continue();
      });
      await page.goto("/");
      const box = page.getByRole("combobox", { name: "Search" });
      const hint = page.getByRole("link", { name: "Edit shortcuts" });
      await expect(box).toBeFocused();
      await expect(row(page)).toHaveCount(0);
      const before = [await box.boundingBox(), await hint.boundingBox()];
      release();
      await expect(row(page).getByRole("button")).toHaveCount(4);
      expect([await box.boundingBox(), await hint.boundingBox()]).toEqual(before);
      await expect(box).toBeFocused();
      expect(await width()).toBeLessThanOrEqual(320);
    });
  });
});
