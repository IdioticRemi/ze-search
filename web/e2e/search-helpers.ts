import type { Page } from "@playwright/test";

/**
 * Catches where a bang search would send the browser. The server answers a bang
 * with a redirect, and Playwright follows redirects inside the network stack
 * without re-running the context-wide `external` guard, so the redirect would
 * reach the real site. Fetch it without following, record the Location, and
 * answer with an empty page instead.
 */
export async function captureBangRedirects(page: Page): Promise<string[]> {
  const targets: string[] = [];
  await page.route(
    (url) => url.pathname === "/search" && /(^|&)q=(%21|!)/.test(url.search.slice(1)),
    async (route) => {
      if (route.request().resourceType() !== "document") return route.fallback();
      const res = await route.fetch({ maxRedirects: 0 });
      const to = res.headers()["location"];
      if (to) targets.push(to);
      return route.fulfill({ status: 200, contentType: "text/html", body: "<title>bang</title>" });
    },
  );
  return targets;
}
