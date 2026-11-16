import { expect, test } from "vite-plus/test";
import type { Result, SearchResponse } from "../gen/api";
import { flattenImages, tileRatio } from "./images";
import { nextImagePage } from "./queries";

const img = (id: string, width = 0, height = 0): Result => ({
  id,
  kind: "image",
  title: id,
  url: `https://example.com/${id}`,
  host: "example.com",
  displayUrl: "example.com",
  snippet: "",
  sources: [],
  image: { thumbnail: `/img?u=${id}`, originalUrl: `https://cdn.example.com/${id}`, width, height },
});
const page = (ids: string[], next = ""): SearchResponse => ({
  query: "q",
  results: ids.map((id) => img(id)),
  answers: [],
  suggestions: [],
  corrections: [],
  degraded: [],
  next,
  hidden: 0,
  tookMs: 1,
});

test("flattenImages keeps order, drops repeats across pages and remembers each page cursor", () => {
  const items = flattenImages([page(["a", "b"]), page(["b", "c"])], ["", "Mg"]);
  expect(items.map((i) => [i.result.id, i.cursor])).toEqual([
    ["a", ""],
    ["b", ""],
    ["c", "Mg"],
  ]);
});

test.each([
  ["no next page", [page(["a"])], [""], undefined],
  ["next page", [page(["a"], "Mg")], [""], "Mg"],
  ["hidden first page", [{ ...page([], "Mg"), hidden: 3 }], [""], "Mg"],
  ["hidden later page", [page(["a"], "Mg"), { ...page([], "Mw"), hidden: 3 }], ["", "Mg"], "Mw"],
  ["hidden repeated cursor", [{ ...page([], "Mg"), hidden: 3 }], ["", "Mg"], undefined],
  ["truly empty page", [page([], "Mg")], [""], undefined],
  ["repeated cursor", [page(["a"], "Mg"), page(["b"], "Mg")], ["", "Mg"], undefined],
  [
    "page adds nothing new",
    [page(["a", "b"], "Mg"), page(["b", "a"], "Mw")],
    ["", "Mg"],
    undefined,
  ],
])("nextImagePage stops on %s", (_name, pages, params, want) => {
  expect(nextImagePage(pages.at(-1)!, pages, params.at(-1)!, params)).toBe(want);
});

test("tileRatio clamps extreme shapes and squares unknown sizes", () => {
  expect(tileRatio(img("a", 800, 600))).toBeCloseTo(4 / 3);
  expect(tileRatio(img("b", 6000, 500))).toBe(2.5);
  expect(tileRatio(img("c", 100, 2000))).toBe(0.5);
  expect(tileRatio(img("d"))).toBe(1);
});
