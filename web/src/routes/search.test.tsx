// @vitest-environment jsdom
import { notifyManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import { aiConfigQuery } from "../lib/ai";
import type { SearchResponse } from "../gen/api";
import { prefsQuery, searchQuery, DEFAULT_PREFS } from "../lib/queries";
import { SearchPage } from "./search";

const mocks = vi.hoisted(() => ({
  params: { q: "A question?", ai: undefined as "1" | undefined },
  navigate: vi.fn(),
}));
vi.mock("../router", () => ({ searchRoute: { useSearch: () => mocks.params } }));
vi.mock("@tanstack/react-router", () => ({
  useNavigate: () => mocks.navigate,
  Link: ({ children }: { children: React.ReactNode }) => <a>{children}</a>,
}));
vi.mock("../components/search-box", () => ({ SearchBox: () => null }));
vi.mock("../components/ai-answer", () => ({
  AIAnswer: ({ ready, evidence }: { ready: boolean; evidence: string }) => (
    <section aria-label="AI answer" data-ready={ready} data-evidence={evidence} />
  ),
}));
vi.mock("../lib/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/api")>()),
  getAIConfig: () => new Promise(() => {}),
  getPrefs: () => new Promise(() => {}),
}));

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
  notifyManager.setScheduler(queueMicrotask);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  mocks.params = { q: "A question?", ai: undefined };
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
