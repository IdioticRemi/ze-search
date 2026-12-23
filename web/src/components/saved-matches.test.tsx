// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import type { Result, SavedItem, SavedLibrary } from "../gen/api";
import { ApiError, listSaved } from "../lib/api";
import { setSavedInResults } from "../lib/device";
import {
  findSavedMatches,
  savedLibraryQuery,
  savedQueryTerms,
  useSavedMatches,
} from "../lib/saved";
import { SavedMatchesCard } from "./saved-matches";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
}));
vi.mock("../lib/api", async (original) => ({
  ...(await original<typeof import("../lib/api")>()),
  listSaved: vi.fn(),
}));

let nextId = 1;
const item = (over: Partial<SavedItem>): SavedItem => ({
  id: nextId++,
  kind: "web",
  url: `https://saved.example/${nextId}`,
  host: "saved.example",
  title: "Untitled",
  notes: "",
  tags: [],
  collectionIds: [],
  createdAt: "",
  updatedAt: "",
  ...over,
});
const library = (...items: SavedItem[]): SavedLibrary => ({ items, collections: [] });
const result = (url: string): Result => ({
  id: url,
  kind: "web",
  title: "Result",
  url,
  host: new URL(url).host,
  displayUrl: url,
  snippet: "",
  sources: [],
});
const titles = (lib: SavedLibrary, q: string, results: Result[] = [], omit: string[] = []) =>
  findSavedMatches(lib, q, results, omit)?.items.map((it) => it.title) ?? [];

test("search words drop operators, punctuation and very short words", () => {
  expect(savedQueryTerms('Is "Rust axum" ok? site:docs.rs -tokio -"old api" filetype:pdf')).toEqual(
    ["rust", "axum"],
  );
  expect(savedQueryTerms("c++ AND std::vec")).toEqual(["c++", "std::vec"]);
  expect(savedQueryTerms("How doesn't the axum router work?")).toEqual(["axum", "router", "work"]);
  expect(savedQueryTerms("What's salt & pepper - 24 / 7")).toEqual(["salt", "pepper"]);
  expect(savedQueryTerms('rust -intitle:"intro guide"')).toEqual(["rust"]);
  expect(savedQueryTerms("東京 ramen")).toEqual(["東京", "ramen"]);
  expect(savedQueryTerms("site:docs.rs to")).toEqual([]);
});

test("every word must start a word in the item", () => {
  const lib = library(
    item({ title: "Rustls guide" }),
    item({ title: "Trust and frustration" }),
    item({ title: "日本東京ラーメン" }),
  );
  expect(titles(lib, "rust")).toEqual(["Rustls guide"]);
  expect(titles(lib, "rust sushi")).toEqual([]);
  expect(titles(lib, "東京")).toEqual(["日本東京ラーメン"]);
  expect(titles(lib, "https")).toEqual([]);
  const url = "https://www.example.com/don't/";
  expect(titles(library(item({ title: "Pasted", url })), url)).toEqual(["Pasted"]);
});

test("title, tag and note matches rank above snippet matches, three at most", () => {
  const lib = library(
    item({ title: "Snippet", snippet: "all about axum" }),
    item({ title: "Tagged", tags: ["axum"] }),
    item({ title: "Noted", notes: "axum routing" }),
    item({ title: "axum itself" }),
  );
  expect(titles(lib, "axum")).toEqual(["Tagged", "Noted", "axum itself"]);
});

test("visible results repeat only with a note, and omitted sites stay out", () => {
  const plain = item({
    title: "axum plain",
    url: "https://www.docs.rs/axum/?t=a&t=b",
    host: "docs.rs",
  });
  const results = [result("https://docs.rs/axum?t=b&utm_source=x&t=a")];
  expect(titles(library(plain), "axum", results)).toEqual([]);
  expect(titles(library({ ...plain, notes: "Read me" }), "axum", results)).toEqual(["axum plain"]);
  expect(titles(library(plain), "axum", [], ["docs.rs"])).toEqual([]);
});

let root: Root;
let host: HTMLElement;
let qc: QueryClient;

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  localStorage.clear();
  vi.mocked(listSaved).mockReset();
  qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  host = document.body.appendChild(document.createElement("div"));
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

type Props = Partial<Parameters<typeof useSavedMatches>[0]>;
function Harness(props: Props) {
  const matches = useSavedMatches({
    searchKey: "axum",
    q: "axum",
    eligible: true,
    results: [],
    placeholder: false,
    omittedHosts: [],
    ...props,
  });
  return matches && <SavedMatchesCard matches={matches} newTab={false} />;
}
const render = (props: Props = {}) =>
  act(async () => {
    root.render(
      <QueryClientProvider client={qc}>
        <Harness {...props} />
      </QueryClientProvider>,
    );
    await new Promise((r) => setTimeout(r, 5));
  });
const links = () => [...host.querySelectorAll("[data-result-link]")].map((a) => a.textContent);

test("shown matches hold still until the next results replace them", async () => {
  qc.setQueryData(savedLibraryQuery.queryKey, library(item({ title: "axum notes" })));
  await render();
  await act(async () => qc.setQueryData(savedLibraryQuery.queryKey, library()));
  expect(links()).toEqual(["axum notes"]);
  // The old results stay on screen, dimmed, while the next search loads.
  await render({ searchKey: "tokio", q: "tokio", results: undefined, placeholder: true });
  expect(links()).toEqual(["axum notes"]);
  await render({ searchKey: "tokio", q: "tokio" });
  expect(links()).toEqual([]);
});

test("a failed library shows nothing and the next search tries again", async () => {
  vi.mocked(listSaved).mockRejectedValueOnce(new ApiError(500, "internal", "busy"));
  vi.mocked(listSaved).mockResolvedValue(library(item({ title: "axum notes" })));
  await render({ results: undefined });
  await render();
  expect(links()).toEqual([]);
  await render({ searchKey: "again", results: undefined });
  await render({ searchKey: "again" });
  expect(links()).toEqual(["axum notes"]);
});

test("the switch takes effect with the next search, not under the pointer", async () => {
  qc.setQueryData(savedLibraryQuery.queryKey, library(item({ title: "axum notes" })));
  await render();
  await act(async () => setSavedInResults(false));
  expect(links()).toEqual(["axum notes"]);
  await render({ searchKey: "again" });
  expect(links()).toEqual([]);
});
