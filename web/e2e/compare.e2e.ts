import { createServer, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { expect, given, test, then, when } from "./fixtures.ts";

function startSecondSearxngStub(): Promise<{
  url: string;
  calls: () => number;
  close: () => Promise<void>;
}> {
  let count = 0;
  const srv: Server = createServer((req, res) => {
    if (req.url?.startsWith("/config")) {
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end("{}");
      return;
    }
    count++;
    res.writeHead(200, { "Content-Type": "application/json" });
    res.end(
      JSON.stringify({
        query: "",
        number_of_results: 2,
        results: [
          {
            title: "Unique Second Source Guide",
            url: "https://unique-second.example/axum",
            content: "Only returned by the second local SearXNG instance.",
            engines: ["stub-b"],
          },
          {
            title: "axum Docs (Tracking Variant)",
            url: "https://docs.rs/axum/latest/axum/?utm_source=compare-test",
            content: "Same normalized URL as the primary stub result.",
            engines: ["stub-b"],
          },
        ],
        answers: [],
        corrections: [],
        infoboxes: [],
        suggestions: [],
        unresponsive_engines: [],
      }),
    );
  });
  return new Promise((resolve) => {
    srv.listen(0, "127.0.0.1", () => {
      const addr = srv.address() as AddressInfo;
      resolve({
        url: `http://127.0.0.1:${addr.port}`,
        calls: () => count,
        close: () => new Promise<void>((done) => srv.close(() => done())),
      });
    });
  });
}

test("compare web sources explicitly, view overlap, and return to normal search", async ({
  page,
}) => {
  const second = await startSecondSearxngStub();
  try {
    await given("only one Web provider is configured, Compare is hidden", async () => {
      await page.goto("/search?q=rust+axum");
      await expect(page.getByRole("link", { name: "axum - Rust - Docs.rs" })).toBeVisible();
      await expect(page.getByRole("link", { name: "Compare", exact: true })).toHaveCount(0);
    });

    await when("a second SearXNG instance (same type) is added", async () => {
      const res = await page.request.post("/api/providers", {
        data: {
          type: "searxng",
          name: "Second SearXNG",
          enabled: true,
          useMode: "fallback",
          config: { url: second.url },
        },
      });
      expect(res.ok()).toBe(true);
    });

    await when("the user opens Compare from Web results", async () => {
      await page.goto("/search?q=rust+axum");
      const compareLink = page.getByRole("link", { name: "Compare", exact: true });
      await expect(compareLink).toBeVisible();
      await compareLink.click();
      await expect(page).toHaveURL(/compare=1/);
    });

    await then("fallback instance is unchecked until opted in and no call runs yet", async () => {
      const secondBox = page.getByRole("checkbox", { name: /Second SearXNG/i });
      await expect(secondBox).toBeVisible();
      await expect(secondBox).not.toBeChecked();
      expect(second.calls()).toBe(0);

      await secondBox.check();
      await expect(page.getByText(/Includes 1 fallback source/)).toBeVisible();
      await page.getByRole("button", { name: "Run comparison" }).click();
    });

    await then(
      "side-by-side columns show overlap via URL normalization and unique results",
      async () => {
        await expect(page.getByText("1 shared").first()).toBeVisible();
        await expect(page.getByText("Also #1 in SearXNG").first()).toBeVisible();
        await expect(page.getByRole("link", { name: "Unique Second Source Guide" })).toBeVisible();
        await expect(
          page.getByRole("link", { name: "axum Docs (Tracking Variant)" }),
        ).toBeVisible();
        expect(second.calls()).toBe(1);
      },
    );

    await when("switching to mobile viewport and changing provider tab", async () => {
      await page.setViewportSize({ width: 390, height: 844 });
      const tabs = page.getByRole("tablist", { name: "Compared sources" });
      await expect(tabs).toBeVisible();
      await tabs.getByRole("tab", { name: /Second SearXNG/i }).click();
      await expect(
        page.getByRole("tabpanel").getByRole("link", { name: "Unique Second Source Guide" }),
      ).toBeVisible();
      // Switching tabs must never trigger a second upstream request.
      expect(second.calls()).toBe(1);
    });

    await then("exiting and browser Back return to ordinary merged Web search", async () => {
      await page.getByRole("link", { name: /Back to results/i }).click();
      await expect(page).not.toHaveURL(/compare=1/);
      await expect(page.getByRole("link", { name: "axum - Rust - Docs.rs" })).toBeVisible();

      await page.getByRole("link", { name: "Compare", exact: true }).click();
      await expect(page).toHaveURL(/compare=1/);
      await page.goBack();
      await expect(page).not.toHaveURL(/compare=1/);
      await expect(page.getByRole("link", { name: "axum - Rust - Docs.rs" })).toBeVisible();
    });
  } finally {
    await second.close();
  }
});

test("direct navigation and reload of compare URL never start merged search", async ({ page }) => {
  const second = await startSecondSearxngStub();
  try {
    const res = await page.request.post("/api/providers", {
      data: {
        type: "searxng",
        name: "Second SearXNG",
        enabled: true,
        useMode: "always",
        config: { url: second.url },
      },
    });
    expect(res.ok()).toBe(true);

    const searchRequests: string[] = [];
    page.on("request", (req) => {
      const u = new URL(req.url());
      if (u.pathname === "/api/search") {
        searchRequests.push(req.url());
      }
    });

    await given("direct navigation to a fresh uncached compare URL", async () => {
      await page.goto("/search?q=fresh-compare-no-boot-1&compare=1");
      await expect(page.getByRole("button", { name: "Run comparison" })).toBeVisible();
      expect(searchRequests).toEqual([]);
      expect(second.calls()).toBe(0);
    });

    await when("the compare page is reloaded", async () => {
      await page.reload();
      await expect(page.getByRole("button", { name: "Run comparison" })).toBeVisible();
      expect(searchRequests).toEqual([]);
      expect(second.calls()).toBe(0);
    });

    await when("the user navigates directly with explicit type=web&compare=1", async () => {
      await page.goto("/search?q=fresh-compare-no-boot-2&type=web&compare=1");
      await expect(page.getByRole("button", { name: "Run comparison" })).toBeVisible();
      expect(searchRequests).toEqual([]);
      expect(second.calls()).toBe(0);
    });

    await when("the user explicitly runs comparison", async () => {
      await page.getByRole("button", { name: "Run comparison" }).click();
      await expect(page.getByText(/unique URLs/)).toBeVisible();
      expect(searchRequests).toEqual([]);
      expect(second.calls()).toBe(1);
    });
  } finally {
    await second.close();
  }
});
