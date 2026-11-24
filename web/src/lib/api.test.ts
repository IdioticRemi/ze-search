// @vitest-environment jsdom
import { afterEach, expect, test, vi } from "vite-plus/test";
import {
  aiAnswerURL,
  boundSearchURL,
  fetchSearch,
  setActiveProfileHeader,
  sseParser,
  type SSEEvent,
} from "./api";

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

const bytes = (s: string) => new TextEncoder().encode(s);

function parse(chunks: Uint8Array[]): SSEEvent[] {
  const events: SSEEvent[] = [];
  const p = sseParser((e) => events.push(e));
  for (const c of chunks) p.push(c);
  p.end();
  return events;
}

test.each([
  ["whole", (b: Uint8Array) => [b]],
  ["one byte at a time", (b: Uint8Array) => [...b].map((x) => Uint8Array.of(x))],
  ["split inside a line", (b: Uint8Array) => [b.slice(0, 9), b.slice(9, 30), b.slice(30)]],
])("parses events split across chunks (%s)", (_, split) => {
  const stream = bytes(
    ': keep-alive\n\nevent: meta\ndata: {"n":1}\n\nevent: delta\ndata: {"text":"Ça va ✓"}\n\nevent: done\ndata: {}\n\n',
  );
  expect(parse(split(stream))).toEqual([
    { event: "meta", data: '{"n":1}' },
    { event: "delta", data: '{"text":"Ça va ✓"}' },
    { event: "done", data: "{}" },
  ]);
});

test("a multi-byte character split between chunks is decoded once", () => {
  const b = bytes("event: delta\ndata: é✓\n\n");
  const cut = b.indexOf(0xe2) + 1; // inside the three bytes of ✓
  expect(parse([b.slice(0, cut), b.slice(cut)])).toEqual([{ event: "delta", data: "é✓" }]);
});

test("the last event is delivered without a trailing blank line, with CRLF and multi-line data", () => {
  expect(parse([bytes("event: delta\r\ndata: a\r\ndata: b\r\n\r\nevent: done\ndata: {}")])).toEqual(
    [
      { event: "delta", data: "a\nb" },
      { event: "done", data: "{}" },
    ],
  );
});

test("full-page search URLs carry the active profile as _p only in key mode", () => {
  setActiveProfileHeader(null);
  expect(boundSearchURL("q=%21w+x")).toBe("/search?q=%21w+x");
  setActiveProfileHeader("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");
  try {
    expect(new URLSearchParams(boundSearchURL("q=%21w+x").split("?")[1]).get("_p")).toBe(
      "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
    );
    expect(new URLSearchParams(boundSearchURL("q=%21w+x").split("?")[1]).get("q")).toBe("!w x");
  } finally {
    setActiveProfileHeader(null);
  }
});
