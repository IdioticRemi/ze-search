import type { BrowserContext, Page } from "@playwright/test";
import { expect, given, test, then, when, type Stack } from "./fixtures.ts";

test.use({ stackOptions: { auth: "key", setup: false } });

const searchBox = (page: Page) => page.getByRole("combobox", { name: "Search" });
const docsRs = (page: Page) => page.getByRole("link", { name: "axum - Rust - Docs.rs" });
const signInGate = (page: Page) => page.getByRole("heading", { name: "Private search profiles" });

async function search(page: Page, q: string) {
  await searchBox(page).fill(q);
  await searchBox(page).press("Enter");
}

/** Redeems the owner claim link printed on first start; returns the account key. */
async function claimOwner(page: Page, stack: Stack) {
  await page.goto(stack.links.claim!);
  await page.getByRole("button", { name: "Claim profile" }).click();
  await expect(page.getByRole("heading", { name: "Your personal profile is ready" })).toBeVisible();
  return page.getByLabel("Permanent account key").inputValue();
}

/** Has the operator invite a second person, who accepts in their own browser. */
async function inviteSecondProfile(newContext: () => Promise<BrowserContext>, stack: Stack) {
  const out = await stack.cli("accounts", "invite");
  const link = /https?:\/\/\S+\/invite#t=\S+/.exec(out)?.[0];
  expect(link, "invite link in CLI output").toBeTruthy();
  const context = await newContext();
  const page = await context.newPage();
  await page.goto(link!);
  await expect(page.getByRole("heading", { name: "Create your private profile" })).toBeVisible();
  await page.getByRole("button", { name: "Create private profile" }).click();
  await expect(page.getByRole("heading", { name: "Your private profile is ready" })).toBeVisible();
  const key = await page.getByLabel("Permanent account key").inputValue();
  return { context, page, key };
}

async function signIn(page: Page, key: string) {
  await page.getByLabel("Account key").fill(key);
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
}

test("the owner claims their profile once, and the key signs in on another device", async ({
  page,
  newContext,
  stack,
}) => {
  let key = "";
  await given("the one-time claim link from the server logs", async () => {
    await page.goto(stack.links.claim!);
    await expect(page.getByRole("heading", { name: "Claim your personal profile" })).toBeVisible();
    expect(page.url(), "the token leaves the address bar").not.toContain("#t=");
  });
  await when("I claim the profile", async () => {
    await page.getByRole("button", { name: "Claim profile" }).click();
  });
  await then("my account key is shown once", async () => {
    await expect(page.getByText("Save your account key now.")).toBeVisible();
    key = await page.getByLabel("Permanent account key").inputValue();
    expect(key).toHaveLength(43);
  });
  await then("I can start searching", async () => {
    await page.getByRole("link", { name: "Start searching" }).click();
    await search(page, "rust axum");
    await expect(docsRs(page)).toBeVisible();
  });
  await then("the claim link no longer works", async () => {
    await page.goto(stack.links.claim!);
    await expect(page.getByRole("heading", { name: "Link unavailable" })).toBeVisible();
  });

  const other = await newContext();
  const visitor = await other.newPage();
  await when("a signed-out visitor opens a search link", async () => {
    await visitor.goto(`${stack.url}/search?q=rust+axum`);
  });
  await then("they see the sign-in gate and no results", async () => {
    await expect(signInGate(visitor)).toBeVisible();
    await expect(visitor.getByText("Sign in to continue to your search.")).toBeVisible();
    await expect(docsRs(visitor)).toHaveCount(0);
  });
  await when("they sign in with my key", async () => {
    await signIn(visitor, key);
  });
  await then("the search they opened runs", async () => {
    await expect(docsRs(visitor)).toBeVisible();
  });
  await other.close();
});

test("a link on another website can't start a search as me, however it spells the address", async ({
  page,
  stack,
}) => {
  const searches = async () =>
    ((await (await fetch(`${stack.stub}/stub/requests`)).json()) as Record<string, number>)[
      "/search"
    ] ?? 0;
  const paths = ["/search", "/search/", "/Search"];
  // Another loopback name is another site to the browser.
  const other = new URL(stack.url);
  other.hostname = other.hostname === "localhost" ? "127.0.0.1" : "localhost";
  other.pathname = "/other-site";
  await given("I'm signed in, and another website links to searches here", async () => {
    await claimOwner(page, stack);
    // The shared guard fetches pages itself, without the Sec-Fetch-Site header a
    // browser sends. Nothing here redirects off this stack, so let them through.
    await page.route(`${stack.url}/**`, (route) => route.continue());
    await page.route(other.href, (route) =>
      route.fulfill({
        contentType: "text/html",
        body: paths.map((p) => `<a href="${stack.url}${p}?q=rust+axum">${p}</a><br>`).join(""),
      }),
    );
  });
  for (const path of paths) {
    await when(`I follow its link to ${path}`, async () => {
      await page.goto(other.href);
      await page.getByRole("link", { name: path, exact: true }).click();
    });
    await then("I land on the home page and nothing is searched", async () => {
      await expect(searchBox(page)).toBeVisible();
      await expect(page).toHaveURL(`${stack.url}/`);
      await expect(searchBox(page)).toHaveValue("");
      expect(await searches()).toBe(0);
    });
  }
  await when("I open one of those addresses myself", async () => {
    await page.goto("/search/?q=rust+axum");
  });
  await then("it searches", async () => {
    await expect(docsRs(page)).toBeVisible();
    expect(await searches()).toBeGreaterThan(0);
  });
});

test("a site rule made by one profile is invisible to another profile", async ({
  page,
  newContext,
  stack,
}) => {
  await given("the owner and an invited second profile", async () => {
    await claimOwner(page, stack);
  });
  const b = await inviteSecondProfile(newContext, stack);

  await when("the owner blocks docs.rs in Settings", async () => {
    await page.goto("/settings#domains");
    const rules = page.getByRole("region", { name: "Site rules" });
    await rules.getByLabel("Site domain").fill("docs.rs");
    await rules.getByLabel("Site domain").press("Enter");
    await expect(rules.getByRole("button", { name: "Remove rule for docs.rs" })).toBeVisible();
  });
  await then("the owner's results leave out docs.rs", async () => {
    await page.goto("/");
    await search(page, "rust axum");
    await expect(page.getByRole("link", { name: "tokio-rs/axum" })).toBeVisible();
    await expect(docsRs(page)).toHaveCount(0);
  });
  await then("the second profile has no site rules and still sees docs.rs", async () => {
    await b.page.goto(`${stack.url}/settings#domains`);
    await expect(b.page.getByText("No site rules yet.", { exact: false })).toBeVisible();
    await b.page.goto(stack.url);
    await search(b.page, "rust axum");
    await expect(docsRs(b.page)).toBeVisible();
  });
  await b.context.close();
});

test("switching to another profile in a second tab stops the first tab's search, even via Back", async ({
  page,
  newContext,
  context,
  stack,
}) => {
  await given("the owner searching in the first tab", async () => {
    await claimOwner(page, stack);
    await page.goto("/");
    await search(page, "rust axum");
    await expect(docsRs(page)).toBeVisible();
  });
  const b = await inviteSecondProfile(newContext, stack);
  await b.context.close();

  const tab2 = await context.newPage();
  await when("a second tab signs in as the other profile", async () => {
    await tab2.goto(`/access#k=${b.key}`);
    await expect(tab2.getByRole("heading", { name: "Switch active profile?" })).toBeVisible();
    expect(tab2.url(), "the key leaves the address bar").not.toContain("#k=");
    await tab2.getByRole("button", { name: "Switch profile" }).click();
    await expect(searchBox(tab2)).toBeVisible();
  });
  await then("the first tab drops the owner's search", async () => {
    await page.bringToFront();
    await expect(page.getByRole("heading", { name: "Session changed" })).toBeVisible();
    await expect(docsRs(page)).toHaveCount(0);
  });
  await when("I go home and then Back to the owner's search", async () => {
    await page.getByRole("link", { name: "Back to home" }).click();
    await expect(searchBox(page)).toBeVisible();
    await page.goBack();
  });
  await then("the owner's query is not run as the other profile", async () => {
    await expect(page).toHaveURL(/\/search\?q=rust\+axum/);
    await expect(page.getByRole("heading", { name: "Session changed" })).toBeVisible();
    await expect(docsRs(page)).toHaveCount(0);
  });
});

test("a saved item shown in one profile's results never appears for another profile", async ({
  page,
  newContext,
  context,
  stack,
}) => {
  const block = page.getByRole("region", { name: "From your library" });
  await given("the owner's results show their annotated item", async () => {
    await claimOwner(page, stack);
    await page.goto("/");
    await search(page, "rust axum");
    await Promise.all([
      page.waitForResponse(
        (r) => r.url().endsWith("/api/saved") && r.request().method() === "POST",
      ),
      page.getByRole("button", { name: "Save axum - Rust - Docs.rs", exact: true }).click(),
    ]);
    await page.getByRole("link", { name: "Saved", exact: true }).click();
    await page.getByRole("button", { name: "Edit axum - Rust - Docs.rs" }).click();
    await page.getByRole("textbox", { name: "Notes" }).fill("Owner's private note");
    await page.getByRole("button", { name: "Save", exact: true }).click();
    // The open editor also contains the note, so wait until it has been saved.
    await expect(page.getByRole("textbox", { name: "Notes" })).toHaveCount(0);
    await expect(page.getByText("Owner's private note")).toBeVisible();
    await page.goBack();
    await expect(block).toContainText("Owner's private note");
  });
  const b = await inviteSecondProfile(newContext, stack);
  await b.context.close();
  await when("a second tab switches profile and this one, never reloaded, searches", async () => {
    const tab2 = await context.newPage();
    await tab2.goto(`/access#k=${b.key}`);
    await tab2.getByRole("button", { name: "Switch profile" }).click();
    await expect(searchBox(tab2)).toBeVisible();
    await page.bringToFront();
    await page.getByRole("link", { name: "Back to home" }).click();
    await search(page, "rust axum");
    await expect(docsRs(page)).toBeVisible();
    await search(page, "axum");
    await expect(page.getByRole("heading", { name: 'Search results for "axum"' })).toBeAttached();
    // Hidden while the previous results are still on screen.
    await expect(page.getByRole("button", { name: "Watch", exact: true })).toBeVisible();
  });
  await then("the owner's item isn't there", async () => {
    await expect(block).toHaveCount(0);
    await expect(page.getByText("Owner's private note")).toHaveCount(0);
  });
});

test("installation management has its own key and refuses a profile key", async ({
  page,
  newContext,
  stack,
}) => {
  let profileKey = "";
  await given("an owner profile key", async () => {
    const other = await newContext();
    profileKey = await claimOwner(await other.newPage(), stack);
    await other.close();
  });
  await when("I try the profile key at /manage", async () => {
    await page.goto("/manage");
    await page.getByLabel("Installation management key").fill(profileKey);
    await page.getByRole("button", { name: "Sign in to management" }).click();
  });
  await then("it is refused", async () => {
    await expect(page.getByRole("alert")).toBeVisible();
    await expect(page.getByRole("region", { name: "Providers" })).toHaveCount(0);
  });
  await when("I sign in with the key taken from the server CLI", async () => {
    const out = await stack.cli("management", "take-key");
    const key = out.trim().split(/\r?\n/).at(-1)!;
    await page.getByLabel("Installation management key").fill(key);
    await page.getByRole("button", { name: "Sign in to management" }).click();
  });
  await then("I can manage shared providers", async () => {
    await expect(page.getByRole("heading", { name: "Installation management" })).toBeVisible();
    await expect(page.getByRole("region", { name: "Providers" })).toBeVisible();
  });
  await then("the management session does not sign in a search profile", async () => {
    await page.goto("/");
    await expect(signInGate(page)).toBeVisible();
  });
});

test("replacing the account key shows the new key once and the old key stops working", async ({
  page,
  stack,
}) => {
  let oldKey = "";
  let newKey = "";
  await given("the owner signed in", async () => {
    oldKey = await claimOwner(page, stack);
  });
  await when("I replace my key in Settings", async () => {
    await page.goto("/settings#account");
    await page.getByRole("button", { name: "Replace key" }).click();
    await page.getByRole("button", { name: "Confirm key replacement" }).click();
  });
  await then("the new key is shown and differs from the old one", async () => {
    await expect(page.getByRole("heading", { name: "Account key replaced" })).toBeVisible();
    newKey = await page.getByLabel("Permanent account key").inputValue();
    expect(newKey).toHaveLength(43);
    expect(newKey).not.toBe(oldKey);
  });
  await when("I continue and try the old key", async () => {
    await page.getByRole("button", { name: "Sign in with new key" }).click();
    await expect(signInGate(page)).toBeVisible();
    await signIn(page, oldKey);
  });
  await then("the old key is refused", async () => {
    await expect(page.getByRole("alert")).toBeVisible();
    await expect(signInGate(page)).toBeVisible();
  });
  await then("the new key signs in", async () => {
    await signIn(page, newKey);
    await expect(searchBox(page)).toBeVisible();
    await expect(page.getByLabel("Permanent account key")).toHaveCount(0);
  });
});
