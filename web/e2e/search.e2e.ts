import { expect, given, test, then, when } from "./fixtures.ts";

test("searching from home shows results and Back returns home", async ({ page }) => {
  await given("the home page", async () => {
    await page.goto("/");
  });
  await when("I type a query and press Enter", async () => {
    await page.getByRole("combobox", { name: "Search" }).fill("rust axum");
    await page.keyboard.press("Enter");
  });
  await then("I see the provider's results with the query in the address bar", async () => {
    await expect(page).toHaveURL(/\/search\?q=rust\+axum/);
    await expect(page.getByRole("link", { name: "axum - Rust - Docs.rs" })).toBeVisible();
    await expect(page.getByRole("link", { name: "tokio-rs/axum" })).toBeVisible();
  });
  await when("I go Back", async () => {
    await page.goBack();
  });
  await then("I am on the home page again", async () => {
    await expect(page).toHaveURL(/\/$/);
  });
});
