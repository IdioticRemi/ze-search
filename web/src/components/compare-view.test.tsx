// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from "@tanstack/react-router";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vite-plus/test";
import type { CompareResponse, CompareSourcesResponse } from "../gen/api";
import { CompareView } from "./compare-view";

let root: Root;
let container: HTMLDivElement;

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
});

afterEach(() => {
  act(() => root.unmount());
  container.remove();
  vi.unstubAllGlobals();
});

async function flush() {
  for (let i = 0; i < 6; i++) {
    await act(async () => {
      await Promise.resolve();
      await new Promise<void>((r) => setTimeout(r, 0));
    });
  }
}

async function renderCompare(props?: Partial<Parameters<typeof CompareView>[0]>) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const rootRoute = createRootRoute({ component: Outlet });
  const searchRoute = createRoute({
    getParentRoute: () => rootRoute,
    path: "/search",
    component: () => <CompareView q="rust axum" favicons={false} newTab={false} {...props} />,
  });
  const router = createRouter({
    routeTree: rootRoute.addChildren([searchRoute]),
    history: createMemoryHistory({ initialEntries: ["/search?q=rust+axum&compare=1"] }),
  });
  await act(async () => {
    root.render(
      <QueryClientProvider client={qc}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );
  });
  await flush();
}

function requestURL(input: RequestInfo | URL): string {
  if (typeof input === "string") return input;
  if (input instanceof URL) return input.toString();
  return input.url;
}

function bodyString(init?: RequestInit): string {
  return typeof init?.body === "string" ? init.body : "{}";
}

function checkboxFor(labelText: string): HTMLInputElement {
  const labels = [...container.querySelectorAll("label")];
  const hit = labels.find((l) => l.textContent?.includes(labelText));
  const box = hit?.querySelector<HTMLInputElement>('input[type="checkbox"]');
  if (!box) throw new Error(`checkbox not found for ${labelText}`);
  return box;
}

function buttonByText(label: string, withinEl: ParentNode = container): HTMLButtonElement {
  const buttons = [...withinEl.querySelectorAll("button")];
  const hit = buttons.find((b) => b.textContent?.trim() === label);
  if (!hit) throw new Error(`button not found: ${label}`);
  return hit;
}

function tabByText(label: string): HTMLButtonElement {
  const tabs = [...container.querySelectorAll<HTMLButtonElement>('[role="tab"]')];
  const hit = tabs.find((t) => t.textContent?.includes(label));
  if (!hit) throw new Error(`tab not found: ${label}`);
  return hit;
}

const THREE_SOURCES: CompareSourcesResponse = {
  sources: [
    {
      id: "s1",
      type: "searxng",
      label: "SearXNG Main",
      useMode: "always",
      metered: false,
      cacheable: true,
      defaultSelected: true,
    },
    {
      id: "s2",
      type: "marginalia",
      label: "Marginalia",
      useMode: "always",
      metered: false,
      cacheable: true,
      defaultSelected: true,
    },
    {
      id: "s3",
      type: "brave",
      label: "Brave Search",
      useMode: "fallback",
      metered: true,
      cacheable: false,
      defaultSelected: false,
    },
  ],
};

describe("CompareView", () => {
  it("explains when fewer than two Web sources are available", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async () =>
          new Response(JSON.stringify({ sources: [THREE_SOURCES.sources[0]] }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
      ),
    );
    await renderCompare();
    expect(container.textContent).toContain("At least two enabled Web sources are needed");
    expect(container.querySelector('a[href^="/search"]')?.textContent).toContain("Back to results");
  });

  it("defaults fallback and metered sources off, runs only opted-in sources, and retries single failed column", async () => {
    const bodies: Array<{ q: string; sourceIds: string[] }> = [];
    const response: CompareResponse = {
      query: "rust axum",
      tookMs: 120,
      summary: {
        totalUniqueUrls: 3,
        sharedUrls: 1,
        allSourcesShared: 0,
        succeeded: 2,
        failed: 1,
        empty: 0,
        queriedCount: 3,
      },
      sources: [
        {
          sourceId: "s1",
          type: "searxng",
          label: "SearXNG Main",
          useMode: "always",
          metered: false,
          cacheable: true,
          state: "ok",
          tookMs: 50,
          overlapCount: 1,
          uniqueCount: 1,
          results: [
            {
              result: {
                id: "k1",
                kind: "web",
                title: "Shared Axum Docs",
                url: "https://docs.rs/axum",
                host: "docs.rs",
                displayUrl: "docs.rs › axum",
                snippet: "Axum web framework",
                sources: [{ provider: "searxng" }],
                effect: "pin",
              },
              rank: 1,
              providerRank: 3,
              overlapKey: "k1",
              overlap: "shared",
              matchedSourceIds: ["s1", "s2"],
              otherRanks: { s2: 2 },
            },
            {
              result: {
                id: "k2",
                kind: "web",
                title: "Only SearXNG",
                url: "https://only-sx.example",
                host: "only-sx.example",
                displayUrl: "only-sx.example",
                snippet: "Exclusive to SearXNG",
                sources: [{ provider: "searxng" }],
              },
              rank: 2,
              providerRank: 2,
              overlapKey: "k2",
              overlap: "unique",
              matchedSourceIds: ["s1"],
            },
          ],
        },
        {
          sourceId: "s2",
          type: "marginalia",
          label: "Marginalia",
          useMode: "always",
          metered: false,
          cacheable: true,
          state: "ok",
          tookMs: 80,
          overlapCount: 1,
          uniqueCount: 1,
          results: [
            {
              result: {
                id: "k3",
                kind: "web",
                title: "Only Marginalia",
                url: "https://only-mg.example",
                host: "only-mg.example",
                displayUrl: "only-mg.example",
                snippet: "Indie web post",
                sources: [{ provider: "marginalia" }],
              },
              rank: 1,
              providerRank: 1,
              overlapKey: "k3",
              overlap: "unique",
              matchedSourceIds: ["s2"],
            },
            {
              result: {
                id: "k1",
                kind: "web",
                title: "Shared Axum Docs",
                url: "https://docs.rs/axum",
                host: "docs.rs",
                displayUrl: "docs.rs › axum",
                snippet: "Axum docs mirror",
                sources: [{ provider: "marginalia" }],
              },
              rank: 2,
              providerRank: 2,
              overlapKey: "k1",
              overlap: "shared",
              matchedSourceIds: ["s1", "s2"],
              otherRanks: { s1: 1 },
            },
          ],
        },
        {
          sourceId: "s3",
          type: "brave",
          label: "Brave Search",
          useMode: "fallback",
          metered: true,
          cacheable: false,
          state: "rate_limited",
          message: "rate limited",
          retryAfterS: 30,
          tookMs: 10,
          overlapCount: 0,
          uniqueCount: 0,
          results: [],
        },
      ],
    };

    const retryResponse: CompareResponse = {
      query: "rust axum",
      tookMs: 60,
      summary: {
        totalUniqueUrls: 1,
        sharedUrls: 0,
        allSourcesShared: 0,
        succeeded: 1,
        failed: 0,
        empty: 0,
        queriedCount: 1,
      },
      sources: [
        {
          sourceId: "s3",
          type: "brave",
          label: "Brave Search",
          useMode: "fallback",
          metered: true,
          cacheable: false,
          state: "ok",
          tookMs: 60,
          overlapCount: 0,
          uniqueCount: 1,
          results: [
            {
              result: {
                id: "k1",
                kind: "web",
                title: "Shared Axum Docs",
                url: "https://docs.rs/axum",
                host: "docs.rs",
                displayUrl: "docs.rs › axum",
                snippet: "From Brave",
                sources: [{ provider: "brave" }],
              },
              rank: 1,
              providerRank: 1,
              overlapKey: "k1",
              overlap: "unique",
              matchedSourceIds: ["s3"],
            },
          ],
        },
      ],
    };

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = requestURL(input);
        if (url === "/api/compare/sources") {
          return new Response(JSON.stringify(THREE_SOURCES), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          });
        }
        if (url === "/api/compare") {
          const parsed = JSON.parse(bodyString(init)) as { q: string; sourceIds: string[] };
          bodies.push(parsed);
          const payload = parsed.sourceIds.length === 1 ? retryResponse : response;
          return new Response(JSON.stringify(payload), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          });
        }
        return new Response("{}", { status: 404 });
      }),
    );

    await renderCompare();

    expect(checkboxFor("SearXNG Main").checked).toBe(true);
    expect(checkboxFor("Marginalia").checked).toBe(true);
    const braveBox = checkboxFor("Brave Search");
    expect(braveBox.checked).toBe(false);

    // Explicitly opt in Brave (fallback + metered).
    await act(async () => {
      braveBox.click();
    });
    expect(container.textContent).toContain("Includes 1 metered source");
    expect(container.textContent).toContain("Includes 1 fallback source");

    await act(async () => {
      buttonByText("Run comparison").click();
    });
    await flush();

    expect(bodies).toHaveLength(1);
    expect(bodies[0]).toMatchObject({
      q: "rust axum",
      sourceIds: ["s1", "s2", "s3"],
      optInSourceIds: ["s3"],
    });

    expect(container.textContent).toContain("3 unique URLs");
    expect(container.textContent).toContain("was #3");
    expect(container.textContent).toContain("Also #2 in Marginalia");
    expect(container.textContent).toContain("Rate limited — try again in 30 s");

    // Filter to Shared only hides unique items.
    await act(async () => {
      buttonByText("Shared").click();
    });
    expect(container.textContent).not.toContain("Only SearXNG");
    await act(async () => {
      buttonByText("All").click();
    });

    // Retry ONLY the failed Brave column; overlap recomputes to 3/3 shared!
    await act(async () => {
      buttonByText("Retry Brave Search").click();
    });
    await flush();

    expect(bodies).toHaveLength(2);
    expect(bodies[1]).toMatchObject({ sourceIds: ["s3"], optInSourceIds: ["s3"] });
    expect(container.textContent).toContain("1 in all");

    // Mobile tab switcher switches tabs cleanly without losing state.
    await act(async () => {
      tabByText("Marginalia").click();
    });
    expect(container.querySelector('[role="tabpanel"]')?.textContent).toContain("Only Marginalia");
  });

  it("recovers cleanly when retrying and re-running overlap", async () => {
    type Deferred = {
      sourceIds: string[];
      signal?: AbortSignal;
      resolve: (res: Response) => void;
      reject: (err: unknown) => void;
    };
    const pending: Deferred[] = [];
    const makeOk = (sourceId: string, label: string, state: "ok" | "error"): CompareResponse => ({
      query: "rust axum",
      tookMs: 25,
      summary: {
        totalUniqueUrls: state === "ok" ? 1 : 0,
        sharedUrls: 0,
        allSourcesShared: 0,
        succeeded: state === "ok" ? 1 : 0,
        failed: state === "error" ? 1 : 0,
        empty: 0,
        queriedCount: 1,
      },
      sources: [
        {
          sourceId,
          type: sourceId === "s1" ? "searxng" : "marginalia",
          label,
          useMode: "always",
          metered: false,
          cacheable: true,
          state,
          message: state === "error" ? "unavailable" : undefined,
          tookMs: 25,
          overlapCount: 0,
          uniqueCount: state === "ok" ? 1 : 0,
          results:
            state === "ok"
              ? [
                  {
                    result: {
                      id: "k1",
                      kind: "web",
                      title: `${label} result`,
                      url: "https://ok.example",
                      host: "ok.example",
                      displayUrl: "ok.example",
                      snippet: "ok",
                      sources: [{ provider: "searxng" }],
                    },
                    rank: 1,
                    providerRank: 1,
                    overlapKey: "k1",
                    overlap: "unique",
                    matchedSourceIds: [sourceId],
                  },
                ]
              : [],
        },
      ],
    });
    const initial: CompareResponse = {
      query: "rust axum",
      tookMs: 30,
      summary: {
        totalUniqueUrls: 1,
        sharedUrls: 0,
        allSourcesShared: 0,
        succeeded: 1,
        failed: 1,
        empty: 0,
        queriedCount: 2,
      },
      sources: [
        makeOk("s1", "SearXNG Main", "ok").sources[0],
        makeOk("s2", "Marginalia", "error").sources[0],
      ],
    };

    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        const url = requestURL(input);
        if (url === "/api/compare/sources") {
          return Promise.resolve(
            new Response(
              JSON.stringify({ sources: [THREE_SOURCES.sources[0], THREE_SOURCES.sources[1]] }),
              { status: 200, headers: { "Content-Type": "application/json" } },
            ),
          );
        }
        const parsed = JSON.parse(bodyString(init)) as { sourceIds: string[] };
        return new Promise<Response>((resolve, reject) => {
          const signal = init?.signal ?? undefined;
          pending.push({ sourceIds: parsed.sourceIds, signal, resolve, reject });
          signal?.addEventListener(
            "abort",
            () => reject(new DOMException("Aborted", "AbortError")),
            { once: true },
          );
        });
      }),
    );

    await renderCompare();
    await act(async () => {
      buttonByText("Run comparison").click();
    });
    expect(pending).toHaveLength(1);
    await act(async () => {
      pending[0].resolve(
        new Response(JSON.stringify(initial), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        }),
      );
    });
    await flush();

    // 1. Start a retry on s2, then interrupt it with Re-run comparison.
    await act(async () => {
      buttonByText("Retry Marginalia").click();
    });
    expect(pending).toHaveLength(2);
    expect(buttonByText("Retrying…").disabled).toBe(true);

    await act(async () => {
      buttonByText("Sources (2)").click();
    });
    await act(async () => {
      buttonByText("Re-run comparison").click();
    });
    expect(pending).toHaveLength(3);
    expect(pending[1].signal?.aborted).toBe(true);
    await flush();
    // Retry button must no longer be stuck in "Retrying…".
    expect(buttonByText("Retry Marginalia").disabled).toBe(false);

    // 2. While that re-run is still in flight, click Retry Marginalia to interrupt it.
    await act(async () => {
      buttonByText("Retry Marginalia").click();
    });
    expect(pending).toHaveLength(4);
    expect(pending[2].signal?.aborted).toBe(true);
    await flush();
    // Re-run button must no longer be stuck in "Comparing…".
    expect(buttonByText("Re-run comparison").disabled).toBe(false);

    // 3. Finish the retry cleanly and verify state recovers completely.
    await act(async () => {
      pending[3].resolve(
        new Response(JSON.stringify(makeOk("s2", "Marginalia", "ok")), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        }),
      );
    });
    await flush();
    expect(container.textContent).toContain("Marginalia result");
    expect(container.textContent).toContain("1 shared");
    expect(buttonByText("Re-run comparison").disabled).toBe(false);
  });
});
