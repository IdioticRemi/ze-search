// @vitest-environment jsdom
import { notifyManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import { aiConfigQuery } from "../lib/ai";
import { fetchSearch } from "../lib/api";
import type { SearchResponse } from "../gen/api";
import { imageSearchQuery, prefsQuery, searchQuery, DEFAULT_PREFS } from "../lib/queries";
import { VerticalTabs } from "../components/vertical-tabs";
import { SearchPage } from "./search";

const mocks = vi.hoisted(() => ({
  params: {
    q: "A question?",
    ai: undefined as "1" | undefined,
  } as {
    q: string;
    ai?: "1";
    type?: "images";
    img?: string;
    ip?: string;
    time?: string;
    page?: string;
  },
  navigate: vi.fn(),
  historyState: {} as { zeViewer?: boolean },
}));
vi.mock("../router", () => ({ searchRoute: { useSearch: () => mocks.params } }));
vi.mock("@tanstack/react-router", () => ({
  useNavigate: () => mocks.navigate,
  useRouterState: ({ select }: { select: (s: unknown) => unknown }) =>
    select({ location: { state: mocks.historyState } }),
  Link: ({
    children,
    search,
    ...props
  }: {
    children: React.ReactNode;
    search?: Record<string, string | undefined>;
    "aria-current"?: "page";
  }) => (
    <a
      {...props}
      href={`/search?${new URLSearchParams(Object.entries(search ?? {}).flatMap(([key, value]) => (value === undefined ? [] : [[key, value]]))).toString()}`}
    >
      {children}
    </a>
  ),
}));
vi.mock("../components/search-box", () => ({ SearchBox: () => null }));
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
    getAIConfig: () => new Promise(() => {}),
    getPrefs: () => new Promise(() => {}),
    getVerticals: () => new Promise(() => {}),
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
  vi.mocked(fetchSearch).mockClear();
  mocks.historyState = {};
  qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: mocks.params.q,
    results: [],
    answers: [],
    corrections: [],
    suggestions: [],
    degraded: [],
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

test("disabled config releases results while preferences are pending", async () => {
  qc.setQueryData(aiConfigQuery.queryKey, { ...config, enabled: false });
  await render();
  expectResults();
  expectNoPanel();
});

test("corrections and related searches keep the time filter", async () => {
  mocks.params = { q: "cats", time: "week" };
  qc.setQueryData(searchQuery(mocks.params).queryKey, {
    query: "cats",
    results: [],
    answers: [],
    corrections: ["cat"],
    suggestions: ["kittens"],
    degraded: [],
    tookMs: 0,
  });
  await render();
  for (const text of ["cat", "kittens"]) {
    const link = [...container.querySelectorAll("a")].find((a) => a.textContent === text)!;
    expect(new URL(link.href).searchParams.get("time")).toBe("week");
  }
  expect(container.querySelector('[aria-label="Clear time filter"]')).toBeNull();
});

const instantCard = () => container.querySelector('[aria-label="Instant answer"]');
const upstreamAnswer = () => container.querySelector('[aria-label="Answer"]');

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
    sources: [],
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
