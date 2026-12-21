import type { Page } from "@playwright/test";
import { expect, given, test, then, when } from "./fixtures.ts";

// zz-fresh makes the stub's first result a new fresh.example/<n> link on every
// request, so the second alert check finds exactly one new link.
const query = "zz-fresh rust";
const searchURL = "/search?q=zz-fresh+rust";

const alertsRequests = (page: Page) => {
  const seen: string[] = [];
  page.on("request", (req) => {
    const path = new URL(req.url()).pathname;
    if (path.startsWith("/api/alerts")) seen.push(`${req.method()} ${path}`);
  });
  return seen;
};

test("people who never watch a search make no alerts requests", async ({ page }) => {
  const seen = alertsRequests(page);
  await given("the home page and a results page", async () => {
    await page.goto("/");
    await expect(page.getByRole("link", { name: "Alerts", exact: true })).toBeVisible();
    await page.goto(searchURL);
    await expect(page.getByRole("button", { name: "Watch", exact: true })).toBeVisible();
  });
  await then("nothing asked the server about alerts", async () => {
    expect(seen).toEqual([]);
  });
});

test("I opt in to watching a search, read the new link it finds, then pause and delete it", async ({
  page,
}) => {
  const seen = alertsRequests(page);
  const dialog = page.getByRole("dialog", { name: "Watch this search?" });
  const watchRow = page.getByRole("listitem").filter({ hasText: query });

  await given("Web results for a search", async () => {
    await page.goto(searchURL);
    await expect(page.getByRole("button", { name: "Watch", exact: true })).toBeVisible();
  });
  await when("I open Watch and cancel", async () => {
    await page.getByRole("button", { name: "Watch", exact: true }).click();
    await expect(dialog).toBeVisible();
    await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
  });
  await then("no watch was created", async () => {
    await expect(dialog).toHaveCount(0);
    expect(seen.filter((r) => r.startsWith("POST"))).toEqual([]);
  });
  await when("I open Watch again", async () => {
    await page.getByRole("button", { name: "Watch", exact: true }).click();
  });
  await then("it shows the exact query, schedule, providers and costs before I agree", async () => {
    await expect(dialog.getByTestId("watch-query")).toHaveText(query);
    await expect(dialog).toContainText("Once a day");
    await expect(dialog).toContainText("no email or notifications");
    await expect(dialog).toContainText("SearXNG");
    await expect(dialog).toContainText("no paid providers are used");
    await expect(dialog).toContainText("The server stores no other searches you run");
  });
  await when("I confirm and open Alerts", async () => {
    await dialog.getByRole("button", { name: "Watch daily", exact: true }).click();
    const done = page.getByRole("dialog", { name: "Watching this search" });
    await expect(done).toBeVisible();
    await done.getByRole("link", { name: "Open Alerts", exact: true }).click();
  });
  await then("the first check records a baseline without filing anything", async () => {
    await expect(page.getByRole("heading", { name: "Alerts", level: 1 })).toBeVisible();
    await expect(watchRow.getByTestId("watch-status")).toHaveText(/^Checked .* · next check /);
    await expect(page.getByText(/No new links yet/)).toBeVisible();
  });
  await when("I check it again", async () => {
    await page.getByRole("button", { name: `Check “${query}” now` }).click();
  });
  await then("the one new link shows up unread in the inbox", async () => {
    const link = page.getByRole("link", { name: /^Unread: / });
    await expect(link).toHaveCount(1);
    await expect(link).toHaveAttribute("href", /^https:\/\/fresh\.example\/\d+$/);
    await expect(page.getByTestId("unread-count")).toHaveText("(1 unread)");
    await expect(page.getByText(`From “${query}”`)).toBeVisible();
  });
  await when("I go home", async () => {
    await page.goto("/");
  });
  await then("the header shows the unread count", async () => {
    await expect(page.getByRole("link", { name: "Alerts, 1 unread", exact: true })).toBeVisible();
  });
  await when("I open Alerts and mark the link read", async () => {
    await page.getByRole("link", { name: "Alerts, 1 unread", exact: true }).click();
    await page.getByRole("button", { name: /^Mark “.*” read$/ }).click();
  });
  await then("nothing is unread", async () => {
    await expect(page.getByTestId("unread-count")).toHaveText("");
    await expect(page.getByRole("link", { name: /^Unread: / })).toHaveCount(0);
  });
  await when("I pause the watch", async () => {
    await page.getByRole("button", { name: `Pause “${query}”` }).click();
  });
  await then("it says it's paused and offers Resume instead of Check now", async () => {
    await expect(watchRow.getByTestId("watch-status")).toContainText("Paused");
    await expect(page.getByRole("button", { name: `Resume “${query}”` })).toBeVisible();
    await expect(page.getByRole("button", { name: `Check “${query}” now` })).toHaveCount(0);
  });
  await when("I delete it", async () => {
    await page.getByRole("button", { name: `Delete “${query}”` }).click();
  });
  await then("the watch and its links are gone", async () => {
    await expect(
      page.getByText("You're not watching any searches.", { exact: false }),
    ).toBeVisible();
    await expect(page.getByText(/Nothing here yet/)).toBeVisible();
  });
});
