// @vitest-environment jsdom
import { afterEach, expect, test, vi } from "vite-plus/test";
import { aiAnswerURL, fetchSearch } from "./api";

afterEach(() => {
  delete window.__zeBoot;
  vi.unstubAllGlobals();
});

test.each(["3", "4", undefined])("boot request matches lens %s exactly", async (lens) => {
  const fetch = vi.fn(async () => Response.json({ query: "network" }));
  vi.stubGlobal("fetch", fetch);
  window.__zeBoot = {
    search: "?q=cats&lens=3",
    res: Promise.resolve(Response.json({ query: "boot" })),
  };
  const response = await fetchSearch({ q: "cats", lens });
  expect(response.query).toBe(lens === "3" ? "boot" : "network");
  expect(fetch).toHaveBeenCalledTimes(lens === "3" ? 0 : 1);
  expect(window.__zeBoot).toBeUndefined();
});

test("AI requests include the lens", () => {
  expect(
    new URL(aiAnswerURL({ q: "cats", lens: "3" }), "http://localhost").searchParams.get("lens"),
  ).toBe("3");
});
