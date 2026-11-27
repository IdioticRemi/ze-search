// @vitest-environment jsdom
import { afterEach, expect, test, vi } from "vite-plus/test";
import type { SearchLanguage } from "./languages";
import { searchRoute } from "../router";
import {
  aiAnswerURL,
  boundSearchURL,
  fetchSearch,
  setActiveProfileHeader,
  sseParser,
  streamAIFollowUp,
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

test.each([
  { boot: "?q=cats&lang=nl", req: "nl" as const, want: "boot" },
  { boot: "?q=cats&lang=nl", req: "fr" as const, want: "network" },
  { boot: "?q=cats&lang=nl", req: undefined, want: "network" },
  { boot: "?q=cats", req: "nl" as const, want: "network" },
])("boot request matches lang ($boot -> $req)", async ({ boot, req, want }) => {
  const fetch = vi.fn(async () => Response.json({ query: "network" }));
  vi.stubGlobal("fetch", fetch);
  window.__zeBoot = {
    search: boot,
    res: Promise.resolve(Response.json({ query: "boot" })),
  };
  const response = await fetchSearch({ q: "cats", lang: req });
  expect(response.query).toBe(want);
  expect(fetch).toHaveBeenCalledTimes(want === "boot" ? 0 : 1);
  if (want === "network") {
    const calledURL = new URL(
      (fetch.mock.calls[0] as unknown[] as [string])[0],
      "http://localhost",
    );
    expect(calledURL.searchParams.get("lang")).toBe(req ?? null);
  }
  expect(window.__zeBoot).toBeUndefined();
});

test("AI requests include the lens, language override, and omit filter", async () => {
  const u = new URL(
    aiAnswerURL({ q: "cats", lens: "3", lang: "nl", omit: "example.com" }),
    "http://localhost",
  );
  expect(u.searchParams.get("lens")).toBe("3");
  expect(u.searchParams.get("lang")).toBe("nl");
  expect(u.searchParams.get("omit")).toBe("example.com");
  expect(new URL(aiAnswerURL({ q: "cats" }), "http://localhost").searchParams.has("lang")).toBe(
    false,
  );

  const fetch = vi.fn(async () => new Response("event: done\ndata: {}\n\n", { status: 200 }));
  vi.stubGlobal("fetch", fetch);
  await streamAIFollowUp(
    {
      q: "cats",
      time: "all",
      lang: "nl",
      omit: "example.com",
      messages: [
        { role: "assistant", content: "A" },
        { role: "user", content: "More?" },
      ],
    },
    new AbortController().signal,
    () => {},
  );
  expect(
    JSON.parse((fetch.mock.calls[0] as unknown[] as [string, RequestInit])[1].body as string),
  ).toMatchObject({
    q: "cats",
    lang: "nl",
    omit: "example.com",
  });
});

test.each([
  { boot: "?q=cats&type=news&omit=example.com", req: "example.com", want: "boot" },
  { boot: "?q=cats&type=news&omit=Example.COM.", req: "example.com", want: "boot" },
  { boot: "?q=cats&type=news&omit=example.com", req: "other.com", want: "network" },
  { boot: "?q=cats&type=news&omit=example.com", req: undefined, want: "network" },
  { boot: "?q=cats&type=news&omit=bad!host", req: undefined, want: "network" },
  { boot: "?q=cats&type=news&omit=example%252ecom", req: undefined, want: "network" },
  { boot: "?q=cats&type=news&omit=a.com&omit=b.com", req: "b.com", want: "network" },
  { boot: "?q=cats&type=news", req: "example.com", want: "network" },
])("boot request matches omit ($boot -> $req)", async ({ boot, req, want }) => {
  const fetch = vi.fn(async () => Response.json({ query: "network" }));
  vi.stubGlobal("fetch", fetch);
  window.__zeBoot = {
    search: boot,
    res: Promise.resolve(Response.json({ query: "boot" })),
  };
  const response = await fetchSearch({ q: "cats", type: "news", omit: req });
  expect(response.query).toBe(want);
  expect(fetch).toHaveBeenCalledTimes(want === "boot" ? 0 : 1);
  expect(window.__zeBoot).toBeUndefined();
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

test("searchRoute validateSearch accepts supported language and omit filters and discards invalid ones", () => {
  const validate = searchRoute.options.validateSearch;
  if (typeof validate !== "function") {
    throw new Error("expected searchRoute.options.validateSearch function");
  }
  const parse = validate as (s: Record<string, unknown>) => {
    lang?: SearchLanguage;
    omit?: string;
  };
  expect(parse({ q: "coffee", lang: "nl" }).lang).toBe("nl");
  expect(parse({ q: "coffee", lang: "auto" }).lang).toBe("auto");
  expect(parse({ q: "coffee", lang: "all" }).lang).toBe("all");
  expect(parse({ q: "coffee", lang: "ja" }).lang).toBe("ja");
  for (const bad of ["nl-BE", "NL", "", "xx", ["nl"], 123]) {
    expect(parse({ q: "coffee", lang: bad }).lang).toBeUndefined();
  }
  expect(parse({ q: "story", type: "news", omit: "Example.COM." }).omit).toBe("example.com");
  expect(parse({ q: "story", omit: "b.com,a.com" }).omit).toBe("a.com,b.com");
  expect(parse({ q: "story", type: "images", omit: "example.com" }).omit).toBeUndefined();
  expect(parse({ q: "story", type: "maps", omit: "example.com" }).omit).toBeUndefined();
  expect(parse({ q: "story", type: "videos", omit: "example.com" }).omit).toBeUndefined();
  for (const bad of [
    "",
    "bad!host",
    "example.com..",
    "example%2ecom",
    "127.0.0.1",
    "a.com,bad!host",
  ]) {
    expect(parse({ q: "story", type: "news", omit: bad }).omit).toBeUndefined();
  }
});

test("searchRoute keeps a valid openAt on Maps only, and a reload still uses the boot request", async () => {
  const parse = searchRoute.options.validateSearch as (s: Record<string, unknown>) => {
    openAt?: string;
  };
  expect(parse({ q: "pharmacy", type: "maps", openAt: "2028-02-29T19:30" }).openAt).toBe(
    "2028-02-29T19:30",
  );
  expect(parse({ q: "pharmacy", openAt: "2026-11-16T19:30" }).openAt).toBeUndefined();
  expect(parse({ q: "pharmacy", type: "news", openAt: "2026-11-16T19:30" }).openAt).toBeUndefined();
  for (const bad of ["2026-02-29T19:30", "2026-11-16T19:30Z", "2026-11-16", ["2026-11-16T19:30"]]) {
    expect(parse({ q: "pharmacy", type: "maps", openAt: bad }).openAt).toBeUndefined();
  }
  const fetch = vi.fn(async () => Response.json({ query: "network" }));
  vi.stubGlobal("fetch", fetch);
  window.__zeBoot = {
    search: "?q=pharmacy&type=maps&openAt=2026-11-16T19%3A30",
    res: Promise.resolve(Response.json({ query: "boot" })),
  };
  expect((await fetchSearch({ q: "pharmacy", type: "maps" })).query).toBe("boot");
  expect(fetch).not.toHaveBeenCalled();
});
