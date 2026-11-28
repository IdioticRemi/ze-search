// @vitest-environment jsdom
import { notifyManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import { aiConfigQuery } from "../lib/ai";
import { authSessionQuery } from "../lib/auth";
import {
  ApiError,
  checkPaywalls,
  createDomainRule,
  deleteDomainRule,
  fetchSearch,
  getAIConfig,
  getAIStatus,
  getAuthSession,
  getPrefs,
  getRates,
  putDomainTags,
  putPrefs,
} from "../lib/api";
import type { SearchLanguage } from "../lib/languages";
import type { SearchResponse } from "../gen/api";
import {
  imageSearchQuery,
  videoSearchQuery,
  lensesQuery,
  prefsQuery,
  searchQuery,
  DEFAULT_PREFS,
} from "../lib/queries";
import { VerticalTabs } from "../components/vertical-tabs";
import { SearchPage } from "./search";
import { setTabHidden } from "../lib/device";
import { verticalsQuery } from "../lib/available-verticals";

const mocks = vi.hoisted(() => ({
  params: {
    q: "A question?",
    ai: undefined as "1" | undefined,
  } as {
    q: string;
    ai?: "1";
    type?: "images" | "maps" | "news" | "videos";
    img?: string;
    ip?: string;
    time?: string;
    page?: string;
    lens?: string;
    lang?: SearchLanguage;
    omit?: string;
    openAt?: string;
  },
  navigate: vi.fn(),
  searchBoxFocus: vi.fn(),
  historyState: {} as {
    zeViewer?: boolean;
    zeVideoLimit?: { key: string; count: number };
    zeProfile?: string;
  },
}));
vi.mock("../router", () => ({ searchRoute: { useSearch: () => mocks.params } }));
vi.mock("../lib/instant", async (original) => ({
  ...(await original<typeof import("../lib/instant")>()),
  deviceContext: () => ({
    now: new Date("2026-11-17T12:00:00Z"),
    timeZone: "Europe/Brussels",
    locale: "en-US",
  }),
}));
vi.mock("@tanstack/react-router", () => ({
  useNavigate: () => mocks.navigate,
  useRouterState: ({ select }: { select: (s: unknown) => unknown }) =>
    select({ location: { state: mocks.historyState } }),
  Link: ({
    children,
    search,
    to = "/search",
    hash,
    ...props
  }: {
    children: React.ReactNode;
    search?: Record<string, string | undefined>;
    to?: string;
    hash?: string;
    "aria-current"?: "page";
  }) => (
    <a
      {...props}
      href={`${to}?${new URLSearchParams(Object.entries(search ?? {}).flatMap(([key, value]) => (value === undefined ? [] : [[key, value]]))).toString()}${hash ? `#${hash}` : ""}`}
    >
      {children}
    </a>
  ),
}));
vi.mock("../components/search-box", () => ({
  SearchBox: ({ ref }: { ref?: React.Ref<{ focus: () => void; insertBang: () => void }> }) => {
    if (ref && typeof ref === "object" && "current" in ref) {
      ref.current = { focus: mocks.searchBoxFocus, insertBang: () => {} };
    }
    return null;
  },
}));
vi.mock("../components/ai-answer", () => ({
  AIAnswer: ({ ready, evidence }: { ready: boolean; evidence: string }) => (
    <section aria-label="AI answer" data-ready={ready} data-evidence={evidence} />
  ),
}));
vi.mock("../lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../lib/api")>();
  return {
    ...actual,
    // Only reached by queries a test didn't seed: they fail like a down upstream.
    fetchSearch: vi.fn(() =>
      Promise.reject(new actual.ApiError(502, "upstream_unavailable", "down")),
    ),
    listDomainTags: vi.fn(() => Promise.resolve([])),
    listTagLists: vi.fn(() =>
      Promise.resolve([
        { id: "bpc-paywalls", name: "Bypass Paywalls Clean", shortName: "Bypass Paywalls" },
        { id: "wikipedia-rsp", name: "Wikipedia perennial sources", shortName: "Wikipedia" },
      ]),
    ),
    listLenses: vi.fn(() => Promise.resolve([])),
    putDomainTags: vi.fn(),
    listDomainRules: vi.fn(() => Promise.resolve([])),
    createDomainRule: vi.fn(),
    deleteDomainRule: vi.fn(() => Promise.resolve()),
    getAIConfig: vi.fn(() => new Promise(() => {})),
    getAIStatus: vi.fn(() => new Promise(() => {})),
    getAuthSession: vi.fn(() => Promise.resolve({ authMode: "none", authenticated: true })),
    getPrefs: vi.fn(() => new Promise(() => {})),
    putPrefs: vi.fn(),
    getVerticals: () => new Promise(() => {}),
    getRates: vi.fn(() => new Promise(() => {})),
    checkPaywalls: vi.fn(() => Promise.resolve({ restricted: [] })),
  };
});

let qc: QueryClient;
let root: Root;
let container: HTMLDivElement;
const config = {
  enabled: true,
  model: "test",
  baseUrl: "http://localhost/v1",
  maxTokens: 0,
  hasApiKey: false,
  encryptionAvailable: false,
  readPages: false,
};

beforeEach(() => {
  // jsdom has no modal dialogs.
  notifyManager.setScheduler(queueMicrotask);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  // jsdom has no modal dialogs.
  Object.assign(HTMLDialogElement.prototype, {
    showModal(this: HTMLDialogElement) {
      this.open = true;
    },
    close(this: HTMLDialogElement) {
      this.open = false;
    },
  });
  localStorage.clear();
  mocks.params = { q: "A question?", ai: undefined };
  mocks.navigate.mockClear();
  mocks.searchBoxFocus.mockClear();
  vi.mocked(fetchSearch).mockReset();
  vi.mocked(getAuthSession)
    .mockReset()
    .mockResolvedValue({ authMode: "none", authenticated: true });
  vi.mocked(getAIConfig)
    .mockReset()
    .mockImplementation(() => new Promise(() => {}));
  vi.mocked(getAIStatus)
    .mockReset()
    .mockImplementation(() => new Promise(() => {}));
  vi.mocked(getPrefs)
    .mockReset()
    .mockImplementation(() => new Promise(() => {}));
  vi.mocked(putPrefs).mockReset();
  vi.mocked(getRates)
    .mockReset()
    .mockReturnValue(new Promise(() => {}));
  vi.mocked(checkPaywalls).mockReset().mockResolvedValue({ restricted: [] });
  mocks.historyState = {};
  window.history.replaceState(null, "");
  qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  qc.setQueryData(authSessionQuery.queryKey, { authMode: "none", authenticated: true });
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: mocks.params.q,
    results: [],
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 0,
  });
  container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  qc.clear();
  container.remove();
  vi.unstubAllGlobals();
  notifyManager.setScheduler((callback) => setTimeout(callback, 0));
});
async function render() {
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <SearchPage />
      </QueryClientProvider>,
    ),
  );
}
function expectResults() {
  expect(container.textContent).toContain("No results for");
}
function expectNoPanel() {
  expect(container.querySelector('[aria-label="AI answer"]')).toBeNull();
}

test("news puts publisher and age above titles and keeps pagination", async () => {
  mocks.params = { q: "space?", type: "news" };
  qc.setQueryData(aiConfigQuery.queryKey, config);
  qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: "space?",
    results: [
      {
        id: "n1",
        kind: "web",
        title: "Dated story",
        url: "https://example.com/story",
        host: "example.com",
        displayUrl: "example.com/story",
        snippet: "",
        publisher: "The Outlet",
        published: new Date(Date.now() - 120000).toISOString(),
        sources: [],
      },
      {
        id: "n2",
        kind: "web",
        title: "Undated story",
        url: "https://other.com/story",
        host: "other.com",
        displayUrl: "other.com/story",
        snippet: "",
        sources: [{ provider: "brave" }],
      },
    ],
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 0,
    next: "next-page",
    infobox: { title: "Hidden infobox", content: "Must not appear" },
  });
  await render();
  const articles = container.querySelectorAll("article");
  expect(articles[0].textContent).toContain("The Outlet");
  expect(articles[0].textContent).toMatch(/2 min/);
  expect(articles[0].textContent).not.toContain("/story");
  expect(articles[1].textContent).toContain("other.com");
  expect(articles[1].textContent).not.toContain("unknown");
  expect(container.querySelector('a[rel="next"]')?.getAttribute("href")).toContain("type=news");
  expectNoPanel();
  expect(container.textContent).not.toContain("Ask AI");
  expect(container.textContent).not.toContain("Hidden infobox");
  expect(container.textContent).toContain("Results include Brave Search.");
});

test.each(["empty", "degraded"])(
  "news %s preserves filter links or offers retry",
  async (state) => {
    mocks.params = { q: "space", type: "news", time: "week" };
    qc.setQueryData(searchQuery(mocks.params).queryKey, {
      query: "space",
      results: [],
      answers: [],
      corrections: [],
      suggestions: [],
      hidden: 0,
      tookMs: 0,
      degraded:
        state === "degraded"
          ? [{ provider: "searxng", engine: "bing news", reason: "timeout" }]
          : [],
    });
    await render();
    if (state === "empty") {
      const link = (label: string) =>
        [...container.querySelectorAll("a")].find((a) => a.textContent === label)!;
      expect(link("Search any time").getAttribute("href")).toBe("/search?q=space&type=news");
      expect(link("Search Web").getAttribute("href")).toBe("/search?q=space&time=week");
    } else {
      expect(container.textContent).toContain("Sources didn't respond");
      expect(container.textContent).not.toContain("No results for");
      const retry = [...container.querySelectorAll("button")].find((b) =>
        b.textContent?.includes("Try again"),
      )!;
      await act(async () => retry.click());
      expect(fetchSearch).toHaveBeenCalledOnce();
      expect(fetchSearch).toHaveBeenCalledWith(mocks.params, expect.anything());
    }
  },
);

test("videos reveal twenty at a time and fetch only after exhausting the loaded page", async () => {
  mocks.params = { q: "space?", type: "videos" };
  qc.setQueryData(aiConfigQuery.queryKey, config);
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, openInNewTab: true });
  const result = (i: number) => ({
    id: `v${i}`,
    kind: "video" as const,
    title: `Video ${i}`,
    url: `https://youtube.com/watch?v=${i}`,
    host: "youtube.com",
    originalIndex: i,
    displayUrl: "youtube.com/watch",
    snippet: "Never show this snippet",
    sources: i === 25 ? [{ provider: "searxng", engines: ["youtube"] }, { provider: "brave" }] : [],
    effect: i === 0 ? "pin" : i === 45 ? "raise" : i === 46 ? "lower" : undefined,
    effectTag: i === 45 ? "trusted" : undefined,
    tags: i === 45 ? ["trusted"] : [],
    video:
      i === 46
        ? undefined
        : {
            thumbnail: i === 0 ? undefined : `/img?m=t&u=${i}&s=signed`,
            durationSec: 3723,
            author: i === 0 ? "YouTube.com" : "Channel",
            views: 123,
          },
  });
  const page = (start: number, count: number, next?: string): SearchResponse => ({
    query: "space?",
    results: Array.from({ length: count }, (_, i) => result(start + i)),
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 0,
    next,
  });
  qc.setQueryData(videoSearchQuery({ q: mocks.params.q }).queryKey, {
    pages: [page(0, 45, "next")],
    pageParams: [""],
  });
  await render();
  const more = () =>
    [...container.querySelectorAll("button")].find((b) => b.textContent === "Show more")!;
  expect(container.querySelectorAll("article")).toHaveLength(20);
  expect(container.querySelectorAll('img[src^="/img"]')).toHaveLength(19);
  const failingThumbnail = container.querySelector<HTMLImageElement>('img[src^="/img"]')!;
  await act(async () => failingThumbnail.dispatchEvent(new Event("error")));
  expect(failingThumbnail.isConnected).toBe(false);
  expect(container.querySelectorAll("article")).toHaveLength(20);
  expect(container.textContent).toContain("Video 0");
  expect(container.querySelector("[data-result]")?.textContent).toContain("Pinned");
  expect(
    container.querySelector("[data-result]")?.textContent?.match(/youtube\.com/gi),
  ).toHaveLength(1);
  expect(container.textContent).toContain("1:02:03");
  expect(container.textContent).not.toContain("Never show this snippet");
  expect(container.querySelector("iframe")).toBeNull();
  expect(container.querySelector("[data-result-link]")?.getAttribute("target")).toBe("_blank");
  expectNoPanel();
  expect(container.textContent).not.toContain("Ask AI");
  expect(container.textContent).not.toContain("Results include");
  await act(async () => more().click());
  expect(container.textContent).toContain("Results include Brave Search.");
  const merged = [...container.querySelectorAll("article")].find((a) =>
    a.textContent?.includes("Video 25"),
  )!;
  const sourcesBtn = [...merged.querySelectorAll("button")].find(
    (b) => b.textContent === "2 sources",
  )!;
  await act(async () => sourcesBtn.click());
  expect(merged.textContent).toContain("via SearXNG (youtube) · Brave Search");
  expect(container.querySelectorAll("article")).toHaveLength(40);
  expect(fetchSearch).not.toHaveBeenCalled();
  const navigation = mocks.navigate.mock.lastCall?.[0] as
    | { state: (previous: typeof mocks.historyState) => typeof mocks.historyState }
    | undefined;
  const savedHistory = navigation?.state({}) ?? {};
  mocks.params = { q: "space?", type: "news" };
  qc.setQueryData(searchQuery(mocks.params).queryKey, page(0, 0));
  await render();
  mocks.params = { q: "space?", type: "videos" };
  mocks.historyState = savedHistory;
  await render();
  expect(container.querySelectorAll("article")).toHaveLength(40);
  expect(fetchSearch).not.toHaveBeenCalled();
  await act(async () => more().click());
  expect(container.querySelectorAll("article")).toHaveLength(45);
  expect(fetchSearch).not.toHaveBeenCalled();
  let finishPage!: (page: SearchResponse) => void;
  vi.mocked(fetchSearch).mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        finishPage = resolve;
      }),
  );
  await act(async () => more().click());
  expect(fetchSearch).toHaveBeenCalledOnce();
  expect(fetchSearch).toHaveBeenLastCalledWith(
    { q: "space?", time: undefined, type: "videos", page: "next" },
    expect.anything(),
  );
  await openSiteMenu(0);
  const edit = document.querySelector<HTMLElement>('[role="menuitemradio"]')!;
  expect(edit.getAttribute("aria-disabled")).toBe("true");
  await act(async () => edit.click());
  expect(fetchSearch).toHaveBeenCalledOnce();
  await closeSiteMenu();
  await act(async () => finishPage(page(40, 35)));
  expect(container.querySelectorAll("article")).toHaveLength(65);
  expect(container.querySelectorAll("article")[45].textContent).toMatch(
    /Video 45.*Raised.*Trusted/,
  );
  expect(container.querySelectorAll("article")[46].textContent).toMatch(/Lowered.*Video 46/);
  expect(container.querySelectorAll("article")[46].querySelector("img[src^='/img']")).toBeNull();
  await openSiteMenu(45);
  expect(menuExplanation()).toBe("Raised by your Trusted tag");
  await closeSiteMenu();
  await act(async () => more().click());
  expect(container.querySelectorAll("article")).toHaveLength(75);
  expect(fetchSearch).toHaveBeenCalledOnce();
  expect(more()).toBeUndefined();
});

test.each(["empty", "degraded", "hidden", "later degraded", "later HTTP error"])(
  "videos handles %s without losing loaded rows or retry",
  async (state) => {
    mocks.params = { q: "space", type: "videos", time: "week" };
    const row = (id: string) => ({
      id,
      kind: "video" as const,
      title: id,
      url: `https://example.com/${id}`,
      host: "example.com",
      displayUrl: "example.com",
      snippet: "",
      sources: [],
      video: {},
    });
    const later = state.startsWith("later");
    const response: SearchResponse = {
      query: "space",
      results: later ? [row("first")] : [],
      answers: [],
      corrections: [],
      suggestions: [],
      hidden: state === "hidden" ? 2 : 0,
      tookMs: 0,
      degraded: state === "degraded" ? [{ provider: "searxng", reason: "timeout" }] : [],
      next: later ? "second-page" : undefined,
    };
    const options = videoSearchQuery(mocks.params);
    qc.setQueryData(options.queryKey, { pages: [response], pageParams: [""] });
    await render();
    const button = (label: string) =>
      [...container.querySelectorAll("button")].find((b) => b.textContent?.includes(label))!;
    if (later) {
      if (state === "later degraded")
        vi.mocked(fetchSearch).mockResolvedValueOnce({
          ...response,
          results: [],
          next: undefined,
          degraded: [{ provider: "searxng", reason: "timeout" }],
        });
      else vi.mocked(fetchSearch).mockRejectedValueOnce(new Error("upstream failed"));
      await act(async () => button("Show more").click());
      expect(container.querySelectorAll("article")).toHaveLength(1);
      expect(container.textContent).toContain("Couldn't load more videos.");
      expect(fetchSearch).toHaveBeenCalledOnce();
      expect(qc.getQueryData<{ pages: SearchResponse[] }>(options.queryKey)?.pages).toHaveLength(1);
      vi.mocked(fetchSearch).mockResolvedValueOnce({
        ...response,
        results: [row("second")],
        next: undefined,
      });
      await act(async () => button("Try again").click());
      expect(container.querySelectorAll("article")).toHaveLength(2);
      expect(fetchSearch).toHaveBeenCalledTimes(2);
      for (const [params] of vi.mocked(fetchSearch).mock.calls)
        expect(params).toEqual({ ...mocks.params, page: "second-page" });
    } else if (state === "empty") {
      expect(container.textContent).toContain("No videos found");
      expect(
        [...container.querySelectorAll("a")]
          .find((a) => a.textContent === "Search any time")
          ?.getAttribute("href"),
      ).toBe("/search?q=space&type=videos");
    } else if (state === "hidden") {
      expect(container.textContent).toContain("Results were hidden by your site rules.");
      expect(container.textContent).not.toContain("No videos found");
    } else {
      expect(container.textContent).toContain("Sources didn't respond");
      expect(button("Try again")).toBeDefined();
    }
  },
);

test("video menu edits the source page and restores order and marks on Undo and failed saves", async () => {
  mocks.params = { q: "space", type: "videos" };
  ruleResults();
  const fixture = qc.getQueryData<SearchResponse>(searchQuery(mocks.params).queryKey)!;
  const page = (start: number, end: number, next?: string) => ({
    ...fixture,
    next,
    results: fixture.results.slice(start, end).map((r, i) => ({
      ...r,
      kind: "video",
      video: {},
      originalIndex: i,
    })),
  });
  const first = page(0, 2, "second");
  const second = page(2, 5);
  const key = videoSearchQuery(mocks.params).queryKey;
  qc.setQueryData(key, { pages: [first, second], pageParams: ["", "second"] });
  let save!: (value: Awaited<ReturnType<typeof createDomainRule>>) => void;
  let fail!: (reason: Error) => void;
  vi.mocked(createDomainRule).mockImplementation(
    () =>
      new Promise((resolve, reject) => {
        save = resolve;
        fail = reject;
      }),
  );
  const titles = () =>
    [...container.querySelectorAll("[data-result-link]")].map((r) => r.textContent);
  const choose = (label: string) =>
    act(async () =>
      [...document.querySelectorAll<HTMLElement>('[role="menuitemradio"]')]
        .find((item) => item.textContent === label)!
        .click(),
    );
  const original = ["Result 0", "Result 1", "Result 2", "Result 3", "Result 4"];
  await render();
  await openSiteMenu(2);
  await choose("Lower");
  expect(titles()).toEqual(["Result 0", "Result 1", "Result 3", "Result 4", "Result 2"]);
  await openSiteMenu(4);
  expect(menuExplanation()).toBe("Lowered by your rule on site2.com");
  await closeSiteMenu();
  await act(async () => save({ id: 10, domain: "site2.com", action: "lower", createdAt: "" }));
  await act(async () =>
    [...container.querySelectorAll("button")].find((b) => b.textContent === "Undo")!.click(),
  );
  expect(titles()).toEqual(original);
  await openSiteMenu(2);
  expect(menuExplanation()).toBeUndefined();
  await choose("Block");
  expect(titles()).toEqual(original.filter((title) => title !== "Result 2"));
  expect(container.textContent).toContain("1 results hidden");
  await act(async () => fail(new Error("offline")));
  expect(titles()).toEqual(original);
  expect(container.textContent).not.toContain("results hidden");
  expect(container.textContent).toContain("Couldn't save the rule for site2.com");
  await openSiteMenu(2);
  expect(menuExplanation()).toBeUndefined();
});

test("leaving Videos aborts a pending provider page", async () => {
  mocks.params = { q: "space", type: "videos" };
  ruleResults();
  const page = qc.getQueryData<SearchResponse>(searchQuery(mocks.params).queryKey)!;
  const options = videoSearchQuery(mocks.params);
  qc.setQueryData(options.queryKey, { pages: [{ ...page, next: "second" }], pageParams: [""] });
  let nextPageSignal: AbortSignal | undefined;
  vi.mocked(fetchSearch).mockImplementationOnce((_params, signal) => {
    nextPageSignal = signal;
    return new Promise(() => {});
  });
  await render();
  await act(async () =>
    [...container.querySelectorAll("button")].find((b) => b.textContent === "Show more")!.click(),
  );
  expect(nextPageSignal?.aborted).toBe(false);
  mocks.params = { ...mocks.params, type: "news" };
  qc.setQueryData(searchQuery(mocks.params).queryKey, page);
  await render();
  expect(nextPageSignal?.aborted).toBe(true);
});

test("lowering a video beyond the visible batch restores focus to the next result", async () => {
  mocks.params = { q: "space", type: "videos" };
  ruleResults();
  const page = qc.getQueryData<SearchResponse>(searchQuery(mocks.params).queryKey)!;
  const results = Array.from({ length: 25 }, (_, i) => ({
    ...page.results[0],
    id: String(i),
    kind: "video",
    video: {},
    title: `Video ${i}`,
    host: `video${i}.example`,
    originalIndex: i,
  }));
  qc.setQueryData(videoSearchQuery(mocks.params).queryKey, {
    pages: [{ ...page, results }],
    pageParams: [""],
  });
  vi.mocked(createDomainRule).mockImplementation(() => new Promise(() => {}));
  await render();
  await openSiteMenu(0);
  await act(async () =>
    [...document.querySelectorAll<HTMLElement>('[role="menuitemradio"]')]
      .find((item) => item.textContent === "Lower")!
      .click(),
  );
  expect(container.querySelectorAll("[data-result]")).toHaveLength(20);
  expect(container.querySelector('[data-site-menu="video0.example"]')).toBeNull();
  expect(document.activeElement).toBe(container.querySelector("[data-result-link]"));
  expect(document.activeElement?.textContent).toBe("Video 1");
});

test("a video returned in a web list renders as a plain link", async () => {
  mocks.params = { q: "cats" };
  qc.setQueryData(aiConfigQuery.queryKey, { ...config, enabled: false });
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: "cats",
    results: [
      {
        id: "v",
        kind: "video",
        title: "A cat video",
        url: "https://example.com/video",
        host: "example.com",
        displayUrl: "example.com/video",
        snippet: "Cat description",
        sources: [],
        effect: "lower",
        rule: "lower",
        video: { thumbnail: "/img?m=t" },
      },
    ],
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 0,
  });
  await render();
  expect(container.querySelector("[data-result-link]")?.textContent).toBe("A cat video");
  expect(container.textContent).toContain("Cat description");
  expect(container.querySelector("[data-result]")?.textContent).toContain("Lowered");
  expect(container.querySelector('img[src^="/img"]')).toBeNull();
});

test("disabled config releases results while preferences are pending", async () => {
  qc.setQueryData(aiConfigQuery.queryKey, { ...config, enabled: false });
  await render();
  expectResults();
  expectNoPanel();
});

test.each([false, true])("lens selector availability: %s", async (hasLenses) => {
  qc.setQueryData(
    lensesQuery.queryKey,
    hasLenses ? [{ id: 3, name: "Forums", domains: ["reddit.com"] }] : [],
  );
  await render();
  const trigger = container.querySelector<HTMLButtonElement>('[aria-label="Lens"]');
  expect(!!trigger).toBe(hasLenses);
  if (trigger) {
    await act(async () => trigger.click());
    await act(async () =>
      [...document.querySelectorAll<HTMLElement>('[role="option"]')]
        .find((item) => item.textContent === "Forums")!
        .click(),
    );
    expect(mocks.navigate).toHaveBeenLastCalledWith({
      to: "/search",
      search: { q: mocks.params.q, time: undefined, type: undefined, lens: "3" },
    });
  }
});

test("lens persists in corrections, related links, pagination and applicable tabs", async () => {
  mocks.params = { q: "cats", lens: "3", time: "week" };
  qc.setQueryData(lensesQuery.queryKey, [{ id: 3, name: "Forums", domains: ["reddit.com"] }]);
  qc.setQueryData(verticalsQuery.queryKey, ["web", "images", "maps"]);
  qc.setQueryData(aiConfigQuery.queryKey, { ...config, enabled: false });
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    ...emptyResponse,
    corrections: ["cat"],
    suggestions: ["kittens"],
    next: "next",
  });
  await render();
  expect(container.querySelector('[aria-label="Lens"]')?.textContent).toContain("Forums");
  for (const text of ["cat", "kittens", "Next", "Images"]) {
    const link = [...container.querySelectorAll("a")].find((a) => a.textContent?.trim() === text)!;
    expect(new URL(link.href).searchParams.get("lens")).toBe("3");
  }
  const maps = [...container.querySelectorAll("a")].find((a) => a.textContent === "Maps")!;
  expect(new URL(maps.href).searchParams.has("lens")).toBe(false);
  const all = [...container.querySelectorAll("a")].filter(
    (a) => a.textContent === "Search all sites",
  );
  expect(all.length).toBeGreaterThan(0);
  expect(all.every((a) => !new URL(a.href).searchParams.has("lens"))).toBe(true);
  expect(container.textContent).toContain("No results for “cats” in Forums.");
});

test("maps hides the lens selector", async () => {
  mocks.params = { q: "cats", type: "maps" };
  qc.setQueryData(lensesQuery.queryKey, [{ id: 3, name: "Forums", domains: ["reddit.com"] }]);
  await render();
  expect(container.querySelector('[aria-label="Lens"]')).toBeNull();
});

function seedLensResults(type: "images" | undefined, lens?: string) {
  mocks.params = { q: "cats", type, lens };
  const response = {
    ...emptyResponse,
    results: [
      {
        id: "outside",
        kind: type === "images" ? "image" : "web",
        title: "Previous scope",
        url: "https://example.com/",
        host: "example.com",
        displayUrl: "example.com",
        snippet: "Previous evidence",
        sources: [],
        image:
          type === "images"
            ? {
                thumbnail: "/img?fixture",
                originalUrl: "https://example.com/a.png",
                width: 800,
                height: 600,
              }
            : undefined,
      },
    ],
  };
  const key = type ? imageSearchQuery(mocks.params).queryKey : searchQuery(mocks.params).queryKey;
  qc.setQueryData(key, type ? { pages: [response], pageParams: [""] } : response);
  qc.setQueryData(aiConfigQuery.queryKey, { ...config, enabled: false });
  return key;
}

test.each([undefined, "images"] as const)(
  "%s never shows previous-scope placeholders",
  async (type) => {
    seedLensResults(type);
    await render();
    expect(container.textContent).toContain(type ? "" : "Previous scope");
    vi.mocked(fetchSearch).mockImplementationOnce(() => new Promise(() => {}));
    mocks.params = { ...mocks.params, lens: "3" };
    await render();
    expect(container.querySelector("[data-result-link]")).toBeNull();
    expect(container.querySelector('[aria-label="Images"] li')).toBeNull();
    expect(container.textContent).not.toContain("Previous evidence");
  },
);

test.each([undefined, "images"] as const)(
  "%s invalid_lens hides cached results after deletion",
  async (type) => {
    const key = seedLensResults(type, "3");
    await render();
    vi.mocked(fetchSearch).mockRejectedValueOnce(
      new ApiError(400, "invalid_lens", "This lens no longer exists."),
    );
    await act(async () => {
      await qc.invalidateQueries({ queryKey: key, exact: true });
    });
    expect(container.textContent).toContain("This lens no longer exists.");
    expect(container.textContent).not.toContain("Previous evidence");
    expect(container.querySelector('[aria-label="Images"] li')).toBeNull();
    expect(
      [...container.querySelectorAll("a")].filter(
        (a) => a.textContent === "Search all sites" && !new URL(a.href).searchParams.has("lens"),
      ),
    ).toHaveLength(1);
    expect(
      [...container.querySelectorAll("button")].some((button) =>
        button.textContent?.includes("Try again"),
      ),
    ).toBe(false);
  },
);

test.each([undefined, "images"] as const)(
  "%s lens empty state explains results hidden by site rules",
  async (type) => {
    const key = seedLensResults(type, "3");
    const response = { ...emptyResponse, hidden: 2 };
    qc.setQueryData(key, type ? { pages: [response], pageParams: [""] } : response);
    await render();
    expect(container.textContent).toContain("Results were hidden by your site rules.");
    expect(container.textContent).not.toContain("No results for");
  },
);

test.each([undefined, "news"] as const)(
  "corrections and related searches keep time and %s vertical",
  async (type) => {
    mocks.params = { q: "cats", time: "week", type };
    qc.setQueryData(searchQuery(mocks.params).queryKey, {
      query: "cats",
      results: [],
      answers: [],
      corrections: ["cat"],
      suggestions: ["kittens"],
      degraded: [],
      hidden: 0,
      tookMs: 0,
    });
    await render();
    for (const text of ["cat", "kittens"]) {
      const link = [...container.querySelectorAll("a")].find((a) => a.textContent === text)!;
      expect(new URL(link.href).searchParams.get("time")).toBe("week");
      expect(new URL(link.href).searchParams.get("type")).toBe(type ?? null);
    }
    expect(container.querySelector('[aria-label="Clear time filter"]')).toBeNull();
  },
);

const instantCard = () => container.querySelector('[aria-label="Instant answer"]');
const upstreamAnswer = () => container.querySelector('[aria-label="Answer"]');

test.each(["loading", "success", "error", "missing"])(
  "currency %s keeps search usable",
  async (state) => {
    mocks.params = { q: state === "missing" ? "1 btc to eur" : "100 usd to eur" };
    qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
    qc.setQueryData(aiConfigQuery.queryKey, { ...config, enabled: false });
    if (state === "success" || state === "missing")
      vi.mocked(getRates).mockResolvedValue({
        base: "EUR",
        date: "2026-11-16",
        rates: { USD: 1.1014 },
      });
    if (state === "error") vi.mocked(getRates).mockRejectedValue(new Error("offline"));
    await render();
    const card = instantCard()!;
    expect(card).not.toBeNull();
    expect(getRates).toHaveBeenCalledOnce();
    if (state === "loading") expect(card.getAttribute("aria-busy")).toBe("true");
    if (state === "success") {
      expect(card.textContent).toContain("90.79 EUR");
      expect(card.textContent).toContain("ECB reference rate, 16 Nov 2026");
    }
    if (state === "error")
      expect(card.textContent).toContain("Exchange rates are unavailable right now.");
    if (state === "missing") expect(card.textContent).toContain("No ECB rate for BTC");
    expect(fetchSearch).toHaveBeenCalledOnce();
  },
);

test.each([
  ["cats", true],
  ["100 usd to eur", false],
  ["100 lb to kg", true],
])("%s with currency enabled=%s never requests rates", async (q, currencyRates) => {
  mocks.params = { q };
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, currencyRates });
  await render();
  expect(getRates).not.toHaveBeenCalled();
});

test("turning currency conversion off removes the card even with cached rates", async () => {
  mocks.params = { q: "100 usd to eur" };
  qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
  vi.mocked(getRates).mockResolvedValue({
    base: "EUR",
    date: "2026-11-16",
    rates: { USD: 1.1014 },
  });
  await render();
  expect(instantCard()).not.toBeNull();
  await act(async () =>
    qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, currencyRates: false }),
  );
  expect(instantCard()).toBeNull();
  expect(getRates).toHaveBeenCalledOnce();
});

test("an instant answer is in the first paint, above the skeletons and the AI panel", async () => {
  mocks.params = { q: "15% of 80?", ai: "1" };
  qc.setQueryData(aiConfigQuery.queryKey, config);
  vi.mocked(fetchSearch).mockReturnValueOnce(new Promise(() => {}));
  await render();
  const card = instantCard()!;
  expect(card.textContent).toContain("15% of 80 =");
  expect(card.textContent).toContain("12");
  expect(card.querySelector("button")?.textContent).toBe("Copy");
  const skeleton = container.querySelector(".animate-pulse")!;
  const panel = container.querySelector('[aria-label="AI answer"]')!;
  expect(card.compareDocumentPosition(skeleton) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(card.compareDocumentPosition(panel) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  // The web search still runs.
  expect(fetchSearch).toHaveBeenCalledOnce();
});

test.each([
  ["2+2", ["4"], true],
  ["cats", ["Cats are mammals"], false],
])("%s: upstream answers only show without a local one", async (q, answers, local) => {
  mocks.params = { q };
  qc.setQueryData(aiConfigQuery.queryKey, { ...config, enabled: false });
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: q,
    results: [],
    answers: answers.map((text) => ({ text })),
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 0,
  });
  await render();
  expect(instantCard() !== null).toBe(local);
  expect(upstreamAnswer() !== null).toBe(!local);
});

test.each([{ q: "2+2", page: "2" }, { q: "2+2", type: "images" as const }, { q: "2+2 !w" }])(
  "no instant answer for %j",
  async (params) => {
    mocks.params = params;
    qc.setQueryData(aiConfigQuery.queryKey, { ...config, enabled: false });
    await render();
    expect(instantCard()).toBeNull();
  },
);

test("Copy puts the plain value on the clipboard and confirms", async () => {
  mocks.params = { q: "15% of 80" };
  qc.setQueryData(aiConfigQuery.queryKey, { ...config, enabled: false });
  const writeText = vi.fn(() => Promise.resolve());
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
  await render();
  expect(instantCard()!.textContent).toContain("12");
  const button = instantCard()!.querySelector("button")!;
  await act(async () => button.click());
  expect(writeText).toHaveBeenCalledWith("12");
  expect(button.textContent).toBe("Copied");
  Reflect.deleteProperty(navigator, "clipboard");
});

test.each([undefined, "images"] as const)(
  "%s empty searches distinguish source failures and only retry on request",
  async (type) => {
    mocks.params = { q: "cats", type };
    const response = {
      query: "cats",
      results: [],
      answers: [],
      corrections: [],
      suggestions: [],
      hidden: 0,
      tookMs: 0,
      degraded: [{ provider: "Home search", engine: "Example engine", reason: "Timeout" }],
    };
    const key = type ? imageSearchQuery(mocks.params).queryKey : searchQuery(mocks.params).queryKey;
    qc.setQueryData(key, type ? { pages: [response], pageParams: [""] } : response);
    await render();
    expect(container.textContent).toContain("Sources didn't respond");
    expect(container.textContent).toContain("Example engine");
    expect(container.textContent).toContain("timeout");
    expect(container.textContent).not.toContain("Check the spelling");
    expect(container.textContent).not.toContain("No images for");
    expect(container.textContent).not.toContain("No results for");
    expect(container.textContent).not.toContain("Some sources didn't respond");
    expect(fetchSearch).not.toHaveBeenCalled();
    const retry = [...container.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("Try again"),
    )!;
    await act(async () => retry.click());
    expect(fetchSearch).toHaveBeenCalledOnce();
  },
);
test("disabled automatic answers release results while config is pending", async () => {
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, aiOnQuestion: false });
  await render();
  expectResults();
  expectNoPanel();
});
test.each(["pending", "disabled"])(
  "explicit AI works with %s automatic-answer preferences",
  async (preference) => {
    mocks.params.ai = "1";
    if (preference === "disabled")
      qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, aiOnQuestion: false });
    qc.setQueryData(aiConfigQuery.queryKey, config);
    await render();
    expectResults();
    expect(container.querySelector('[aria-label="AI answer"]')).not.toBeNull();
  },
);

test("pending positive decisions reserve the panel before releasing results", async () => {
  await render();
  expect(container.textContent).not.toContain("No results for");
  await act(async () => {
    qc.setQueryData(aiConfigQuery.queryKey, config);
  });
  expect(container.textContent).not.toContain("No results for");
  await act(async () => {
    qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
  });
  expectResults();
  expect(container.querySelector('[aria-label="AI answer"]')).not.toBeNull();
});

test("a new query gets a fresh panel decision after config recovers", async () => {
  qc.setQueryData(aiConfigQuery.queryKey, { ...config, enabled: false });
  qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
  await render();
  await act(async () => {
    qc.setQueryData(aiConfigQuery.queryKey, config);
  });
  expectNoPanel();
  const previous = qc.getQueryData(searchQuery(mocks.params).queryKey)!;
  mocks.params = { q: "Another question?", ai: undefined };
  qc.setQueryData(searchQuery(mocks.params).queryKey, { ...previous, query: mocks.params.q });
  await render();
  expectResults();
  expect(container.querySelector('[aria-label="AI answer"]')).not.toBeNull();
});

test("manual Ask AI still works after automatic insertion was suppressed", async () => {
  qc.setQueryData(aiConfigQuery.queryKey, { ...config, enabled: false });
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, favicons: false });
  const previous = qc.getQueryData(searchQuery(mocks.params).queryKey)!;
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    ...previous,
    results: [
      {
        id: "one",
        kind: "web",
        title: "A result",
        url: "https://example.com/",
        host: "example.com",
        displayUrl: "example.com",
        snippet: "Some evidence",
        sources: [],
      },
    ],
  });
  await render();
  await act(async () => {
    qc.setQueryData(aiConfigQuery.queryKey, config);
  });
  expectNoPanel();
  const ask = [...container.querySelectorAll("button")].find((button) =>
    button.textContent?.includes("Ask AI"),
  )!;
  await act(async () => ask.click());
  expect(container.querySelector('[aria-label="AI answer"]')).not.toBeNull();
});

test("an active search refresh pauses AI reuse until the current evidence loads", async () => {
  qc.setQueryData(aiConfigQuery.queryKey, config);
  qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
  await render();
  const panel = () => container.querySelector('[aria-label="AI answer"]')!;
  expect(panel().getAttribute("data-ready")).toBe("true");
  let resolve!: (value: SearchResponse) => void;
  const response = new Promise<SearchResponse>((done) => {
    resolve = done;
  });
  let refresh!: Promise<SearchResponse>;
  await act(async () => {
    refresh = qc.fetchQuery({
      ...searchQuery(mocks.params),
      staleTime: 0,
      queryFn: () => response,
    });
  });
  expect(panel().getAttribute("data-ready")).toBe("false");
  await act(async () => {
    resolve(qc.getQueryData(searchQuery(mocks.params).queryKey)!);
    await refresh;
  });
  expect(panel().getAttribute("data-ready")).toBe("true");
});

test("the compact infobox disclosure and content stay stable during background refresh", async () => {
  qc.setQueryData(aiConfigQuery.queryKey, { ...config, enabled: false });
  const key = searchQuery(mocks.params).queryKey;
  const response = qc.getQueryData<SearchResponse>(key)!;
  qc.setQueryData(key, {
    ...response,
    infobox: {
      title: "Cats",
      content: "A long description",
      links: [{ title: "Read about cats", url: "https://example.com/cats" }],
    },
  });
  await render();
  const compact = () => container.querySelector('aside[aria-label="Cats"]')!;
  const button = () => compact().querySelector("button")!;
  expect(button().getAttribute("aria-expanded")).toBe("false");
  expect(compact().querySelector("a")).toBeNull();
  await act(async () => button().click());
  expect(button().getAttribute("aria-expanded")).toBe("true");
  expect(compact().textContent).toContain("Read about cats");
  await act(async () =>
    qc.setQueryData(key, {
      ...response,
      infobox: { title: "Changed", content: "Different text", links: [] },
    }),
  );
  expect(button().getAttribute("aria-expanded")).toBe("true");
  expect(compact().textContent).toContain("A long description");
  await act(async () => button().click());
  expect(compact().querySelector("a")).toBeNull();
});
test.each(["disabled", "failed"])(
  "%s config recovery cannot insert an automatic panel",
  async (initial) => {
    qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
    if (initial === "disabled")
      qc.setQueryData(aiConfigQuery.queryKey, { ...config, enabled: false });
    else
      await qc
        .fetchQuery({
          ...aiConfigQuery,
          retry: false,
          queryFn: () => Promise.reject(new Error("offline")),
        })
        .catch(() => {});
    await render();
    expectResults();
    expectNoPanel();
    await act(async () => {
      qc.setQueryData(aiConfigQuery.queryKey, config);
    });
    expectResults();
    expectNoPanel();
  },
);

function seedImages() {
  const image = (id: string) => ({
    id,
    kind: "image",
    title: `Picture ${id}`,
    url: `https://example.com/${id}`,
    host: "example.com",
    displayUrl: "example.com",
    snippet: "",
    sources: id === "two" ? [{ provider: "brave" }] : [],
    image: {
      thumbnail: `/img?u=${id}`,
      originalUrl: `https://cdn.example.com/${id}`,
      width: 800,
      height: 600,
    },
  });
  const base = {
    query: mocks.params.q,
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 0,
  };
  qc.setQueryData(imageSearchQuery({ q: mocks.params.q }).queryKey, {
    pages: [{ ...base, results: [image("one"), image("two")] }],
    pageParams: [""],
  });
}

test("questions on the images tab show the grid and never involve AI", async () => {
  mocks.params = { q: "A question?", type: "images" };
  qc.setQueryData(aiConfigQuery.queryKey, config);
  qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
  seedImages();
  await render();
  expect(container.querySelectorAll('[aria-label="Images"] li')).toHaveLength(2);
  expectNoPanel();
  expect(container.textContent).not.toContain("Ask AI");
  expect(container.querySelector("dialog")).toBeNull();
});

test("the viewer opens from the URL, and unknown images are dropped from it", async () => {
  mocks.params = { q: "cats", type: "images", img: "two" };
  seedImages();
  await render();
  const dialog = container.querySelector("dialog")!;
  expect(dialog.open).toBe(true);
  expect(dialog.textContent).toContain("Picture two");
  expect(dialog.textContent).toContain("2 / 2");
  expect(dialog.textContent).toContain("via Brave Search");
  expect(container.textContent).toContain("Results include Brave Search.");
  expect(mocks.navigate).not.toHaveBeenCalled();

  mocks.params = { q: "cats", type: "images", img: "gone" };
  await render();
  expect(container.querySelector("dialog")).toBeNull();
  expect(mocks.navigate).toHaveBeenCalledWith(
    expect.objectContaining({
      replace: true,
      search: { q: "cats", time: undefined, type: "images" },
    }),
  );
});

test("closing goes Back only from a viewer entry the grid pushed", async () => {
  const back = vi.spyOn(window.history, "back").mockImplementation(() => {});
  mocks.params = { q: "cats", type: "images", img: "one" };
  seedImages();
  const close = () => {
    const btn = container.querySelector<HTMLButtonElement>('dialog button[aria-label="Close"]')!;
    return act(async () => btn.click());
  };

  await render();
  await close(); // direct entry (new tab, reload): replace, never leave the site
  expect(back).not.toHaveBeenCalled();
  expect(mocks.navigate).toHaveBeenLastCalledWith(expect.objectContaining({ replace: true }));

  mocks.historyState = { zeViewer: true }; // also true after Back then Forward
  await render();
  await close();
  expect(back).toHaveBeenCalledOnce();
  back.mockRestore();
});

test("a deep link whose page fails to load keeps the image in the URL", async () => {
  mocks.params = { q: "cats", type: "images", img: "later", ip: "Mg" };
  seedImages();
  await render();
  await act(async () => {
    await new Promise((r) => setTimeout(r, 0));
  });
  expect(container.querySelector('[role="alert"]')?.textContent).toContain(
    "Couldn't open the linked image",
  );
  expect(mocks.navigate).not.toHaveBeenCalled();
});

test.each([
  [undefined, '["images"]', ["Web"]],
  ["images", '["images"]', ["Web", "Images"]],
  [undefined, "[]", ["Web", "Images"]],
] as const)("tab visibility for active %s and hidden %s", async (type, hidden, labels) => {
  mocks.params = { q: "cats", type };
  localStorage.setItem("ze.tabs.hidden", hidden);
  await render();
  const nav = container.querySelector('nav[aria-label="Search type"]');
  if (labels.length < 2) expect(nav).toBeNull();
  else expect([...nav!.querySelectorAll("a")].map((a) => a.textContent)).toEqual(labels);
});

test("five tabs scroll as one row and drop time for a target without a time filter", async () => {
  const registry = [
    { id: "web", label: "Web", time: true },
    { id: "images", label: "Images", time: true },
    { id: "news", label: "News", time: true },
    { id: "videos", label: "Videos", time: true },
    { id: "maps", label: "Maps", time: false },
  ];
  const scroll = vi.fn();
  HTMLElement.prototype.scrollIntoView = scroll;
  await act(async () =>
    root.render(
      <VerticalTabs
        q="cats"
        time="week"
        active="maps"
        available={registry.map((v) => v.id)}
        hidden={[]}
        registry={registry}
      />,
    ),
  );
  const nav = container.querySelector("nav")!;
  expect(nav.className).toContain("overflow-x-auto");
  expect(nav.querySelectorAll("a")).toHaveLength(5);
  const links = [...nav.querySelectorAll("a")];
  expect(new URL(links[4].href).searchParams.has("time")).toBe(false);
  expect(new URL(links[0].href).searchParams.get("time")).toBe("week");
  expect(scroll).toHaveBeenCalledWith({ inline: "nearest", block: "nearest", behavior: "instant" });
  Reflect.deleteProperty(HTMLElement.prototype, "scrollIntoView");
});

function ruleResults() {
  qc.setQueryData(aiConfigQuery.queryKey, { ...config, enabled: false });
  qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
  qc.setQueryData(["domain-rules"], []);
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: mocks.params.q,
    results: Array.from({ length: 7 }, (_, i) => ({
      id: String(i),
      originalIndex: i,
      kind: "web",
      title: "Result " + i,
      host: "site" + i + ".com",
      url: "https://site" + i + ".com",
      displayUrl: "site" + i + ".com",
      snippet: "",
      sources: [],
    })),
    answers: [],
    suggestions: [],
    corrections: [],
    degraded: [],
    hidden: 0,
    tookMs: 0,
  });
  vi.mocked(fetchSearch).mockImplementation(() => new Promise(() => {}));
}
async function openSiteMenu(index = 5, key = "ArrowDown") {
  const trigger = container.querySelectorAll<HTMLButtonElement>('[aria-label^="Site rules for"]')[
    index
  ];
  await act(async () => {
    trigger.focus();
    trigger.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true }));
  });
  return trigger;
}
function menuExplanation() {
  const id = document.querySelector('[role="menu"]')?.getAttribute("aria-describedby");
  return id ? document.getElementById(id)?.textContent : undefined;
}
function closeSiteMenu() {
  return act(async () =>
    document.activeElement?.dispatchEvent(
      new KeyboardEvent("keydown", { key: "Escape", bubbles: true }),
    ),
  );
}
test.each([undefined, "news"] as const)(
  "%s renders effective rank on first paint and clears it when refreshed as label only",
  async (type) => {
    mocks.params = { q: "test ranking", type };
    ruleResults();
    const key = searchQuery(mocks.params).queryKey;
    const page = qc.getQueryData<SearchResponse>(key)!;
    const [ordinary, lower, pinned, original] = page.results;
    const raised = {
      ...original,
      publisher: "Astronomy journal",
      tags: ["trusted"],
      listTags: [{ tag: "trusted", list: "wikipedia-rsp", domain: original.host }],
      effect: "raise",
      effectTag: "trusted",
      effectSource: "wikipedia-rsp",
    };
    const pin = {
      ...pinned,
      host: "sub.site2.com",
      tags: ["unreliable"],
      effect: "pin",
      rule: "pin",
      effectSource: "site2.com",
    };
    const lowered = { ...lower, effect: "lower", rule: "lower", effectSource: lower.host };
    qc.setQueryData(key, { ...page, results: [pin, raised, ordinary, lowered] });
    qc.setQueryData(
      ["domain-rules"],
      [
        { id: 1, domain: "site2.com", action: "pin" },
        { id: 2, domain: "site1.com", action: "lower" },
      ],
    );
    qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, tagLists: ["wikipedia-rsp"] });

    function rows() {
      return [...container.querySelectorAll("[data-result]")];
    }
    await render();
    expect(rows()[0].textContent).toMatch(/sub.site2.com.*Pinned.*Unreliable/);
    expect(rows()[1].textContent).toMatch(
      type ? /Astronomy journal.*Raised.*Trusted/ : /site3.com.*Raised.*Trusted/,
    );
    expect(rows()[2].textContent).not.toMatch(/Raised|Pinned|Lowered|Trusted|Unreliable/);
    expect(rows()[3].textContent).toMatch(/site1.com.*Lowered/);
    await openSiteMenu(0);
    expect(menuExplanation()).toBe("Pinned by your rule on site2.com · Originally #3 on this page");
    await closeSiteMenu();
    await openSiteMenu(1);
    expect(menuExplanation()).toBe("Raised by Trusted (Wikipedia) · Originally #4 on this page");
    await act(async () => {
      qc.setQueryData(
        ["domain-tags"],
        [{ domain: original.host, tags: ["trusted"], dismissed: [] }],
      );
      qc.setQueryData(key, { ...page, hidden: 1, results: [pin, raised, ordinary, lowered] });
    });
    expect(menuExplanation()).toBe("Raised by Trusted (Wikipedia) · Originally #4 on this page");
    await act(async () => {
      qc.setQueryData(key, { ...page, hidden: 2, results: [pin, raised, ordinary, lowered] });
    });
    expect(menuExplanation()).toBe("Raised by Trusted (Wikipedia)");
    const labeled = { ...raised, effect: undefined, effectTag: undefined, effectSource: undefined };
    vi.mocked(fetchSearch).mockResolvedValueOnce({
      ...page,
      results: [pin, ordinary, labeled, lowered],
    });
    await act(async () => {
      qc.setQueryData(prefsQuery.queryKey, {
        ...DEFAULT_PREFS,
        tagEffects: { ...DEFAULT_PREFS.tagEffects, trusted: "label" },
        tagLists: ["wikipedia-rsp"],
      });
      await qc.invalidateQueries({ queryKey: key });
    });
    expect(rows()[2].textContent).toContain("Trusted");
    expect(rows()[2].textContent).not.toContain("Raised");
    expect(menuExplanation()).toBeUndefined();
  },
);
test.each(["pin", "raise", "lower", "block"])(
  "site menu applies %s optimistically and Undo restores the page",
  async (action) => {
    ruleResults();
    let resolve!: (value: Awaited<ReturnType<typeof createDomainRule>>) => void;
    vi.mocked(createDomainRule).mockImplementation(
      () =>
        new Promise((r) => {
          resolve = r;
        }),
    );
    await render();
    await openSiteMenu();
    expect(document.querySelector('[role="menu"]')).not.toBeNull();
    const item =
      document.querySelector<HTMLElement>('[role="menuitemradio"][data-value="' + action + '"]') ??
      [...document.querySelectorAll<HTMLElement>('[role="menuitemradio"]')].find(
        (e) => e.textContent?.toLowerCase() === action,
      )!;
    await act(async () => item.click());
    expect(createDomainRule).toHaveBeenCalledWith({ domain: "site5.com", action });
    const titles = [...container.querySelectorAll("[data-result-link]")].map((e) => e.textContent);
    if (action === "block") expect(titles).not.toContain("Result 5");
    else if (action === "lower") expect(titles.at(-1)).toBe("Result 5");
    else expect(titles[action === "pin" ? 0 : 1]).toBe("Result 5");
    expect(qc.getQueryData<unknown[]>(["domain-rules"])).toHaveLength(1);
    if (action !== "block") {
      const label = action === "pin" ? "Pinned" : action === "raise" ? "Raised" : "Lowered";
      const index = titles.indexOf("Result 5");
      expect(container.querySelectorAll("[data-result]")[index].textContent).toContain(label);
      await openSiteMenu(index);
      expect(menuExplanation()).toBe(
        `${label} by your rule on site5.com · Originally #6 on this page`,
      );
      await closeSiteMenu();
    }
    await act(async () => resolve({ id: 10, domain: "site5.com", action, createdAt: "" }));
    const undo = [...container.querySelectorAll<HTMLButtonElement>("button")].find(
      (b) => b.textContent === "Undo",
    )!;
    await act(async () => undo.click());
    expect(deleteDomainRule).toHaveBeenCalledWith(10);
    expect([...container.querySelectorAll("[data-result-link]")].map((e) => e.textContent)).toEqual(
      Array.from({ length: 7 }, (_, i) => "Result " + i),
    );
    await openSiteMenu();
    expect(menuExplanation()).toBeUndefined();
    expect(container.querySelectorAll("[data-result]")[5].textContent).not.toMatch(
      /Pinned|Raised|Lowered/,
    );
  },
);
test("site menu ignores j/k, traps Tab and Escape restores trigger focus", async () => {
  ruleResults();
  await render();
  const trigger = await openSiteMenu();
  const first = document.querySelector<HTMLElement>('[role="menuitemradio"]')!;
  await act(async () => {
    first.focus();
    first.dispatchEvent(new KeyboardEvent("keydown", { key: "j", bubbles: true }));
  });
  expect(document.activeElement).toBe(first);
  await act(async () =>
    first.dispatchEvent(
      new KeyboardEvent("keydown", { key: "Tab", bubbles: true, cancelable: true }),
    ),
  );
  expect(document.activeElement?.getAttribute("role")).toBe("menuitemradio");
  await act(async () =>
    document.activeElement?.dispatchEvent(
      new KeyboardEvent("keydown", { key: "Escape", bubbles: true }),
    ),
  );
  expect(document.querySelector('[role="menu"]')).toBeNull();
  expect(document.activeElement).toBe(trigger);
  const other = await openSiteMenu(4, "ArrowUp");
  await closeSiteMenu();
  expect(document.activeElement).toBe(other);
});
test("failed site rule rolls back results and rule list", async () => {
  ruleResults();
  vi.mocked(createDomainRule).mockRejectedValue(new Error("offline"));
  await render();
  await openSiteMenu();
  await act(async () =>
    [...document.querySelectorAll<HTMLElement>('[role="menuitemradio"]')]
      .find((e) => e.textContent === "Block")!
      .click(),
  );
  expect(container.textContent).toContain("Couldn't save the rule for site5.com");
  expect(container.querySelectorAll("[data-result-link]")).toHaveLength(7);
  expect(qc.getQueryData(["domain-rules"])).toEqual([]);
});

test("a pending rule save pauses AI and a late failure cannot overwrite the next search", async () => {
  ruleResults();
  qc.setQueryData(aiConfigQuery.queryKey, config);
  qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
  let reject!: (reason: Error) => void;
  vi.mocked(createDomainRule).mockImplementation(
    () =>
      new Promise((_resolve, fail) => {
        reject = fail;
      }),
  );
  await render();
  await openSiteMenu();
  await act(async () => document.querySelector<HTMLElement>('[role="menuitemradio"]')!.click());
  expect(container.querySelector('[aria-label="AI answer"]')?.getAttribute("data-ready")).toBe(
    "false",
  );
  mocks.params = { q: "Next query" };
  const key = searchQuery(mocks.params).queryKey;
  const next = {
    query: "Next query",
    hidden: 0,
    results: [],
    answers: [],
    suggestions: [],
    corrections: [],
    degraded: [],
    tookMs: 0,
  };
  qc.setQueryData(key, next);
  await render();
  await act(async () => reject(new Error("offline")));
  expect(qc.getQueryData(key)).toEqual(next);
  expect(container.textContent).not.toContain("Couldn't save the rule");
});
test("an unrelated change does not raise an already raised result twice", async () => {
  ruleResults();
  const key = searchQuery(mocks.params).queryKey;
  const page = qc.getQueryData<SearchResponse>(key)!;
  const rules = [{ id: 1, domain: "site5.com", action: "raise", createdAt: "" }];
  qc.setQueryData(["domain-rules"], rules);
  const original = page.results.map((r, i) => ({
    ...r,
    originalIndex: i,
    rule: i === 5 ? "raise" : undefined,
    effect: i === 5 ? "raise" : undefined,
    effectSource: i === 5 ? r.host : undefined,
    // The response used Label only, while this tab still has the old prefs.
    tags: i === 4 ? ["trusted"] : undefined,
  }));
  qc.setQueryData(key, {
    ...page,
    results: [original[0], original[5], ...original.slice(1, 5), original[6]],
  });
  vi.mocked(createDomainRule).mockImplementation(() => new Promise(() => {}));
  await render();
  await openSiteMenu(6);
  await act(async () => document.querySelector<HTMLElement>('[role="menuitemradio"]')!.click());
  expect(
    [...container.querySelectorAll("[data-result-link]")].slice(0, 3).map((e) => e.textContent),
  ).toEqual(["Result 6", "Result 0", "Result 5"]);
  const labelOnly = [...container.querySelectorAll("[data-result]")].find((r) =>
    r.textContent?.includes("Result 4"),
  );
  expect(labelOnly?.textContent).toContain("Trusted");
  expect(labelOnly?.textContent).not.toContain("Raised");
});

test("all-blocked pages explain site rules instead of suggesting new words", async () => {
  ruleResults();
  const key = searchQuery(mocks.params).queryKey;
  qc.setQueryData(key, { ...qc.getQueryData<SearchResponse>(key)!, results: [], hidden: 7 });
  await render();
  expect(container.textContent).toContain("Results were hidden by your site rules");
  expect(container.textContent).not.toContain("Try fewer");
});

test("a new search clears rule feedback and returning does not revive Undo", async () => {
  ruleResults();
  vi.mocked(createDomainRule).mockResolvedValue({
    id: 10,
    domain: "site5.com",
    action: "pin",
    createdAt: "",
  });
  await render();
  await openSiteMenu();
  await act(async () => document.querySelector<HTMLElement>('[role="menuitemradio"]')!.click());
  expect(container.textContent).toContain("Pinned site5.com");
  const original = mocks.params;
  mocks.params = { q: "Another query" };
  await render();
  mocks.params = original;
  await render();
  expect(container.textContent).not.toContain("Pinned site5.com");
  expect(container.querySelector("[data-rule-status]")).toBeNull();
});

test.each(["paywall", "consent-wall", "unreliable", "trusted"])(
  "tag %s updates labels and effects, stays open and supports Undo",
  async (tag) => {
    ruleResults();
    vi.mocked(putDomainTags).mockImplementation(async (tags) => tags);
    await render();
    await openSiteMenu();
    const labels = {
      paywall: "Paywall",
      "consent-wall": "Cookie wall",
      unreliable: "Unreliable",
      trusted: "Trusted",
    };
    const checkbox = [...document.querySelectorAll<HTMLElement>('[role="menuitemcheckbox"]')].find(
      (e) => e.textContent === labels[tag as keyof typeof labels],
    )!;
    await act(async () => checkbox.click());
    expect(putDomainTags).toHaveBeenCalledWith({ domain: "site5.com", tags: [tag], dismissed: [] });
    expect(document.querySelector('[role="menu"]')).not.toBeNull();
    expect(checkbox.getAttribute("aria-checked")).toBe("true");
    const result = [...container.querySelectorAll("[data-result]")].find((r) =>
      r.textContent?.includes("site5.com"),
    )!;
    expect(result.textContent).toContain(labels[tag as keyof typeof labels]);
    expect(container.textContent).toContain(
      "Tagged site5.com as " + labels[tag as keyof typeof labels],
    );
    if (tag === "unreliable") {
      expect([...container.querySelectorAll("[data-result-link]")].at(-1)?.textContent).toBe(
        "Result 5",
      );
      expect(result.textContent).toContain("Lowered");
      expect(menuExplanation()).toBe("Lowered by your Unreliable tag · Originally #6 on this page");
    }
    if (tag === "trusted") {
      expect([...container.querySelectorAll("[data-result-link]")][1].textContent).toBe("Result 5");
      expect(result.textContent).toContain("Raised");
      expect(menuExplanation()).toBe("Raised by your Trusted tag · Originally #6 on this page");
    }
    await act(async () =>
      checkbox.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })),
    );
    await act(async () =>
      [...container.querySelectorAll<HTMLButtonElement>("button")]
        .find((b) => b.textContent === "Undo")!
        .click(),
    );
    expect(putDomainTags).toHaveBeenLastCalledWith({
      domain: "site5.com",
      tags: [],
      dismissed: [],
    });
    expect(qc.getQueryData(["domain-tags"])).toEqual([]);
  },
);
test("hidden results stay available for repeated tag edits while the search refreshes", async () => {
  ruleResults();
  const key = searchQuery(mocks.params).queryKey;
  const page = qc.getQueryData<SearchResponse>(key)!;
  qc.setQueryData(key, {
    ...page,
    results: page.results.map((r, i) => (i === 4 ? { ...r, host: "site5.com" } : r)),
  });
  qc.setQueryData(prefsQuery.queryKey, {
    ...DEFAULT_PREFS,
    tagEffects: { ...DEFAULT_PREFS.tagEffects, paywall: "hide" },
  });
  vi.mocked(putDomainTags).mockImplementation(async (tags) => tags);
  const refreshes: AbortSignal[] = [];
  vi.mocked(fetchSearch).mockImplementation((_params, signal) => {
    if (signal) refreshes.push(signal);
    return new Promise(() => {});
  });
  await render();
  await openSiteMenu();
  const [paywall, cookieWall] = document.querySelectorAll<HTMLElement>('[role="menuitemcheckbox"]');
  await act(async () => paywall.click());
  expect(container.querySelectorAll("[data-result-link]")).toHaveLength(5);
  expect(container.textContent).toContain("2 results hidden by your site rules.");
  expect(document.querySelector('[role="menu"]')).not.toBeNull();
  await act(async () => cookieWall.click());
  expect(refreshes[0]?.aborted).toBe(true);
  expect(container.querySelectorAll("[data-result-link]")).toHaveLength(5);
  await act(async () => paywall.click());
  expect(container.querySelectorAll("[data-result-link]")).toHaveLength(7);
  expect(container.textContent).not.toContain("results hidden by your site rules.");
});

test("Undo leaves a replaced hidden result to the refreshed response", async () => {
  ruleResults();
  const key = searchQuery(mocks.params).queryKey;
  const page = qc.getQueryData<SearchResponse>(key)!;
  // The server has replaced the blocked result with a different hidden row.
  // The visible IDs and hidden count happen to match the optimistic page.
  vi.mocked(fetchSearch).mockResolvedValueOnce({
    ...page,
    results: page.results.filter((r) => r.host !== "site5.com"),
    hidden: 1,
  });
  vi.mocked(createDomainRule).mockResolvedValue({
    id: 10,
    domain: "site5.com",
    action: "block",
    createdAt: "",
  });
  await render();
  await openSiteMenu();
  await act(async () =>
    [...document.querySelectorAll<HTMLElement>('[role="menuitemradio"]')]
      .find((item) => item.textContent === "Block")!
      .click(),
  );
  expect(qc.getQueryState(key)?.fetchStatus).toBe("idle");
  expect(container.textContent).not.toContain("Result 5");
  await act(async () =>
    [...container.querySelectorAll("button")].find((b) => b.textContent === "Undo")!.click(),
  );
  expect(container.textContent).not.toContain("Result 5");
  expect(container.textContent).toContain("1 results hidden by your site rules.");
});
test("contradictory tags clear each other and failed tag saves roll back", async () => {
  ruleResults();
  qc.setQueryData(["domain-tags"], [{ domain: "site5.com", tags: ["unreliable"], dismissed: [] }]);
  const key = searchQuery(mocks.params).queryKey;
  const page = qc.getQueryData<SearchResponse>(key)!;
  const last = {
    ...page.results[5],
    tags: ["unreliable"],
    effect: "lower",
    effectTag: "unreliable",
  };
  qc.setQueryData(key, { ...page, results: [...page.results.slice(0, 5), page.results[6], last] });
  let reject!: (reason: Error) => void;
  vi.mocked(putDomainTags).mockImplementation(
    () =>
      new Promise((_resolve, fail) => {
        reject = fail;
      }),
  );
  await render();
  await openSiteMenu(6);
  expect(menuExplanation()).toBe("Lowered by your Unreliable tag · Originally #6 on this page");
  await act(async () =>
    [...document.querySelectorAll<HTMLElement>('[role="menuitemcheckbox"]')]
      .find((e) => e.textContent === "Trusted")!
      .click(),
  );
  expect(qc.getQueryData(["domain-tags"])).toEqual([
    { domain: "site5.com", tags: ["trusted"], dismissed: [] },
  ]);
  const rows = () => [...container.querySelectorAll("[data-result]")];
  expect(rows()[1].textContent).toMatch(/Raised.*Trusted.*Result 5/);
  expect(menuExplanation()).toBe("Raised by your Trusted tag · Originally #6 on this page");
  await act(async () => reject(new Error("offline")));
  expect(qc.getQueryData(["domain-tags"])).toEqual([
    { domain: "site5.com", tags: ["unreliable"], dismissed: [] },
  ]);
  expect(container.textContent).toContain("Couldn't save tags for site5.com");
  expect(rows().at(-1)?.textContent).toMatch(/Lowered.*Unreliable.*Result 5/);
  expect(menuExplanation()).toBe("Lowered by your Unreliable tag · Originally #6 on this page");
});
test("a list tag shows its list, and unchecking it dismisses where the list matched", async () => {
  ruleResults();
  qc.setQueryData(prefsQuery.queryKey, {
    ...DEFAULT_PREFS,
    tagEffects: { ...DEFAULT_PREFS.tagEffects, paywall: "lower" },
    tagLists: ["bpc-paywalls"],
  });
  const key = searchQuery(mocks.params).queryKey;
  const page = qc.getQueryData<SearchResponse>(key)!;
  qc.setQueryData(key, {
    ...page,
    results: [
      ...page.results.slice(0, 5),
      ...page.results.slice(6),
      {
        ...page.results[5],
        host: "news.site5.com",
        tags: ["paywall"],
        listTags: [{ tag: "paywall", list: "bpc-paywalls", domain: "site5.com" }],
      },
    ],
  });
  vi.mocked(putDomainTags).mockImplementation(async (tags) => tags);
  await render();
  await openSiteMenu(6);
  const checkbox = () =>
    [...document.querySelectorAll<HTMLElement>('[role="menuitemcheckbox"]')].find((e) =>
      e.textContent?.startsWith("Paywall"),
    )!;
  expect(checkbox().getAttribute("aria-checked")).toBe("true");
  expect(checkbox().textContent).toContain("Bypass Paywalls");
  await act(async () => checkbox().click());
  expect(putDomainTags).toHaveBeenCalledWith({
    domain: "site5.com",
    tags: [],
    dismissed: ["paywall"],
  });
  expect(checkbox().getAttribute("aria-checked")).toBe("false");
  expect(container.textContent).toContain("Dismissed Paywall for site5.com");
  // No longer lowered: back at its provider position.
  expect([...container.querySelectorAll("[data-result-link]")][5].textContent).toBe("Result 5");
  // Checking it again removes the dismissal rather than adding an own tag.
  await act(async () => checkbox().click());
  expect(putDomainTags).toHaveBeenLastCalledWith({ domain: "site5.com", tags: [], dismissed: [] });
  expect(checkbox().getAttribute("aria-checked")).toBe("true");
  expect(container.textContent).toContain("Showing Paywall from lists again for site5.com");
  // When clearing the nearest dismissal isn't enough (another on a parent,
  // or the owner's opposite tag), checking sets the owner's own tag instead.
  for (const parent of [
    { domain: "site5.com", tags: [], dismissed: ["paywall"] },
    { domain: "site5.com", tags: [], dismissed: [] },
  ]) {
    await act(async () =>
      qc.setQueryData(
        ["domain-tags"],
        [parent, { domain: "news.site5.com", tags: [], dismissed: ["paywall"] }],
      ),
    );
    expect(checkbox().getAttribute("aria-checked")).toBe("false");
    await act(async () => checkbox().click());
    expect(putDomainTags).toHaveBeenLastCalledWith({
      domain: "news.site5.com",
      tags: parent.dismissed.length ? ["paywall"] : [],
      dismissed: [],
    });
    expect(checkbox().getAttribute("aria-checked")).toBe("true");
  }
});
test("checking a dismissed list tag that the owner's opposite tag hides sets it as the owner's", async () => {
  ruleResults();
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, tagLists: ["wikipedia-rsp"] });
  qc.setQueryData(
    ["domain-tags"],
    [{ domain: "site5.com", tags: ["trusted"], dismissed: ["unreliable"] }],
  );
  const key = searchQuery(mocks.params).queryKey;
  const page = qc.getQueryData<SearchResponse>(key)!;
  qc.setQueryData(key, {
    ...page,
    results: page.results.map((r) =>
      r.host === "site5.com"
        ? {
            ...r,
            tags: ["trusted"],
            listTags: [{ tag: "unreliable", list: "wikipedia-rsp", domain: "site5.com" }],
          }
        : r,
    ),
  });
  vi.mocked(putDomainTags).mockImplementation(async (tags) => tags);
  await render();
  await openSiteMenu();
  const checkbox = (label: string) =>
    [...document.querySelectorAll<HTMLElement>('[role="menuitemcheckbox"]')].find((e) =>
      e.textContent?.startsWith(label),
    )!;
  await act(async () => checkbox("Unreliable").click());
  expect(putDomainTags).toHaveBeenLastCalledWith({
    domain: "site5.com",
    tags: ["unreliable"],
    dismissed: [],
  });
  expect(checkbox("Unreliable").getAttribute("aria-checked")).toBe("true");
  expect(checkbox("Trusted").getAttribute("aria-checked")).toBe("false");
  expect(container.textContent).toContain("Tagged site5.com as Unreliable");
});
test("removing an own tag that a parent also sets doesn't blame a list", async () => {
  ruleResults();
  qc.setQueryData(
    ["domain-tags"],
    [
      { domain: "com", tags: ["paywall"], dismissed: [] },
      { domain: "site5.com", tags: ["paywall"], dismissed: [] },
    ],
  );
  vi.mocked(putDomainTags).mockImplementation(async (tags) => tags);
  await render();
  await openSiteMenu();
  await act(async () =>
    [...document.querySelectorAll<HTMLElement>('[role="menuitemcheckbox"]')]
      .find((e) => e.textContent === "Paywall")!
      .click(),
  );
  expect(container.textContent).toContain("Removed Paywall tag from site5.com");
  expect(container.textContent).not.toContain("a list still tags");
});
test("removing an own tag that a list also gives keeps the list's tag in the preview", async () => {
  ruleResults();
  qc.setQueryData(prefsQuery.queryKey, {
    ...DEFAULT_PREFS,
    tagEffects: { ...DEFAULT_PREFS.tagEffects, paywall: "lower", "consent-wall": "lower" },
    tagLists: ["bpc-paywalls"],
  });
  qc.setQueryData(
    ["domain-tags"],
    [{ domain: "site5.com", tags: ["consent-wall", "paywall"], dismissed: [] }],
  );
  const key = searchQuery(mocks.params).queryKey;
  const page = qc.getQueryData<SearchResponse>(key)!;
  const original = page.results[5];
  qc.setQueryData(key, {
    ...page,
    results: [
      ...page.results.filter((r) => r !== original),
      {
        ...original,
        effect: "lower",
        effectTag: "paywall",
        tags: ["paywall", "consent-wall"],
        listTags: [{ tag: "paywall", list: "bpc-paywalls", domain: "site5.com" }],
      },
    ],
  });
  vi.mocked(putDomainTags).mockImplementation(async (tags) => tags);
  await render();
  await openSiteMenu(6);
  const checkbox = () =>
    [...document.querySelectorAll<HTMLElement>('[role="menuitemcheckbox"]')].find((e) =>
      e.textContent?.startsWith("Paywall"),
    )!;
  expect(checkbox().textContent).toBe("Paywall");
  expect(menuExplanation()).toBe("Lowered by your Paywall tag · Originally #6 on this page");
  await act(async () => checkbox().click());
  expect(putDomainTags).toHaveBeenCalledWith({
    domain: "site5.com",
    tags: ["consent-wall"],
    dismissed: [],
  });
  expect(checkbox().getAttribute("aria-checked")).toBe("true");
  expect(checkbox().textContent).toContain("Bypass Paywalls");
  expect(menuExplanation()).toBe(
    "Lowered by Paywall (Bypass Paywalls) · Originally #6 on this page",
  );
  expect(container.textContent).toContain(
    "Removed your Paywall tag, but a list still tags site5.com",
  );
});
test.each([
  [undefined, false],
  [undefined, true],
  ["images", false],
  ["images", true],
] as const)("%s announces completely hidden pages (degraded: %s)", async (type, degraded) => {
  ruleResults();
  mocks.params.type = type;
  const response = {
    query: mocks.params.q,
    results: [],
    hidden: 3,
    next: "more",
    tookMs: 0,
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: degraded ? [{ provider: "Fixture", reason: "Timeout" }] : [],
  };
  const key = type ? imageSearchQuery(mocks.params).queryKey : searchQuery(mocks.params).queryKey;
  qc.setQueryData(key, type ? { pages: [response], pageParams: [""] } : response);
  await render();
  expect(container.textContent).toContain("Results were hidden by your site rules.");
  expect(container.textContent).toContain("3 results hidden by your site rules.");
  expect(container.textContent).not.toContain("Try fewer");
  if (type === "images") {
    const more = [...container.querySelectorAll<HTMLButtonElement>("button")].find((b) =>
      b.textContent?.includes("Show more"),
    );
    expect(more).toBeDefined();
    expect(fetchSearch).not.toHaveBeenCalled();
    await act(async () => more!.click());
    expect(fetchSearch).toHaveBeenCalledWith(
      { q: mocks.params.q, time: undefined, type: "images", page: "more" },
      expect.anything(),
    );
  }
});
test("metadata prioritizes reputation and keeps remaining tags accessible", async () => {
  ruleResults();
  const key = searchQuery(mocks.params).queryKey;
  const page = qc.getQueryData<SearchResponse>(key)!;
  qc.setQueryData(key, {
    ...page,
    results: [
      {
        ...page.results[0],
        tags: ["paywall", "consent-wall", "trusted"],
        effect: "raise",
        effectTag: "trusted",
      },
    ],
  });
  await render();
  expect(container.textContent).toContain("Paywall");
  expect(container.textContent).toContain("Cookie wall");
  expect(container.textContent).toContain("+1");
  const row = container.querySelector("[data-result]")!;
  expect(row.textContent).toMatch(/site0.com.*Raised.*Trusted.*Paywall.*\+1/);
  expect(row.querySelector(".sr-only")?.textContent).toBe("Cookie wall");
  expect(row.querySelector("[data-result-link]")?.textContent).toBe("Result 0");
  expect(row.querySelectorAll("svg:not([aria-hidden=true])")).toHaveLength(0);
  expect(row.textContent?.match(/Raised|Trusted/g)).toEqual(["Raised", "Trusted"]);
  await openSiteMenu(0);
  expect(
    [...document.querySelectorAll('[role="menuitemcheckbox"]')].map((e) => e.textContent),
  ).toEqual(["Paywall", "Cookie wall", "Unreliable", "Trusted"]);
});

test("blocking adjacent results from one site focuses the next surviving title", async () => {
  ruleResults();
  const key = searchQuery(mocks.params).queryKey;
  const page = qc.getQueryData<SearchResponse>(key)!;
  qc.setQueryData(key, {
    ...page,
    results: page.results.map((r, i) => (i < 2 ? { ...r, host: "same.com" } : r)),
  });
  vi.mocked(createDomainRule).mockImplementation(() => new Promise(() => {}));
  await render();
  await openSiteMenu(0);
  await act(async () =>
    [...document.querySelectorAll<HTMLElement>('[role="menuitemradio"]')]
      .find((e) => e.textContent === "Block")!
      .click(),
  );
  expect(container.querySelectorAll("[data-result]")).toHaveLength(5);
  expect(document.activeElement?.textContent).toBe("Result 2");
  await act(async () => {
    (document.activeElement as HTMLElement).blur();
    const current = qc.getQueryData<SearchResponse>(key)!;
    qc.setQueryData(key, { ...current, tookMs: 20 });
  });
  expect(document.activeElement).toBe(document.body);
});

test.each(["bakery ghent", "1+2", "100 USD to EUR"])(
  "Maps renders %s without AI, instant answers, time filter or pager",
  async (q) => {
    mocks.params = { q, type: "maps", ai: "1", time: "week" };
    qc.setQueryData(aiConfigQuery.queryKey, config);
    qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, currencyRates: true });
    qc.setQueryData(searchQuery({ q, type: "maps" }).queryKey, {
      hidden: 0,
      query: q,
      results: [
        {
          id: "p1",
          kind: "place",
          title: "Bakery",
          url: "https://openstreetmap.org/node/1",
          host: "openstreetmap.org",
          displayUrl: "",
          snippet: "",
          sources: [],
          place: { lat: 51, lon: 3, address: "Main Street 9" },
        },
      ],
      answers: [],
      corrections: [],
      suggestions: [],
      degraded: [],
      tookMs: 0,
      next: "ignored",
    });
    await render();
    expect(container.querySelector("[data-result-link]")?.textContent).toBe("Bakery");
    expect(container.querySelector('[aria-label="Time range"]')).toBeNull();
    expect(container.textContent).not.toContain("Next");
    expectNoPanel();
    expect(getRates).not.toHaveBeenCalled();
    expect(container.querySelector('[aria-label="Instant answer"]')).toBeNull();
  },
);

const placeResponse: SearchResponse = {
  hidden: 0,
  query: "bakery ghent",
  results: [
    {
      id: "p1",
      kind: "place",
      title: "Local bakery",
      url: "https://openstreetmap.org/node/1",
      host: "openstreetmap.org",
      displayUrl: "",
      snippet: "",
      sources: [],
      place: { lat: 51, lon: 3, address: "Main Street 9" },
    },
  ],
  answers: [],
  corrections: [],
  suggestions: [],
  degraded: [],
  tookMs: 0,
};
const emptyResponse: SearchResponse = { ...placeResponse, results: [] };

test.each([
  { q: "bakery ghent", off: false, ai: false, available: true, request: true },
  { q: "rust lifetimes", off: false, ai: false, available: true, request: false },
  { q: "bakery ghent", off: true, ai: false, available: true, request: false },
  { q: "bakery ghent", off: false, ai: true, available: true, request: false },
  { q: "bakery ghent", off: false, ai: false, available: false, request: false },
])("local card request conditions: %j", async ({ q, off, ai, available, request }) => {
  mocks.params = { q, ai: ai ? "1" : undefined };
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, placesInWeb: !off });
  qc.setQueryData(verticalsQuery.queryKey, available ? ["web", "images", "maps"] : ["web"]);
  qc.setQueryData(aiConfigQuery.queryKey, config);
  qc.setQueryData(searchQuery({ q }).queryKey, emptyResponse);
  vi.mocked(fetchSearch).mockResolvedValue(placeResponse);
  await act(async () => setTabHidden("maps", true));
  await render();
  const mapsCalls = vi.mocked(fetchSearch).mock.calls.filter(([p]) => p.type === "maps");
  expect(mapsCalls.length > 0).toBe(request);
  expect(container.querySelector('[aria-label="Places"]') !== null).toBe(request);
  if (request) {
    expect(container.textContent).toContain("Local bakery");
    expect(container.textContent).toContain("Directions");
    expect(container.querySelector('[aria-label="Places"] [data-result-link]')).toBeNull();
  }
});

test("empty lookup removes the reserved slot before web results arrive", async () => {
  mocks.params = { q: "bakery ghent" };
  qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
  qc.setQueryData(verticalsQuery.queryKey, ["web", "maps"]);
  let finishMaps!: (response: SearchResponse) => void;
  vi.mocked(fetchSearch).mockImplementation((p) =>
    p.type === "maps"
      ? new Promise((resolve) => {
          finishMaps = resolve;
        })
      : new Promise(() => {}),
  );
  await render();
  expect(container.querySelector('[aria-label="Places"]')?.className).toContain("h-56");
  expect(container.querySelector('[aria-label="Finding places"]')).not.toBeNull();
  await act(async () => finishMaps(emptyResponse));
  expect(container.querySelector('[aria-label="Places"]')).toBeNull();
  expect(container.textContent).not.toContain("No results for");
});

test("place layout times out without cancelling the Maps cache request", async () => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-11-16T12:00:00Z"));
  try {
    mocks.params = { q: "bakery ghent" };
    qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
    qc.setQueryData(verticalsQuery.queryKey, ["web", "maps"]);
    qc.setQueryData(searchQuery({ q: mocks.params.q }).queryKey, emptyResponse);
    let finishMaps!: (response: SearchResponse) => void;
    vi.mocked(fetchSearch).mockImplementation(
      () =>
        new Promise((resolve) => {
          finishMaps = resolve;
        }),
    );
    await render();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2499);
    });
    expect(container.querySelector('[aria-label="Places"]')).not.toBeNull();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
    });
    expect(container.querySelector('[aria-label="Places"]')).toBeNull();
    await act(async () => finishMaps(placeResponse));
    expect(qc.getQueryData(searchQuery({ q: mocks.params.q, type: "maps" }).queryKey)).toEqual(
      placeResponse,
    );
    expect(container.querySelector('[aria-label="Places"]')).toBeNull();
    mocks.params = { q: "bakery ghent", type: "maps" };
    await render();
    mocks.params = { q: "bakery ghent" };
    await render();
    expect(container.querySelector('[aria-label="Places"]')).not.toBeNull();
    expect(vi.mocked(fetchSearch).mock.calls.filter(([p]) => p.type === "maps")).toHaveLength(1);
  } finally {
    vi.useRealTimers();
  }
});

test("page two and unresolved preferences never start a Maps lookup", async () => {
  mocks.params = { q: "bakery ghent" };
  qc.setQueryData(verticalsQuery.queryKey, ["web", "maps"]);
  qc.setQueryData(searchQuery({ q: mocks.params.q }).queryKey, emptyResponse);
  await render();
  expect(vi.mocked(fetchSearch).mock.calls.filter(([p]) => p.type === "maps")).toHaveLength(0);
  await act(async () =>
    qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, placesInWeb: false }),
  );
  expect(vi.mocked(fetchSearch).mock.calls.filter(([p]) => p.type === "maps")).toHaveLength(0);
  mocks.params = { q: "bakery ghent", page: "second" };
  qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
  qc.setQueryData(searchQuery(mocks.params).queryKey, emptyResponse);
  await render();
  expect(vi.mocked(fetchSearch).mock.calls.filter(([p]) => p.type === "maps")).toHaveLength(0);
  expect(container.querySelector('[aria-label="Places"]')).toBeNull();
});

test("failed Maps lookup is silent and never retries", async () => {
  mocks.params = { q: "bakery ghent" };
  qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
  qc.setQueryData(verticalsQuery.queryKey, ["web", "maps"]);
  qc.setQueryData(searchQuery({ q: mocks.params.q }).queryKey, emptyResponse);
  vi.mocked(fetchSearch).mockRejectedValue(new Error("maps unavailable"));
  await render();
  expect(vi.mocked(fetchSearch).mock.calls.filter(([p]) => p.type === "maps")).toHaveLength(1);
  expect(container.querySelector('[aria-label="Places"]')).toBeNull();
  expect(container.textContent).not.toContain("maps unavailable");
  expectResults();
});

test("an old in-flight place lookup cannot populate a new query", async () => {
  mocks.params = { q: "bakery ghent" };
  qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
  qc.setQueryData(verticalsQuery.queryKey, ["web", "maps"]);
  qc.setQueryData(searchQuery(mocks.params).queryKey, emptyResponse);
  let finishOld!: (response: SearchResponse) => void;
  vi.mocked(fetchSearch).mockImplementation(
    () =>
      new Promise((resolve) => {
        finishOld = resolve;
      }),
  );
  await render();
  mocks.params = { q: "rust lifetimes" };
  qc.setQueryData(searchQuery(mocks.params).queryKey, emptyResponse);
  await render();
  await act(async () => finishOld(placeResponse));
  expect(container.querySelector('[aria-label="Places"]')).toBeNull();
  expect(container.textContent).not.toContain("Local bakery");
  expect(vi.mocked(fetchSearch).mock.calls.filter(([p]) => p.type === "maps")).toHaveLength(1);
});

test.each([undefined, "maps"] as const)(
  "home-area hint uses the reserved card or Maps empty state (%s)",
  async (type) => {
    mocks.params = { q: "pharmacy near me", type };
    qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
    qc.setQueryData(verticalsQuery.queryKey, ["web", "maps"]);
    qc.setQueryData(searchQuery({ q: mocks.params.q }).queryKey, emptyResponse);
    qc.setQueryData(searchQuery({ q: mocks.params.q, type: "maps" }).queryKey, {
      ...emptyResponse,
      hint: "home_area_required",
    });
    await render();
    expect(container.textContent).toContain("Set a home area");
    expect(container.querySelector('a[href*="settings"]')).not.toBeNull();
    if (!type)
      expect(container.querySelector('[aria-label="Places"]')?.className).toContain("h-56");
    expect(fetchSearch).not.toHaveBeenCalled();
  },
);

function placeRow(id: string, openingHours?: string) {
  return {
    ...placeResponse.results[0],
    id,
    title: id,
    place: { lat: 51, lon: 3, address: "Main Street 9", openingHours },
  };
}
const pharmacies: SearchResponse = {
  ...placeResponse,
  query: "pharmacy brussels",
  results: [
    placeRow("Holiday", "Mo-Fr 08:00-20:00; PH off"),
    placeRow("Late", "Mo-Fr 08:00-20:00"),
    placeRow("Early", "Mo-Fr 08:00-19:30"),
    placeRow("Unlisted"),
    placeRow("Night", "Su-Th 18:00-02:00"),
  ],
};
const sectionRows = (title: string) =>
  [...container.querySelectorAll("section")]
    .find((s) => s.querySelector("h2")?.textContent?.startsWith(title))
    ?.querySelectorAll("[data-result-link]");
const names = (rows?: NodeListOf<Element>) => [...(rows ?? [])].map((r) => r.textContent);

test("Open at groups loaded places by venue wall-clock time without another Maps request", async () => {
  // The device is nine hours ahead of the Brussels venue; only the URL's wall clock counts.
  vi.spyOn(Date.prototype, "getTimezoneOffset").mockReturnValue(-540);
  const q = "pharmacy brussels";
  mocks.params = { q, type: "maps" };
  qc.setQueryData(searchQuery({ q, type: "maps" }).queryKey, pharmacies);
  await render();
  expect(container.textContent).toContain("Open at…");
  expect(container.querySelectorAll("section")).toHaveLength(0);

  mocks.params = { q, type: "maps", openAt: "2026-11-16T19:30" };
  await render();
  const heading = container.querySelector("section h2")!;
  expect(heading.textContent).toBe("Open at 19:30 2");
  expect(names(sectionRows("Open at 19:30"))).toEqual(["Late", "Night"]);
  expect(names(sectionRows("Hours unknown"))).toEqual(["Holiday", "Unlisted"]);
  expect(container.textContent).toContain("Mon 08:00–20:00");
  expect(container.textContent).toContain("Mon 00:00–02:00, 18:00–02:00");
  expect(container.textContent).not.toMatch(/Open · closes|Closed · opens/);
  expect(container.textContent).toContain("1 closed place hidden.");
  expect(container.textContent).toContain("Open Mon 16 Nov");
  const unknown = sectionRows("Hours unknown")![1].closest("article")!;
  expect([...unknown.querySelectorAll("a")].some((a) => a.textContent === "Directions")).toBe(true);

  // Tuesday 01:00 is still Monday night's shift; the 08:00 openings are closed.
  mocks.params = { q, type: "maps", openAt: "2026-11-17T01:00" };
  await render();
  expect(names(sectionRows("Open at 01:00"))).toEqual(["Night"]);
  expect(container.textContent).toContain("2 closed places hidden.");

  const clear = [...container.querySelectorAll("button")].find(
    (b) => b.textContent === "Clear time filter",
  )!;
  await act(async () => clear.click());
  expect(document.activeElement?.textContent).toContain("Open Tue 17 Nov");
  expect(mocks.navigate).toHaveBeenLastCalledWith({
    to: "/search",
    search: { q, type: "maps", lang: undefined, openAt: undefined },
  });
  mocks.params = { q, type: "maps" };
  await render();
  expect(container.querySelectorAll("section")).toHaveLength(0);
  expect(names(container.querySelectorAll("[data-result-link]"))).toEqual(
    pharmacies.results.map((r) => r.title),
  );
  expect(fetchSearch).not.toHaveBeenCalled();
});

test.each([
  {
    name: "all closed",
    results: [placeRow("A", "Mo-Fr 08:00-12:00"), placeRow("B", "Sa off")],
    text: "No listed places are open at this time",
    rows: [] as string[],
  },
  {
    name: "all unknown",
    results: [placeRow("A"), placeRow("B", "Mo-Fr 08:00-20:00; PH off")],
    text: "Hours unknown 2",
    rows: ["A", "B"],
  },
])("Open at with $name places", async ({ results, text, rows }) => {
  const q = "pharmacy brussels";
  mocks.params = { q, type: "maps", openAt: "2026-11-16T19:30" };
  qc.setQueryData(searchQuery({ q, type: "maps" }).queryKey, { ...pharmacies, results });
  await render();
  expect(container.textContent).toContain(text);
  expect(names(container.querySelectorAll("[data-result-link]"))).toEqual(rows);
  expect(container.textContent.includes("2 closed places hidden.")).toBe(rows.length === 0);
  expect(
    [...container.querySelectorAll("button")].some((b) => b.textContent === "Clear time filter"),
  ).toBe(rows.length === 0);
});

test("Open at never groups another vertical's placeholder rows while Maps loads", async () => {
  const q = "pharmacy brussels";
  mocks.params = { q };
  qc.setQueryData(searchQuery({ q }).queryKey, {
    ...emptyResponse,
    results: [{ ...placeResponse.results[0], kind: "web", place: undefined, title: "Web row" }],
  });
  await render();
  vi.mocked(fetchSearch).mockReturnValue(new Promise(() => {}));
  mocks.params = { q, type: "maps", openAt: "2026-11-16T19:30" };
  await render();
  expect(container.querySelectorAll("main section")).toHaveLength(0);
  expect(container.textContent).not.toContain("Hours unknown");
  expect(container.textContent).toContain("Open Mon 16 Nov");
  mocks.params = { q, type: "maps" };
  await render();
  expect(container.textContent).not.toContain("Open at…");
});

test.each([
  { name: "no places", response: emptyResponse, text: "No places found" },
  {
    name: "home area required",
    response: { ...emptyResponse, hint: "home_area_required" },
    text: "Set a home area",
  },
  {
    name: "provider failure",
    response: { ...emptyResponse, degraded: [{ provider: "searxng", reason: "timeout" }] },
    text: "Sources didn't respond",
  },
])("Open at keeps the ordinary Maps $name state", async ({ response, text }) => {
  const q = "pharmacy near me";
  mocks.params = { q, type: "maps", openAt: "2026-11-16T19:30" };
  qc.setQueryData(searchQuery({ q, type: "maps" }).queryKey, response as SearchResponse);
  await render();
  expect(container.textContent).toContain(text);
  expect(container.textContent).not.toContain("No listed places are open");
  expect(container.textContent).toContain("Open Mon 16 Nov");
});

test.each([1, 3])("distance metadata appears in the %s-place card", async (count) => {
  mocks.params = { q: "bakery ghent" };
  qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
  qc.setQueryData(verticalsQuery.queryKey, ["web", "maps"]);
  qc.setQueryData(searchQuery(mocks.params).queryKey, emptyResponse);
  qc.setQueryData(searchQuery({ q: mocks.params.q, type: "maps" }).queryKey, {
    ...placeResponse,
    results: Array.from({ length: count }, (_, i) => ({
      ...placeResponse.results[0],
      id: String(i),
      place: { ...placeResponse.results[0].place!, distanceM: 850 },
    })),
  });
  await render();
  expect(container.querySelector('[aria-label="Places"]')?.textContent).toContain("850 m");
});

test("article paywall checks never block results, label only matching rows, and explain on activation", async () => {
  mocks.params = { q: "investigation", type: "news" };
  qc.setQueryData(aiConfigQuery.queryKey, { ...config, enabled: false });
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, articlePaywallCheck: "news" });
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: "investigation",
    results: [
      {
        id: "r1",
        kind: "web",
        title: "Subscriber investigation",
        url: "https://news.example/investigation",
        host: "news.example",
        displayUrl: "news.example/investigation",
        snippet: "Deep dive",
        sources: [{ provider: "searxng" }],
        paywallCheck: "handle-restricted",
      },
      {
        id: "r2",
        kind: "web",
        title: "Free weather report",
        url: "https://news.example/weather",
        host: "news.example",
        displayUrl: "news.example/weather",
        snippet: "Sunny",
        sources: [{ provider: "searxng" }],
        paywallCheck: "handle-free",
      },
      {
        id: "r3",
        kind: "web",
        title: "Already tagged paywall",
        url: "https://ft.example/story",
        host: "ft.example",
        displayUrl: "ft.example/story",
        snippet: "Markets",
        sources: [{ provider: "searxng" }],
        tags: ["paywall"],
        paywallCheck: "handle-restricted",
      },
    ],
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 5,
  } satisfies SearchResponse);

  let finish!: (res: { restricted: string[] }) => void;
  vi.mocked(checkPaywalls).mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        finish = resolve;
      }),
  );

  await render();
  // Results are usable immediately while the check is pending, with no label.
  const rows = () => [...container.querySelectorAll("article[data-result]")];
  expect(rows()).toHaveLength(3);
  expect(rows()[0].querySelector("a[data-result-link]")?.textContent).toBe(
    "Subscriber investigation",
  );
  expect(container.textContent).not.toContain("Restricted access");
  expect(checkPaywalls).toHaveBeenCalledWith(
    ["handle-restricted", "handle-free"],
    expect.any(AbortSignal),
  );

  await act(async () => finish({ restricted: ["handle-restricted"] }));
  expect(rows()[0].textContent).toContain("Restricted access");
  expect(rows()[1].textContent).not.toContain("Restricted access");
  // Never duplicate alongside an existing Paywall tag.
  expect(rows()[2].textContent).toContain("Paywall");
  expect(rows()[2].textContent).not.toContain("Restricted access");

  // Activating the label opens its keyboard/touch accessible explanation dialog.
  const trigger = [...rows()[0].querySelectorAll<HTMLButtonElement>("button")].find(
    (b) => b.textContent === "Restricted access",
  )!;
  expect(trigger.className).not.toContain("focus-visible:outline-none");
  expect(trigger.className).toContain("pointer-coarse:before:h-11");
  expect(rows()[0].querySelector(".flex-nowrap")).not.toBeNull();
  await act(async () => trigger.click());
  const popup = document.querySelector('[aria-label="Restricted access"]');
  expect(popup).not.toBeNull();
  expect(popup?.getAttribute("aria-describedby")).toBeTruthy();
  expect(popup?.textContent).toContain(
    "The publisher marks all or part of this article as restricted.",
  );

  // Back/remount with the same handles reuses browser cache without a second POST.
  await act(async () => root.unmount());
  root = createRoot(container);
  await render();
  expect(checkPaywalls).toHaveBeenCalledTimes(1);
  expect(rows()[0].textContent).toContain("Restricted access");
});

test("site rule edits cancel in-flight paywall checks and wait for refreshed handles", async () => {
  mocks.params = { q: "policy edit", type: "news" };
  qc.setQueryData(aiConfigQuery.queryKey, { ...config, enabled: false });
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, articlePaywallCheck: "news" });
  qc.setQueryData(["domain-rules"], []);
  qc.setQueryData(["domain-tags"], []);
  const initialPage: SearchResponse = {
    query: "policy edit",
    results: [
      {
        id: "e1",
        kind: "web",
        title: "Edited paper",
        url: "https://paper.example/story",
        host: "paper.example",
        displayUrl: "paper.example/story",
        snippet: "",
        sources: [{ provider: "searxng" }],
        paywallCheck: "h-old",
      },
    ],
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 1,
  };
  qc.setQueryData(searchQuery(mocks.params).queryKey, initialPage);

  let oldSignal!: AbortSignal;
  vi.mocked(checkPaywalls).mockImplementationOnce(
    (_handles, signal) =>
      new Promise(() => {
        oldSignal = signal!;
      }),
  );
  let resolveSearch!: (r: SearchResponse) => void;
  vi.mocked(fetchSearch).mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        resolveSearch = resolve;
      }),
  );
  vi.mocked(putDomainTags).mockResolvedValueOnce({
    domain: "paper.example",
    tags: ["trusted"],
    dismissed: [],
  });

  await render();
  expect(checkPaywalls).toHaveBeenCalledTimes(1);

  // Open site menu and toggle Trusted tag: must abort in-flight check and NOT
  // fire a second check with stale "h-old" while /api/search is refreshing.
  await act(async () => {
    container.querySelector<HTMLButtonElement>('[data-site-menu="paper.example"]')!.click();
  });
  const trustedItem = [...document.querySelectorAll<HTMLElement>('[role="menuitemcheckbox"]')].find(
    (el) => el.textContent?.includes("Trusted"),
  )!;
  await act(async () => trustedItem.click());
  expect(oldSignal.aborted).toBe(true);
  expect(checkPaywalls).toHaveBeenCalledTimes(1);

  // Once refreshed search arrives with new handle, check runs once with the fresh handle.
  vi.mocked(checkPaywalls).mockResolvedValueOnce({ restricted: ["h-new"] });
  await act(async () =>
    resolveSearch({
      ...initialPage,
      results: [{ ...initialPage.results[0], tags: ["trusted"], paywallCheck: "h-new" }],
    }),
  );
  expect(checkPaywalls).toHaveBeenCalledTimes(2);
  expect(checkPaywalls).toHaveBeenLastCalledWith(["h-new"], expect.any(AbortSignal));
  expect(container.textContent).toContain("Restricted access");

  // A subsequent site-rule edit whose background search refresh FAILS must not
  // replay the stale "h-new" handle.
  vi.mocked(putDomainTags).mockResolvedValueOnce({
    domain: "paper.example",
    tags: [],
    dismissed: [],
  });
  vi.mocked(fetchSearch).mockRejectedValueOnce(new ApiError(502, "upstream_unavailable", "down"));
  const trustedAgain = [
    ...document.querySelectorAll<HTMLElement>('[role="menuitemcheckbox"]'),
  ].find((el) => el.textContent?.includes("Trusted"))!;
  await act(async () => trustedAgain.click());
  expect(fetchSearch).toHaveBeenCalledTimes(2);
  expect(checkPaywalls).toHaveBeenCalledTimes(2);
});

test("crowded rows fold extra tags into +N so Restricted access stays unclipped", async () => {
  mocks.params = { q: "crowded", type: "news" };
  qc.setQueryData(aiConfigQuery.queryKey, { ...config, enabled: false });
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, articlePaywallCheck: "news" });
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: "crowded",
    results: [
      {
        id: "c1",
        kind: "web",
        title: "Ranked crowded story",
        url: "https://crowded.example/1",
        host: "crowded.example",
        displayUrl: "crowded.example/1",
        snippet: "",
        published: "2026-10-12T10:00:00Z",
        effect: "lower",
        tags: ["unreliable", "consent-wall"],
        sources: [{ provider: "searxng", engines: ["a", "b"] }],
        paywallCheck: "h-c1",
      },
      {
        id: "c2",
        kind: "web",
        title: "Unranked two-tag story",
        url: "https://crowded2.example/2",
        host: "crowded2.example",
        displayUrl: "crowded2.example/2",
        snippet: "",
        published: "2026-10-12T10:00:00Z",
        tags: ["unreliable", "consent-wall"],
        sources: [{ provider: "searxng", engines: ["a", "b"] }],
        paywallCheck: "h-c2",
      },
    ],
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 1,
  });
  vi.mocked(checkPaywalls).mockResolvedValueOnce({ restricted: ["h-c1", "h-c2"] });
  await render();

  const rows = [...container.querySelectorAll("article[data-result]")];
  // Ranked row keeps its icon while hiding the rank word on <640px and folding both tags into +2.
  expect(rows[0].textContent).toContain("Lowered");
  expect(rows[0].querySelector(".max-sm\\:sr-only")?.textContent).toBe("Lowered");
  expect(rows[0].textContent).toContain("+2");
  expect(rows[0].querySelector(".sr-only:not(.max-sm\\:sr-only)")?.textContent).toBe(
    "Unreliable, Cookie wall",
  );
  expect(rows[0].textContent).toContain("2026");
  expect(rows[0].textContent).toContain("2 sources");
  expect(rows[0].textContent).toContain("Restricted access");

  // Unranked crowded News row with date & 2 sources keeps 1 tag on desktop, folds all tags into +2 on <640px.
  expect(rows[1].textContent).toContain("Unreliable");
  expect(rows[1].querySelector(".max-sm\\:hidden")?.textContent).toContain("Unreliable");
  expect(rows[1].querySelector(".sm\\:hidden")?.textContent).toContain("+2");
  expect(rows[1].querySelector(".sm\\:hidden .sr-only")?.textContent).toBe(
    "Unreliable, Cookie wall",
  );
  expect(rows[1].textContent).toContain("2026");
  expect(rows[1].textContent).toContain("2 sources");
  expect(rows[1].textContent).toContain("Restricted access");
});

test("navigating away or disabling paywall checks cancels work and ignores late responses", async () => {
  mocks.params = { q: "first story" };
  qc.setQueryData(aiConfigQuery.queryKey, { ...config, enabled: false });
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, articlePaywallCheck: "web_and_news" });
  const makePage = (id: string, title: string, handle: string): SearchResponse => ({
    query: title,
    results: [
      {
        id,
        kind: "web",
        title,
        url: `https://news.example/${id}`,
        host: "news.example",
        displayUrl: `news.example/${id}`,
        snippet: "",
        sources: [{ provider: "searxng" }],
        paywallCheck: handle,
      },
    ],
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 1,
  });
  qc.setQueryData(searchQuery(mocks.params).queryKey, makePage("a", "First", "h-first"));

  let firstSignal!: AbortSignal;
  let resolveFirst!: (res: { restricted: string[] }) => void;
  vi.mocked(checkPaywalls)
    .mockImplementationOnce(
      (_handles, signal) =>
        new Promise((resolve) => {
          firstSignal = signal!;
          resolveFirst = resolve;
        }),
    )
    .mockImplementationOnce(() => new Promise(() => {}));

  await render();
  expect(checkPaywalls).toHaveBeenCalledTimes(1);

  // Navigate to a new search before the first check resolves.
  mocks.params = { q: "second story" };
  qc.setQueryData(searchQuery(mocks.params).queryKey, makePage("b", "Second", "h-second"));
  await render();
  expect(firstSignal.aborted).toBe(true);

  await act(async () => resolveFirst({ restricted: ["h-first"] }));
  expect(container.textContent).not.toContain("Restricted access");

  // Switching the pref off clears findings and prevents new checks.
  await act(async () => {
    qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, articlePaywallCheck: "off" });
  });
  await render();
  expect(container.textContent).not.toContain("Restricted access");
  const callsBeforeOff = vi.mocked(checkPaywalls).mock.calls.length;
  mocks.params = { q: "third story" };
  qc.setQueryData(searchQuery(mocks.params).queryKey, makePage("c", "Third", "h-third"));
  await render();
  expect(checkPaywalls).toHaveBeenCalledTimes(callsBeforeOff);
});

test("failed paywall check keeps search usable and news-only skips Web", async () => {
  mocks.params = { q: "web query" };
  qc.setQueryData(aiConfigQuery.queryKey, { ...config, enabled: false });
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, articlePaywallCheck: "news" });
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: "web query",
    results: [
      {
        id: "w1",
        kind: "web",
        title: "Web link",
        url: "https://news.example/web",
        host: "news.example",
        displayUrl: "news.example/web",
        snippet: "",
        sources: [{ provider: "searxng" }],
        paywallCheck: "h-web",
      },
    ],
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 1,
  });
  await render();
  expect(checkPaywalls).not.toHaveBeenCalled();

  // Failure on News leaves the page usable with no error alert.
  mocks.params = { q: "news query", type: "news" };
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: "news query",
    results: [
      {
        id: "n1",
        kind: "web",
        title: "News link",
        url: "https://news.example/news",
        host: "news.example",
        displayUrl: "news.example/news",
        snippet: "",
        sources: [{ provider: "searxng" }],
        paywallCheck: "h-news",
      },
    ],
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 1,
  });
  vi.mocked(checkPaywalls).mockRejectedValueOnce(new ApiError(500, "internal", "boom"));
  await render();
  expect(checkPaywalls).toHaveBeenCalledTimes(1);
  expect(container.querySelector('[role="alert"]')).toBeNull();
  expect(container.textContent).toContain("News link");
  expect(container.textContent).not.toContain("Restricted access");

  // A failed background search refresh must not replay the failed paywall check.
  vi.mocked(fetchSearch).mockRejectedValueOnce(new ApiError(502, "upstream_unavailable", "down"));
  await act(async () => {
    await qc.refetchQueries({ queryKey: searchQuery(mocks.params).queryKey });
  });
  expect(checkPaywalls).toHaveBeenCalledTimes(1);
});

test("site menu matches canonical rules and tags for trailing-dot and IDNA hosts", async () => {
  mocks.params = { q: "canonical host" };
  qc.setQueryData(aiConfigQuery.queryKey, { ...config, enabled: false });
  qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
  qc.setQueryData(
    ["domain-rules"],
    [
      { id: 11, domain: "paper.example", action: "raise", createdAt: "" },
      { id: 12, domain: "xn--bcher-kva.example", action: "lower", createdAt: "" },
    ],
  );
  qc.setQueryData(
    ["domain-tags"],
    [
      { domain: "paper.example", tags: ["paywall"], dismissed: [] },
      { domain: "xn--bcher-kva.example", tags: ["trusted"], dismissed: [] },
    ],
  );
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: "canonical host",
    results: [
      {
        id: "dot1",
        kind: "web",
        title: "Trailing dot story",
        url: "https://paper.example./story",
        host: "paper.example.",
        displayUrl: "paper.example./story",
        snippet: "",
        effect: "raise",
        rule: "raise",
        tags: ["paywall"],
        sources: [{ provider: "searxng" }],
      },
      {
        id: "idn1",
        kind: "web",
        title: "Unicode host story",
        url: "https://bücher.example/story",
        host: "bücher.example",
        displayUrl: "bücher.example/story",
        snippet: "",
        effect: "lower",
        rule: "lower",
        tags: ["trusted"],
        sources: [{ provider: "searxng" }],
      },
    ],
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 1,
  });
  await render();

  // Trailing-dot host: menu shows Raise checked, Remove rule present (and deletes ID 11),
  // and Paywall checked as its own tag rather than Inherited.
  const dotTrigger = container.querySelector<HTMLButtonElement>(
    '[data-site-menu="paper.example."]',
  )!;
  await act(async () => dotTrigger.click());
  const raiseItem = [...document.querySelectorAll<HTMLElement>('[role="menuitemradio"]')].find(
    (el) => el.textContent?.includes("Raise"),
  )!;
  expect(raiseItem.getAttribute("aria-checked")).toBe("true");
  const paywallBox = [...document.querySelectorAll<HTMLElement>('[role="menuitemcheckbox"]')].find(
    (el) => el.textContent?.includes("Paywall"),
  )!;
  expect(paywallBox.getAttribute("aria-checked")).toBe("true");
  expect(document.body.textContent).not.toContain("Inherited:");
  const removeBtn = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find(
    (el) => el.textContent === "Remove rule",
  )!;
  expect(removeBtn).toBeDefined();

  vi.mocked(deleteDomainRule).mockResolvedValueOnce(undefined);
  await act(async () => removeBtn.click());
  expect(deleteDomainRule).toHaveBeenCalledWith(11);

  // IDNA host: menu shows Lower checked, Remove rule present (and deletes ID 12),
  // Trusted checked as own tag.
  const idnTrigger = container.querySelector<HTMLButtonElement>(
    '[data-site-menu="bücher.example"]',
  )!;
  await act(async () => idnTrigger.click());
  const lowerItem = [...document.querySelectorAll<HTMLElement>('[role="menuitemradio"]')].find(
    (el) => el.textContent?.includes("Lower"),
  )!;
  expect(lowerItem.getAttribute("aria-checked")).toBe("true");
  const trustedBox = [...document.querySelectorAll<HTMLElement>('[role="menuitemcheckbox"]')].find(
    (el) => el.textContent?.includes("Trusted"),
  )!;
  expect(trustedBox.getAttribute("aria-checked")).toBe("true");
  expect(document.body.textContent).not.toContain("Inherited:");
  const removeIdnBtn = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find(
    (el) => el.textContent === "Remove rule",
  )!;
  expect(removeIdnBtn).toBeDefined();

  vi.mocked(deleteDomainRule).mockResolvedValueOnce(undefined);
  await act(async () => removeIdnBtn.click());
  expect(deleteDomainRule).toHaveBeenCalledWith(12);
});

test("open /search tab never replays Profile A's query under Profile B after a cross-tab switch", async () => {
  mocks.params = { q: "profile-a-private-query" };
  vi.mocked(fetchSearch).mockClear();
  qc.setQueryData(authSessionQuery.queryKey, {
    authMode: "key",
    authenticated: true,
    profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
  });
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: "profile-a-private-query",
    results: [
      {
        id: "1",
        kind: "web",
        url: "https://a.example",
        displayUrl: "a.example",
        title: "Hit A",
        snippet: "",
        host: "a.example",
        sources: [],
      },
    ],
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 1,
  });

  await render();
  expect(container.textContent).toContain("Hit A");
  vi.mocked(fetchSearch).mockClear();

  // Cross-tab switch clears profile caches and switches session to Profile B.
  await act(async () => {
    qc.removeQueries({ predicate: (q) => q.queryKey[0] !== "auth" });
    qc.setQueryData(authSessionQuery.queryKey, {
      authMode: "key",
      authenticated: true,
      profileId: "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
    });
  });

  expect(container.textContent).toContain("Session changed");
  expect(container.textContent).not.toContain("Hit A");
  expect(fetchSearch).not.toHaveBeenCalled();
});

test("Back to a /search entry created by Profile A never replays its query under Profile B", async () => {
  mocks.params = { q: "profile-a-history-query" };
  qc.setQueryData(authSessionQuery.queryKey, {
    authMode: "key",
    authenticated: true,
    profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
  });
  await render();
  // Mounting under A stamps the current history entry with its owner.
  expect((window.history.state as { zeProfile?: string } | null)?.zeProfile).toBe(
    "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
  );
  await act(async () => root.unmount());

  // Another tab switched to Profile B; Back remounts the page on A's entry.
  root = createRoot(container);
  qc.clear();
  vi.mocked(fetchSearch).mockClear();
  qc.setQueryData(authSessionQuery.queryKey, {
    authMode: "key",
    authenticated: true,
    profileId: "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
  });
  mocks.historyState = { zeProfile: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa" };
  await render();

  expect(container.textContent).toContain("Session changed");
  expect(fetchSearch).not.toHaveBeenCalled();
  expect((window.history.state as { zeProfile?: string } | null)?.zeProfile).toBe(
    "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
  );
});

test("a Profile A entry seen as Profile B drops its _p-bound boot prefetch", async () => {
  mocks.params = { q: "cats" };
  qc.setQueryData(authSessionQuery.queryKey, {
    authMode: "key",
    authenticated: true,
    profileId: "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
  });
  mocks.historyState = { zeProfile: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa" };
  window.__zeBoot = {
    search: "?q=cats&_p=prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
    res: Promise.resolve(new Response(null, { status: 409 })),
  };
  await render();
  expect(container.textContent).toContain("Session changed");
  // Otherwise B's next deliberate search for "cats" would adopt it and fail.
  expect(window.__zeBoot).toBeUndefined();
});

test("signing in as Profile B from a signed-out Profile A entry goes home instead of resuming A's search", async () => {
  mocks.params = { q: "profile-a-signed-out-query" };
  window.history.replaceState(null, "", "/search?q=profile-a-signed-out-query");
  mocks.historyState = { zeProfile: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa" };
  qc.setQueryData(authSessionQuery.queryKey, { authMode: "key", authenticated: false });
  const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(
    new Response(
      JSON.stringify({
        authMode: "key",
        authenticated: true,
        profileId: "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
      }),
      { status: 200, headers: { "Content-Type": "application/json" } },
    ),
  );
  try {
    await render();
    const input = container.querySelector<HTMLInputElement>('input[type="password"]')!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(
        input,
        "K".repeat(43),
      );
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => {
      input.closest("form")!.requestSubmit();
    });
    await act(async () => {
      await new Promise((r) => setTimeout(r, 0));
    });
    expect(fetchSpy).toHaveBeenCalledWith("/api/auth/login", expect.anything());
    expect(mocks.navigate).toHaveBeenCalledWith({ to: "/", replace: true });
    expect(fetchSearch).not.toHaveBeenCalled();
  } finally {
    fetchSpy.mockRestore();
    window.history.replaceState(null, "", "/");
  }
});

test("stripping _p moves the profile binding into history state before the session loads", async () => {
  window.history.replaceState(null, "", "/search?q=cats&_p=prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");
  qc.removeQueries({ queryKey: authSessionQuery.queryKey });
  try {
    await render();
    expect(window.location.search).toBe("?q=cats");
    expect((window.history.state as { zeProfile?: string } | null)?.zeProfile).toBe(
      "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
    );
  } finally {
    window.history.replaceState(null, "", "/");
  }
});

test.each([
  {
    name: "signed-out key mode",
    session: { authMode: "key", authenticated: false },
  },
  {
    name: "signed-in key mode",
    session: {
      authMode: "key",
      authenticated: true,
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
    },
  },
  {
    name: "confirmed none mode",
    session: { authMode: "none", authenticated: true },
  },
])(
  "Search shows a connection error and delays queries until retry resolves ($name)",
  async ({ session }) => {
    mocks.params = { q: "cats" };
    qc.clear();
    vi.mocked(getAuthSession)
      .mockRejectedValueOnce(
        new ApiError(0, "network", "Can't reach ze-search. Check your connection and try again."),
      )
      .mockResolvedValueOnce(session);
    vi.mocked(fetchSearch).mockResolvedValue({
      query: "cats",
      results: [
        {
          id: "1",
          kind: "web",
          title: "Cats result",
          url: "https://cats.example",
          host: "cats.example",
          displayUrl: "cats.example",
          snippet: "About cats",
          sources: [],
        },
      ],
      answers: [],
      corrections: [],
      suggestions: [],
      degraded: [],
      hidden: 0,
      tookMs: 5,
    });

    await render();
    await act(async () => {
      await new Promise((r) => setTimeout(r, 0));
    });

    expect(container.querySelector('[role="alert"]')?.textContent).toContain(
      "Couldn't connect to ze-search",
    );
    expect(fetchSearch).not.toHaveBeenCalled();
    expect(getAIConfig).not.toHaveBeenCalled();
    expect(getAIStatus).not.toHaveBeenCalled();
    expect(getPrefs).not.toHaveBeenCalled();

    const retryBtn = [...container.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("Try again"),
    )!;
    expect(retryBtn).toBeTruthy();

    await act(async () => {
      retryBtn.click();
    });
    await act(async () => {
      await new Promise((r) => setTimeout(r, 0));
    });

    if (session.authMode === "key" && !session.authenticated) {
      expect(container.textContent).toContain("Private search profiles");
      expect(fetchSearch).not.toHaveBeenCalled();
      expect(getAIConfig).not.toHaveBeenCalled();
      expect(getPrefs).not.toHaveBeenCalled();
    } else if (session.authMode === "key" && session.authenticated) {
      expect(container.textContent).toContain("Cats result");
      expect(fetchSearch).toHaveBeenCalledTimes(1);
      expect(getAIStatus).toHaveBeenCalled();
      expect(getAIConfig).not.toHaveBeenCalled();
      expect(getPrefs).toHaveBeenCalled();
    } else {
      expect(container.textContent).toContain("Cats result");
      expect(fetchSearch).toHaveBeenCalledTimes(1);
      expect(getAIConfig).toHaveBeenCalled();
      expect(getAIStatus).not.toHaveBeenCalled();
      expect(getPrefs).toHaveBeenCalled();
    }
  },
);

test.each([undefined, "news", "images", "videos", "maps"] as const)(
  "results language selector renders on %s, keeps option order, and navigates without mutating prefs",
  async (vertical) => {
    const setItemSpy = vi.spyOn(Storage.prototype, "setItem");
    try {
      mocks.params = {
        q: "coffee",
        type: vertical,
        time: vertical === "maps" ? "week" : "week",
        page: vertical === "images" || vertical === "videos" ? undefined : "p2",
        lens: vertical === "maps" ? undefined : "3",
        img: vertical === "images" ? "0" : undefined,
        ip: vertical === "images" ? "0" : undefined,
      };
      qc.setQueryData(verticalsQuery.queryKey, ["web", "news", "images", "videos", "maps"]);
      qc.setQueryData(lensesQuery.queryKey, [{ id: 3, name: "Docs", domains: ["example.com"] }]);
      const emptyRes: SearchResponse = {
        query: "coffee",
        results: [],
        answers: [],
        corrections: [],
        suggestions: [],
        degraded: [],
        hidden: 0,
        tookMs: 0,
      };
      if (vertical === "images") {
        qc.setQueryData(imageSearchQuery(mocks.params).queryKey, {
          pages: [emptyRes],
          pageParams: [""],
        });
      } else if (vertical === "videos") {
        qc.setQueryData(videoSearchQuery(mocks.params).queryKey, {
          pages: [emptyRes],
          pageParams: [""],
        });
      } else {
        qc.setQueryData(searchQuery(mocks.params).queryKey, emptyRes);
      }

      const expectedLens = vertical === undefined || vertical === "images" ? "3" : undefined;
      const langTrigger = () =>
        container.querySelector<HTMLButtonElement>('[aria-label="Results language"]')!;

      // While prefs haven't resolved yet, the first option shows "Use my default".
      await render();
      expect(langTrigger()).not.toBeNull();
      await act(async () => langTrigger().click());
      expect(document.querySelector('[role="option"]')?.textContent).toBe("Use my default");
      await act(async () => langTrigger().click());

      // With saved pref "fr", closed trigger reads "Français (default)" and lists shared options.
      qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, language: "fr" });
      await render();
      expect(langTrigger().textContent).toContain("Français");
      expect(langTrigger().textContent).toContain("(default)");
      await act(async () => langTrigger().click());
      const options = [...document.querySelectorAll<HTMLElement>('[role="option"]')];
      expect(options.map((o) => o.textContent)).toEqual([
        "Use my default (Français)",
        "Automatic",
        "All languages",
        "English",
        "Français",
        "Nederlands",
        "Deutsch",
        "Español",
        "Italiano",
        "Português",
        "日本語",
      ]);

      // Selecting Nederlands pushes a history entry, resets page/viewer, preserves q/type/lens/compatible time.
      await act(async () => options.find((o) => o.textContent === "Nederlands")!.click());
      expect(mocks.navigate).toHaveBeenLastCalledWith({
        to: "/search",
        search: {
          q: "coffee",
          time: vertical === "maps" ? undefined : "week",
          type: vertical,
          lens: expectedLens,
          lang: "nl",
        },
      });

      // Selecting Français even when pref is already "fr" still writes lang=fr explicitly.
      await act(async () => langTrigger().click());
      const frOpt = [...document.querySelectorAll<HTMLElement>('[role="option"]')].find(
        (o) => o.textContent === "Français",
      )!;
      await act(async () => frOpt.click());
      expect(mocks.navigate).toHaveBeenLastCalledWith({
        to: "/search",
        search: {
          q: "coffee",
          time: vertical === "maps" ? undefined : "week",
          type: vertical,
          lens: expectedLens,
          lang: "fr",
        },
      });

      // When override is active, trigger shows Nederlands without "(default)" and clearing removes lang.
      mocks.params = { ...mocks.params, lang: "nl" };
      if (vertical === "images") {
        qc.setQueryData(imageSearchQuery(mocks.params).queryKey, {
          pages: [emptyRes],
          pageParams: [""],
        });
      } else if (vertical === "videos") {
        qc.setQueryData(videoSearchQuery(mocks.params).queryKey, {
          pages: [emptyRes],
          pageParams: [""],
        });
      } else {
        qc.setQueryData(searchQuery(mocks.params).queryKey, emptyRes);
      }
      await render();
      expect(langTrigger().textContent).toBe("Nederlands");
      await act(async () => langTrigger().click());
      const defaultOpt = [...document.querySelectorAll<HTMLElement>('[role="option"]')].find(
        (o) => o.textContent === "Use my default (Français)",
      )!;
      await act(async () => defaultOpt.click());
      expect(mocks.navigate).toHaveBeenLastCalledWith({
        to: "/search",
        search: {
          q: "coffee",
          time: vertical === "maps" ? undefined : "week",
          type: vertical,
          lens: expectedLens,
          lang: undefined,
        },
      });
      expect(putPrefs).not.toHaveBeenCalled();
      expect(setItemSpy).not.toHaveBeenCalled();
    } finally {
      setItemSpy.mockRestore();
    }
  },
);

test("language override is preserved across tabs, pager, maps, corrections, suggestions, and viewer/limit state", async () => {
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, language: "fr" });
  qc.setQueryData(verticalsQuery.queryKey, ["web", "news", "images", "videos", "maps"]);
  qc.setQueryData(lensesQuery.queryKey, [{ id: 3, name: "Docs", domains: ["example.com"] }]);
  mocks.params = { q: "bakery", time: "week", lens: "3", lang: "nl" };
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: "bakery",
    results: [
      {
        id: "r1",
        kind: "web",
        title: "Result 1",
        url: "https://example.com/1",
        host: "example.com",
        displayUrl: "example.com/1",
        snippet: "snippet",
        sources: [],
      },
    ],
    answers: [],
    corrections: ["bakeries"],
    suggestions: ["bakery ghent"],
    degraded: [],
    hidden: 0,
    next: "cursor-2",
    tookMs: 5,
  });
  qc.setQueryData(searchQuery({ q: "bakery", type: "maps", lang: "nl" }).queryKey, placeResponse);

  await render();
  const hrefFor = (label: string) =>
    [...container.querySelectorAll("a")]
      .find((a) => a.textContent?.includes(label))
      ?.getAttribute("href");

  expect(hrefFor("News")).toContain("lang=nl");
  expect(hrefFor("Images")).toContain("lang=nl");
  expect(hrefFor("Videos")).toContain("lang=nl");
  expect(hrefFor("Maps")).toContain("lang=nl");
  expect(container.querySelector('a[rel="next"]')?.getAttribute("href")).toContain("lang=nl");
  expect(hrefFor("bakeries")).toContain("lang=nl");
  expect(hrefFor("bakery ghent")).toContain("lang=nl");
  expect(hrefFor("Search all sites")).toContain("lang=nl");

  // Lens empty state offers "Use my default language" link stripping only lang.
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: "bakery",
    results: [],
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 5,
  });
  await render();
  expect(hrefFor("Use my default language")).toBe("/search?q=bakery&time=week&lens=3");

  // Unlensed local search preserves lang on PlacesCard "More places".
  mocks.params = { q: "bakery ghent", lang: "nl" };
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: "bakery ghent",
    results: [
      {
        id: "r2",
        kind: "web",
        title: "Bakery Ghent",
        url: "https://example.com/2",
        host: "example.com",
        displayUrl: "example.com/2",
        snippet: "snippet",
        sources: [],
      },
    ],
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 5,
  });
  qc.setQueryData(
    searchQuery({ q: "bakery ghent", type: "maps", lang: "nl" }).queryKey,
    placeResponse,
  );
  await render();
  expect(hrefFor("More places")).toContain("lang=nl");

  // Maps empty state offers "Use my default language" and keeps lang on "search on Web".
  mocks.params = { q: "bakery ghent", type: "maps", lang: "nl" };
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: "bakery ghent",
    results: [],
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 5,
  });
  await render();
  expect(hrefFor("Use my default language")).toBe("/search?q=bakery+ghent&type=maps");
  expect(hrefFor("search on Web")).toContain("lang=nl");

  // Videos "Show more" includes lang in history zeVideoLimit key.
  mocks.params = { q: "coffee", type: "videos", time: "week", lang: "nl" };
  const videos = Array.from({ length: 25 }, (_, i) => ({
    id: `v${i}`,
    kind: "video" as const,
    title: `Video ${i}`,
    url: `https://youtube.com/watch?v=${i}`,
    host: "youtube.com",
    originalIndex: i,
    displayUrl: "youtube.com",
    snippet: "",
    sources: [],
    video: { thumbnail: `/img?m=t&u=${i}` },
  }));
  qc.setQueryData(videoSearchQuery(mocks.params).queryKey, {
    pages: [
      {
        query: "coffee",
        results: videos,
        answers: [],
        corrections: [],
        suggestions: [],
        degraded: [],
        hidden: 0,
        tookMs: 5,
      },
    ],
    pageParams: [""],
  });
  await render();
  const showMore = [...container.querySelectorAll("button")].find(
    (b) => b.textContent === "Show more",
  )!;
  await act(async () => showMore.click());
  const replaceCall = mocks.navigate.mock.calls.at(-1)?.[0] as {
    replace?: boolean;
    state?: (prev: Record<string, unknown>) => { zeVideoLimit?: { key: string; count: number } };
  };
  expect(replaceCall.replace).toBe(true);
  expect(replaceCall.state?.({})?.zeVideoLimit).toEqual({
    key: JSON.stringify(["coffee", "week", "nl"]),
    count: 25,
  });
});

test("language switch clears stale results immediately, ignores stale place lookup, hits cache on return, and validates route params", async () => {
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, language: "auto" });
  qc.setQueryData(verticalsQuery.queryKey, ["web", "maps"]);

  mocks.params = { q: "bakery ghent", lang: "fr" };
  qc.setQueryData(searchQuery({ q: "bakery ghent", lang: "fr" }).queryKey, {
    query: "bakery ghent",
    results: [
      {
        id: "fr1",
        kind: "web",
        title: "French result",
        url: "https://fr.example/1",
        host: "fr.example",
        displayUrl: "fr.example/1",
        snippet: "bonjour",
        sources: [],
      },
    ],
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 5,
  });

  let finishOldPlaces!: (r: SearchResponse) => void;
  vi.mocked(fetchSearch).mockImplementation((p) => {
    if (p.type === "maps" && p.lang === "fr") {
      return new Promise((resolve) => {
        finishOldPlaces = resolve;
      });
    }
    return new Promise(() => {});
  });

  await render();
  expect(container.textContent).toContain("French result");

  // Switch to Nederlands while old French places lookup is in-flight and Dutch web query is pending.
  mocks.params = { q: "bakery ghent", lang: "nl" };
  await render();
  expect(container.textContent).not.toContain("French result");
  await act(async () => finishOldPlaces(placeResponse));
  expect(container.textContent).not.toContain("Local bakery");

  // Returning to French uses warm cache without re-fetching web.
  vi.mocked(fetchSearch).mockClear();
  mocks.params = { q: "bakery ghent", lang: "fr" };
  qc.setQueryData(
    searchQuery({ q: "bakery ghent", type: "maps", lang: "fr" }).queryKey,
    placeResponse,
  );
  await render();
  expect(container.textContent).toContain("French result");
  expect(fetchSearch).not.toHaveBeenCalled();
});

test("Find other coverage opens editable News search from Web and News page 2 without prefetching", async () => {
  qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
  qc.setQueryData(verticalsQuery.queryKey, ["web", "images", "news", "videos"]);

  // Web result with punctuation, non-ASCII, active lens/ai/page/omit/time/lang, and paywall tag.
  mocks.params = {
    q: "brussels politics",
    time: "week",
    lang: "fr",
    lens: "3",
    ai: "1",
    page: "p2",
    omit: "old.example",
  };
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: "brussels politics",
    results: [
      {
        id: "w1",
        kind: "web",
        title: "  Bruxelles & Gent:\n  what changed?  ",
        url: "https://www.paper.be/story",
        host: "paper.be",
        displayUrl: "paper.be/story",
        snippet: "Summary",
        tags: ["paywall"],
        sources: [],
      },
      {
        id: "w2",
        kind: "web",
        title: "!w Breaking summit update",
        url: "https://outlet.eu/summit",
        host: "outlet.eu",
        displayUrl: "outlet.eu/summit",
        snippet: "Summary",
        sources: [],
      },
    ],
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 5,
  });

  await render();
  expect(fetchSearch).not.toHaveBeenCalled();

  const openMenu = async (host: string) => {
    const trigger = container.querySelector<HTMLButtonElement>(`[data-site-menu="${host}"]`);
    expect(trigger).not.toBeNull();
    await act(async () => trigger!.click());
  };
  const findMenuLink = (label: string) =>
    [...document.body.querySelectorAll<HTMLAnchorElement>('[role="menuitem"]')].find(
      (el) => el.textContent === label,
    );

  await openMenu("paper.be");
  const action = findMenuLink("Find other coverage");
  expect(action).toBeDefined();
  // Hovering and opening the menu must make zero News searches.
  await act(async () => {
    action!.dispatchEvent(new MouseEvent("pointerenter", { bubbles: true }));
    action!.dispatchEvent(new MouseEvent("mouseover", { bubbles: true }));
  });
  expect(fetchSearch).not.toHaveBeenCalled();

  const href = new URL(action!.getAttribute("href")!, "http://localhost");
  expect(href.pathname).toBe("/search");
  expect(href.searchParams.get("q")).toBe("Bruxelles & Gent: what changed?");
  expect(href.searchParams.get("type")).toBe("news");
  expect(href.searchParams.get("omit")).toBe("paper.be");
  expect(href.searchParams.get("time")).toBe("week");
  expect(href.searchParams.get("lang")).toBe("fr");
  expect(href.searchParams.has("lens")).toBe(false);
  expect(href.searchParams.has("page")).toBe(false);
  expect(href.searchParams.has("ai")).toBe(false);

  await act(async () => {
    action!.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 }));
  });
  expect(mocks.navigate).toHaveBeenCalledWith({
    to: "/search",
    search: {
      q: "Bruxelles & Gent: what changed?",
      type: "news",
      omit: "paper.be",
      time: "week",
      lang: "fr",
    },
  });

  // Headline containing a recognized bang keeps literal bang text and omit in the link.
  mocks.navigate.mockClear();
  await openMenu("outlet.eu");
  const bangAction = findMenuLink("Find other coverage")!;
  expect(new URL(bangAction.getAttribute("href")!, "http://localhost").searchParams.get("q")).toBe(
    "!w Breaking summit update",
  );
  await act(async () => {
    bangAction.dispatchEvent(
      new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 }),
    );
  });
  expect(mocks.navigate).toHaveBeenCalledWith({
    to: "/search",
    search: {
      q: "!w Breaking summit update",
      type: "news",
      omit: "outlet.eu",
      time: "week",
      lang: "fr",
    },
  });

  // From News page 2, activation starts on News page 1 with active time filter and sole omit host.
  mocks.navigate.mockClear();
  mocks.params = {
    q: "earlier story",
    type: "news",
    page: "p2",
    time: "day",
    omit: "previous.org",
  };
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: "earlier story",
    results: [
      {
        id: "n1",
        kind: "web",
        title: "Follow-up on Ghent tram",
        url: "https://vrt.be/tram",
        host: "vrt.be",
        displayUrl: "vrt.be/tram",
        snippet: "",
        publisher: "VRT",
        tags: ["trusted"],
        sources: [],
      },
    ],
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 5,
    prev: "p1",
    next: "p3",
  });
  await render();
  expect(container.textContent).toContain("Excluding previous.org");
  expect(container.textContent).toContain("Trusted");
  const removeChip = [...container.querySelectorAll("a")].find((a) =>
    a.textContent?.includes("Excluding previous.org"),
  );
  expect(removeChip?.getAttribute("href")).toBe(
    "/search?q=earlier+story&page=p2&time=day&type=news",
  );
  expect(container.querySelector('a[rel="next"]')?.getAttribute("href")).toContain(
    "omit=previous.org",
  );

  await openMenu("vrt.be");
  const newsAction = findMenuLink("Find other coverage")!;
  await act(async () => {
    newsAction.dispatchEvent(
      new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 }),
    );
  });
  expect(mocks.navigate).toHaveBeenCalledWith({
    to: "/search",
    search: {
      q: "Follow-up on Ghent tram",
      type: "news",
      omit: "vrt.be",
      time: "day",
    },
  });
});

test("Find other coverage is omitted for ineligible rows, disabled/hidden News, and Videos", async () => {
  qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
  qc.setQueryData(verticalsQuery.queryKey, ["web", "images", "news", "videos"]);

  mocks.params = { q: "mixed" };
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: "mixed",
    results: [
      {
        id: "blank",
        kind: "web",
        title: "   ",
        url: "https://blank.example/1",
        host: "blank.example",
        displayUrl: "blank.example/1",
        snippet: "",
        sources: [],
      },
      {
        id: "nohost",
        kind: "web",
        title: "Valid title",
        url: "https://127.0.0.1/1",
        host: "127.0.0.1",
        displayUrl: "127.0.0.1/1",
        snippet: "",
        sources: [],
      },
      {
        id: "ok",
        kind: "web",
        title: "Valid story",
        url: "https://ok.example/1",
        host: "ok.example",
        displayUrl: "ok.example/1",
        snippet: "",
        sources: [],
      },
    ],
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 0,
    tookMs: 5,
  });

  await render();
  const hasCoverageAction = async (host: string) => {
    const trigger = container.querySelector<HTMLButtonElement>(`[data-site-menu="${host}"]`);
    expect(trigger).not.toBeNull();
    await act(async () => trigger!.click());
    const found = [...document.body.querySelectorAll('[role="menuitem"]')].some(
      (el) => el.textContent === "Find other coverage",
    );
    await act(async () => trigger!.click());
    return found;
  };

  expect(await hasCoverageAction("blank.example")).toBe(false);
  expect(await hasCoverageAction("127.0.0.1")).toBe(false);
  expect(await hasCoverageAction("ok.example")).toBe(true);

  // Hiding the News tab on this device removes the action.
  await act(async () => setTabHidden("news", true));
  expect(await hasCoverageAction("ok.example")).toBe(false);

  // Restoring tab visibility but removing News from available verticals also omits it.
  await act(async () => setTabHidden("news", false));
  await act(async () => {
    qc.setQueryData(verticalsQuery.queryKey, ["web", "images", "videos"]);
  });
  expect(await hasCoverageAction("ok.example")).toBe(false);

  // Videos never offer Find other coverage even when News is available.
  await act(async () => {
    qc.setQueryData(verticalsQuery.queryKey, ["web", "images", "news", "videos"]);
  });
  mocks.params = { q: "clips", type: "videos" };
  qc.setQueryData(videoSearchQuery({ q: "clips" }).queryKey, {
    pages: [
      {
        query: "clips",
        results: [
          {
            id: "v1",
            kind: "video",
            title: "News clip",
            url: "https://video.example/1",
            host: "video.example",
            displayUrl: "video.example/1",
            snippet: "",
            sources: [],
            video: { thumbnail: "/img?m=t&u=1" },
          },
        ],
        answers: [],
        corrections: [],
        suggestions: [],
        degraded: [],
        hidden: 0,
        tookMs: 5,
      },
    ],
    pageParams: [""],
  });
  await render();
  expect(await hasCoverageAction("video.example")).toBe(false);
});

test("omitted News searches distinguish all-excluded, normal empty, and upstream failure states", async () => {
  qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
  qc.setQueryData(verticalsQuery.queryKey, ["web", "news"]);
  mocks.params = {
    q: "Bruxelles & Gent: what changed?",
    type: "news",
    omit: "paper.be",
    time: "week",
  };

  // 1. All-excluded page keeps Next cursor, shows distinct copy, offers Remove exclusion & Edit headline,
  // and still renders HiddenResultsNote if permanent rules also hid rows.
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: mocks.params.q,
    results: [],
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
    hidden: 1,
    omitted: 3,
    next: "p2",
    tookMs: 5,
  });
  await render();
  expect(container.textContent).toContain("Excluding paper.be");
  expect(container.textContent).toContain("All remaining results on this page were from paper.be");
  expect(container.textContent).toContain("1 results hidden by your site rules.");
  expect(container.querySelector('a[rel="next"]')?.getAttribute("href")).toContain("omit=paper.be");
  const removeInBody = [...container.querySelectorAll("main a")].find(
    (a) => a.textContent === "Remove exclusion",
  );
  expect(removeInBody?.getAttribute("href")).toBe(
    "/search?q=Bruxelles+%26+Gent%3A+what+changed%3F&time=week&type=news",
  );
  const editBtn = [...container.querySelectorAll<HTMLButtonElement>("main button")].find(
    (b) => b.textContent === "Edit headline",
  )!;
  await act(async () => editBtn.click());
  expect(mocks.searchBoxFocus).toHaveBeenCalledTimes(1);

  // 2. Normal empty with active omit is distinct from all-excluded and still offers edit & remove.
  mocks.searchBoxFocus.mockClear();
  await act(async () => {
    qc.setQueryData(searchQuery(mocks.params).queryKey, {
      query: mocks.params.q,
      results: [],
      answers: [],
      corrections: [],
      suggestions: [],
      degraded: [],
      hidden: 0,
      omitted: 0,
      tookMs: 5,
    });
  });
  expect(container.textContent).toContain("No results for");
  expect(container.textContent).not.toContain("All results on this page were from");
  expect(container.textContent).toContain("Remove exclusion");
  const editEmptyBtn = [...container.querySelectorAll<HTMLButtonElement>("main button")].find(
    (b) => b.textContent === "Edit the headline",
  )!;
  await act(async () => editEmptyBtn.click());
  expect(mocks.searchBoxFocus).toHaveBeenCalledTimes(1);

  // 3. Upstream failure stays distinct from empty/all-excluded while keeping the exclusion chip visible.
  await act(async () => {
    qc.setQueryData(searchQuery(mocks.params).queryKey, {
      query: mocks.params.q,
      results: [],
      answers: [],
      corrections: [],
      suggestions: [],
      degraded: [{ provider: "searxng", engine: "bing news", reason: "timed out" }],
      hidden: 0,
      omitted: 0,
      tookMs: 5,
    });
  });
  expect(container.textContent).toContain("Sources didn't respond");
  expect(container.textContent).toContain("Excluding paper.be");
  expect(container.textContent).not.toContain("No results for");
});

test("multi-provider source disclosure, quiet attribution footer, and SearXNG engine disambiguation", async () => {
  mocks.params = { q: "rust web" };
  await render();
  await act(async () => {
    qc.setQueryData(searchQuery(mocks.params).queryKey, {
      query: "rust web",
      results: [
        {
          id: "single",
          kind: "web",
          title: "Single source",
          url: "https://single.example/",
          host: "single.example",
          displayUrl: "single.example",
          snippet: "Only SearXNG google",
          sources: [{ provider: "searxng", engines: ["google"] }],
        },
        {
          id: "searx-multi",
          kind: "web",
          title: "Two SearXNG engines",
          url: "https://searx.example/",
          host: "searx.example",
          displayUrl: "searx.example",
          snippet: "Google and DuckDuckGo",
          sources: [{ provider: "searxng", engines: ["google", "duckduckgo"] }],
        },
        {
          id: "mixed",
          kind: "web",
          title: "Mixed providers",
          url: "https://mixed.example/",
          host: "mixed.example",
          displayUrl: "mixed.example",
          snippet: "SearXNG and Mojeek",
          sources: [{ provider: "searxng", engines: ["google", "bing"] }, { provider: "mojeek" }],
        },
        {
          id: "brave-only",
          kind: "web",
          title: "From Brave",
          url: "https://brave.example/",
          host: "brave.example",
          displayUrl: "brave.example",
          snippet: "Brave snippet",
          sources: [{ provider: "brave" }],
        },
      ],
      answers: [],
      corrections: [],
      suggestions: [],
      degraded: [{ provider: "searxng", engine: "brave", reason: "Suspended: too many requests" }],
      hidden: 0,
      tookMs: 12,
    });
  });

  const articles = [...container.querySelectorAll("article[data-result]")];
  expect(articles).toHaveLength(4);

  // Single-provider single-engine result has no source button.
  expect(articles[0].textContent).not.toContain("sources");
  expect(articles[3].textContent).not.toContain("sources");

  // Single provider with 2 engines keeps concise engine list without repeating "SearXNG".
  const searxBtn = [...articles[1].querySelectorAll("button")].find(
    (b) => b.textContent === "2 sources",
  )!;
  await act(async () => searxBtn.click());
  expect(articles[1].textContent).toContain("via google · duckduckgo");
  expect(articles[1].textContent).not.toContain("via SearXNG");

  // Multi-provider result groups engines under provider display names.
  const mixedBtn = [...articles[2].querySelectorAll("button")].find(
    (b) => b.textContent === "3 sources",
  )!;
  await act(async () => mixedBtn.click());
  expect(articles[2].textContent).toContain("via SearXNG (google, bing) · Mojeek");

  // Quiet attribution footer appears once when Brave results are visible.
  expect(container.textContent).toContain("Results include Brave Search.");

  // Degraded SearXNG engine colliding with a provider name is disambiguated.
  expect(container.textContent).toContain("SearXNG › brave (suspended: too many requests)");

  // Removing Brave/Marginalia results hides the attribution footer.
  await act(async () => {
    qc.setQueryData(searchQuery(mocks.params).queryKey, {
      query: "rust web",
      results: [
        {
          id: "mojeek-only",
          kind: "web",
          title: "From Mojeek",
          url: "https://mojeek.example/",
          host: "mojeek.example",
          displayUrl: "mojeek.example",
          snippet: "Mojeek snippet",
          sources: [{ provider: "mojeek" }],
        },
      ],
      answers: [],
      corrections: [],
      suggestions: [],
      degraded: [],
      hidden: 0,
      tookMs: 8,
    });
  });
  expect(container.textContent).not.toContain("Results include");
});
