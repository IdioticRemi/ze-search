import type { Page } from "@playwright/test";
import { expect, given, test, then, when } from "./fixtures.ts";

const heading = (page: Page, name: string | RegExp) => page.getByRole("heading", { name });

async function search(page: Page, q: string) {
  const box = page.getByRole("combobox", { name: "Search" });
  await box.fill(q);
  await box.press("Enter");
}

test.describe("first-run setup without sign-in", () => {
  test.use({ stackOptions: { auth: "", setup: true } });

  test("the wizard adds a tested provider, resumes after a reload and finishes on a working search", async ({
    page,
    newContext,
    stack,
  }) => {
    await given("the one-time setup link from the server logs", async () => {
      await page.goto(stack.links.setup!);
    });
    await then(
      "the link is stripped from the address bar and the wizard asks about access",
      async () => {
        await expect(heading(page, "How will people reach ze-search?")).toBeVisible();
        expect(page.url()).not.toContain("#t=");
      },
    );
    await when("I choose no sign-in and continue", async () => {
      await page.getByRole("radio", { name: /No sign-in/ }).check();
      await page.getByRole("button", { name: "Continue" }).click();
    });
    await then("ze-search restarts and asks for a provider", async () => {
      await expect(heading(page, "Add a search provider")).toBeVisible({ timeout: 15_000 });
    });

    await when("I open the provider form", async () => {
      await page.getByRole("button", { name: "Add provider" }).click();
    });
    await then("it must be tested before the wizard moves on", async () => {
      await expect(page.getByRole("button", { name: "Skip for now" })).toBeDisabled();
      await expect(page.getByText("Test the connection before adding.")).toBeVisible();
    });
    await when("I point it at my SearXNG and test the connection", async () => {
      await page.getByLabel("Name").fill("Home SearXNG");
      await page.getByLabel("Instance URL").fill(stack.stub);
      await page.getByRole("button", { name: "Test connection" }).click();
    });
    await then("the test succeeds and I can add it", async () => {
      await expect(page.getByRole("status").filter({ hasText: /^Connected/ })).toBeVisible();
      await page.getByRole("button", { name: "Add provider" }).click();
      await expect(page.getByRole("switch", { name: "Enable Home SearXNG" })).toBeChecked();
    });
    await when("I continue to the tabs step and reload the page", async () => {
      await page.getByRole("button", { name: "Continue" }).click();
      await expect(heading(page, "Choose search tabs")).toBeVisible();
      await page.reload();
    });
    await then("the wizard resumes at the tabs step", async () => {
      await expect(heading(page, "Choose search tabs")).toBeVisible();
    });

    await when("someone opens the same setup link in another browser", async () => {
      const other = await newContext();
      const otherPage = await other.newPage();
      await otherPage.goto(stack.links.setup!);
      await expect(heading(otherPage, "This setup link was already used")).toBeVisible();
      await expect(otherPage.getByText("ze-search setup link")).toBeVisible();
      await other.close();
    });

    await when("I continue and skip AI answers", async () => {
      await page.getByRole("button", { name: "Continue" }).click();
      await expect(heading(page, "AI answers Optional")).toBeVisible();
      await expect(heading(page, /AI answers/)).toHaveCount(1);
      await page.getByRole("button", { name: "Skip" }).click();
    });
    await then("the summary lists my choices", async () => {
      await expect(heading(page, "You're all set")).toBeVisible();
      const summary = page.getByRole("definition");
      await expect(summary.filter({ hasText: "No sign-in" })).toBeVisible();
      await expect(summary.filter({ hasText: "Home SearXNG" })).toBeVisible();
      await expect(summary.filter({ hasText: "Off" })).toBeVisible();
    });
    await when("I finish and search", async () => {
      await page.getByRole("button", { name: "Finish and start searching" }).click();
      await expect(page).toHaveURL(/\/$/);
      await search(page, "rust axum");
    });
    await then("results come from the provider I added", async () => {
      await expect(page.getByRole("link", { name: "axum - Rust - Docs.rs" })).toBeVisible();
    });
  });

  test("skipping providers finishes setup with search explaining how to add one", async ({
    page,
    stack,
  }) => {
    await given("the wizard past the access step", async () => {
      await page.goto(stack.links.setup!);
      await page.getByRole("radio", { name: /No sign-in/ }).check();
      await page.getByRole("button", { name: "Continue" }).click();
      await expect(heading(page, "Add a search provider")).toBeVisible({ timeout: 15_000 });
    });
    await when("I skip every optional step", async () => {
      await page.getByRole("button", { name: "Skip for now" }).click();
      await page.getByRole("button", { name: "Continue" }).click();
      await page.getByRole("button", { name: "Skip" }).click();
    });
    await then("the summary warns that searches won't work yet", async () => {
      await expect(heading(page, "Setup is ready")).toBeVisible();
      await expect(
        page.getByText("None yet. Searches won't work until you add one."),
      ).toBeVisible();
    });
    await when("I finish and search", async () => {
      await page.getByRole("button", { name: "Finish setup" }).click();
      await expect(page).toHaveURL(/\/$/);
      await search(page, "rust axum");
    });
    await then("search says there are no providers and links to provider settings", async () => {
      await expect(page.getByRole("alert")).toContainText("No search providers yet");
      await page.getByRole("link", { name: "Add a provider" }).click();
      await expect(page).toHaveURL(/\/settings#providers$/);
      await expect(page.getByText("No providers yet. Add one to start searching.")).toBeVisible();
    });
  });
});

test.describe("providers in Settings", () => {
  const results = (page: Page) => page.getByRole("link", { name: "axum - Rust - Docs.rs" });
  const section = (page: Page) => page.getByRole("region", { name: "Providers" });
  const noProviders = (page: Page) =>
    page.getByRole("alert").filter({ hasText: "No search providers yet" });

  test("a provider can be renamed after a test, and disabling it stops search until it is re-enabled", async ({
    page,
    stack,
  }) => {
    await given("the provider seeded on first start, in Settings", async () => {
      await page.goto("/settings#providers");
      await section(page)
        .getByRole("button", { name: /^Edit / })
        .click();
    });
    await when("I rename it and test the connection", async () => {
      await section(page).getByLabel("Name").fill("Home SearXNG");
      await expect(section(page).getByLabel("Instance URL")).toHaveValue(stack.stub);
      await section(page).getByRole("button", { name: "Test connection" }).click();
      await expect(
        section(page)
          .getByRole("status")
          .filter({ hasText: /^Connected/ }),
      ).toBeVisible();
    });
    await then("saving shows the new name", async () => {
      await section(page).getByRole("button", { name: "Save", exact: true }).click();
      await expect(
        section(page).getByRole("switch", { name: "Enable Home SearXNG" }),
      ).toBeChecked();
    });
    await when("I disable it and confirm the warning", async () => {
      await section(page).getByRole("switch", { name: "Enable Home SearXNG" }).click();
      await expect(section(page).getByRole("alert")).toContainText("Disabling Home SearXNG");
      await section(page).getByRole("button", { name: "Disable anyway" }).click();
      await expect(
        section(page).getByRole("switch", { name: "Enable Home SearXNG" }),
      ).not.toBeChecked();
    });
    await then("search says there are no providers", async () => {
      await page.goto("/search?q=rust+axum");
      await expect(noProviders(page)).toBeVisible();
    });
    await when("I enable it again", async () => {
      await page.goto("/settings#providers");
      await section(page).getByRole("switch", { name: "Enable Home SearXNG" }).click();
      await expect(
        section(page).getByRole("switch", { name: "Enable Home SearXNG" }),
      ).toBeChecked();
    });
    await then("search returns results again", async () => {
      await page.goto("/search?q=rust+axum");
      await expect(results(page)).toBeVisible();
    });
  });

  test("deleting the only provider leaves search pointing to Settings, and adding one back restores results", async ({
    page,
    stack,
  }) => {
    await given("the seeded provider's editor in Settings", async () => {
      await page.goto("/settings#providers");
      await section(page)
        .getByRole("button", { name: /^Edit / })
        .click();
    });
    await when("I delete it and confirm", async () => {
      await section(page).getByRole("button", { name: "Delete", exact: true }).click();
      await section(page)
        .getByRole("button", { name: /^Delete (?!$)/ })
        .click();
    });
    await then("the list is empty", async () => {
      await expect(
        section(page).getByText("No providers yet. Add one to start searching."),
      ).toBeVisible();
    });
    await when("I search", async () => {
      await page.goto("/search?q=rust+axum");
    });
    await then("search links me to provider settings", async () => {
      await expect(noProviders(page)).toBeVisible();
      await page.getByRole("link", { name: "Add a provider" }).click();
      await expect(page).toHaveURL(/\/settings#providers$/);
    });
    await when("I add my SearXNG back", async () => {
      await section(page).getByRole("button", { name: "Add provider" }).click();
      await section(page).getByLabel("Instance URL").fill(stack.stub);
      await section(page).getByRole("button", { name: "Add provider" }).click();
      await expect(section(page).getByRole("switch", { name: /^Enable / })).toBeChecked();
    });
    await then("search returns results again", async () => {
      await page.goto("/search?q=rust+axum");
      await expect(results(page)).toBeVisible();
    });
  });
});

test.describe("first-run setup with private profiles", () => {
  test.use({ stackOptions: { auth: "", setup: true } });

  test("the owner key is shown once, Continue needs the saved confirmation, and finishing signs in", async ({
    page,
    newContext,
    stack,
  }) => {
    let key = "";
    await given("the setup link with private profiles chosen", async () => {
      await page.goto(stack.links.setup!);
      await expect(page.getByRole("radio", { name: /Private profiles/ })).toBeChecked();
      await page.getByRole("button", { name: "Continue" }).click();
    });
    await when("I create my profile", async () => {
      await expect(heading(page, "Create your profile")).toBeVisible({ timeout: 15_000 });
      await page.getByRole("button", { name: "Create profile" }).click();
    });
    await then("my account key is shown and Continue waits for my confirmation", async () => {
      await expect(heading(page, "Save your account key")).toBeVisible();
      key = await page.getByLabel("Permanent account key").inputValue();
      expect(key).toHaveLength(43);
      await expect(page.getByRole("button", { name: "Continue" })).toBeDisabled();
      // Setup isn't finished, so the usual way out would bounce off the setup gate.
      await expect(page.getByRole("link", { name: "Start searching" })).toHaveCount(0);
    });
    await when("I reload before confirming", async () => {
      await page.reload();
    });
    await then("the key is not shown again; I can confirm or replace it", async () => {
      await expect(page.getByText(/Your account key was already shown once/)).toBeVisible();
      await expect(page.getByLabel("Permanent account key")).toHaveCount(0);
      await expect(page.getByRole("button", { name: "Replace key" })).toBeVisible();
    });
    await when("I confirm I saved it", async () => {
      await page.getByRole("checkbox", { name: /I've saved my account key/ }).check();
      await page.getByRole("button", { name: "Continue" }).click();
    });
    await then("the wizard moves on to providers", async () => {
      await expect(heading(page, "Add a search provider")).toBeVisible();
    });
    await when("I go through the remaining steps and finish", async () => {
      await page.getByRole("button", { name: /^(Continue|Skip for now)$/ }).click();
      await expect(heading(page, "Choose search tabs")).toBeVisible();
      await page.getByRole("button", { name: "Continue" }).click();
      await page.getByRole("button", { name: "Skip" }).click();
      await expect(
        page.getByRole("definition").filter({ hasText: "Private profiles" }),
      ).toBeVisible();
      await page.getByRole("button", { name: /^Finish/ }).click();
    });
    await then("this browser is signed in to ze-search", async () => {
      await expect(page).toHaveURL(/\/$/);
      await expect(page.getByRole("combobox", { name: "Search" })).toBeVisible();
      await expect(heading(page, "Private search profiles")).toHaveCount(0);
    });
    await then("the key signs in on another device", async () => {
      const other = await newContext();
      const otherPage = await other.newPage();
      await otherPage.goto(stack.url);
      await otherPage.getByLabel("Account key").fill(key);
      await otherPage.getByRole("button", { name: "Sign in", exact: true }).click();
      await expect(otherPage.getByRole("combobox", { name: "Search" })).toBeVisible();
      await other.close();
    });
  });
});
