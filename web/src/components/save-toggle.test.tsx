// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import type { Result } from "../gen/api";
import {
  matchesSavedQuery,
  savedInputFor,
  savedKeyFor,
  savedSearchText,
  useSavedToggle,
} from "../lib/saved";
import { SaveToggle, SavedNotices } from "./save-toggle";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
}));

const web: Result = {
  id: "r1",
  kind: "web",
  title: "Ramen guide",
  url: "https://example.com/ramen",
  host: "example.com",
  displayUrl: "example.com › ramen",
  snippet: "Where to eat",
  sources: [{ provider: "searxng" }],
};

const image: Result = {
  ...web,
  id: "i1",
  kind: "image",
  image: {
    thumbnail: "/img?u=x&s=signed",
    src: "/img?u=y&s=signed",
    originalUrl: "https://cdn.example/full.jpg",
    width: 800,
    height: 600,
  },
};

type Call = { url: string; method: string; body: unknown };
let calls: Call[] = [];
let respond: (c: Call) => Response | Promise<Response>;

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      const c = {
        url,
        method: init?.method ?? "GET",
        body: init?.body ? JSON.parse(init.body as string) : undefined,
      };
      calls.push(c);
      return respond(c);
    }),
  );
});
afterEach(() => {
  document.body.replaceChildren();
  vi.unstubAllGlobals();
});

async function mount(ui: ReactNode) {
  const host = document.body.appendChild(document.createElement("div"));
  const root = createRoot(host);
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        {ui}
        <SavedNotices />
      </QueryClientProvider>,
    ),
  );
  return host;
}

/** Waits (inside act) until the assertion stops throwing. */
async function until(check: () => void, ms = 1000) {
  const end = Date.now() + ms;
  for (;;) {
    try {
      check();
      return;
    } catch (err) {
      if (Date.now() > end) throw err;
      await act(() => new Promise((r) => setTimeout(r, 5)));
    }
  }
}

const toggleOf = (host: HTMLElement, name: string) =>
  host.querySelector<HTMLButtonElement>(`button[aria-label="Save ${name}"]`)!;

test("visible results share one saved-state lookup", async () => {
  respond = () =>
    Response.json({ saved: [{ url: web.url, id: 7, collectionIds: [], annotated: false }] });
  const other = { ...web, id: "r2", title: "Other", url: "https://example.com/other" };
  const host = await mount(
    <>
      <SaveToggle result={web} kind="web" />
      <SaveToggle result={other} kind="web" />
      <SaveToggle result={image} kind="image" variant="button" />
    </>,
  );
  await until(() =>
    expect(toggleOf(host, "Ramen guide").getAttribute("aria-pressed")).toBe("true"),
  );
  const lookups = calls.filter((c) => c.url === "/api/saved/lookup");
  expect(lookups).toHaveLength(1);
  expect(lookups[0].body).toEqual({
    urls: [web.url, other.url, "https://cdn.example/full.jpg"],
  });
  expect(toggleOf(host, "Ramen guide").getAttribute("aria-pressed")).toBe("true");
  expect(toggleOf(host, "Other").getAttribute("aria-pressed")).toBe("false");
});

test("saving shows at once and a failed save rolls back with an alert", async () => {
  let release!: (r: Response) => void;
  respond = (c) =>
    c.url === "/api/saved"
      ? new Promise<Response>((r) => (release = r))
      : Response.json({ saved: [] });
  const host = await mount(<SaveToggle result={web} kind="web" />);
  await until(() => expect(calls.some((c) => c.url === "/api/saved/lookup")).toBe(true));
  const button = toggleOf(host, "Ramen guide");
  expect(button.getAttribute("aria-pressed")).toBe("false");
  await act(async () => button.click());
  await until(() =>
    expect(toggleOf(host, "Ramen guide").getAttribute("aria-pressed")).toBe("true"),
  );
  expect(host.querySelector('[role="status"]')?.textContent).toBe("Saved to All saved");
  const save = calls.find((c) => c.url === "/api/saved")!;
  expect(save.method).toBe("POST");
  expect(save.body).toMatchObject({ kind: "web", url: web.url, sources: web.sources });

  await act(async () =>
    release(
      Response.json(
        { error: "Your saved library is full.", code: "library_full" },
        { status: 409 },
      ),
    ),
  );
  await until(() =>
    expect(toggleOf(host, "Ramen guide").getAttribute("aria-pressed")).toBe("false"),
  );
  expect(host.querySelector('[role="alert"]')?.textContent).toBe("Your saved library is full.");
});

test("a failed lookup then a failed save asks again instead of caching 'not saved'", async () => {
  let lookups = 0;
  respond = (c) => {
    if (c.url === "/api/saved/lookup") {
      lookups++;
      return lookups === 1
        ? Response.json({ error: "busy", code: "internal" }, { status: 500 })
        : Response.json({ saved: [{ url: web.url, id: 9, collectionIds: [], annotated: false }] });
    }
    return Response.json({ error: "busy", code: "internal" }, { status: 500 });
  };
  const host = await mount(<SaveToggle result={web} kind="web" />);
  await until(() => expect(lookups).toBe(1));
  await act(async () => toggleOf(host, "Ramen guide").click());
  await until(() =>
    expect(host.querySelector('[role="alert"]')?.textContent).toBe("Couldn't save."),
  );
  // The retried lookup finds the bookmark that already existed.
  await until(() =>
    expect(toggleOf(host, "Ramen guide").getAttribute("aria-pressed")).toBe("true"),
  );
  expect(lookups).toBeGreaterThanOrEqual(2);
});

test("a removal queued behind a collection change ends unsaved", async () => {
  let releasePatch!: (r: Response) => void;
  respond = (c) => {
    if (c.url === "/api/saved/lookup")
      return Response.json({
        saved: [{ url: web.url, id: 4, collectionIds: [], annotated: false }],
      });
    if (c.method === "PATCH") return new Promise<Response>((r) => (releasePatch = r));
    return new Response(null, { status: 204 });
  };
  let api!: ReturnType<typeof useSavedToggle>;
  function Harness() {
    api = useSavedToggle(web.url);
    return <SaveToggle result={web} kind="web" />;
  }
  const host = await mount(<Harness />);
  await until(() =>
    expect(toggleOf(host, "Ramen guide").getAttribute("aria-pressed")).toBe("true"),
  );
  await act(async () => api.setMembership.mutate({ id: 4, collectionId: 2, on: true }));
  await act(async () => api.remove.mutate(4));
  // The change's response writes the saved ref back after removal began.
  await act(async () =>
    releasePatch(
      Response.json({
        id: 4,
        kind: "web",
        url: web.url,
        host: web.host,
        title: web.title,
        notes: "",
        tags: [],
        collectionIds: [2],
        createdAt: "",
        updatedAt: "",
      }),
    ),
  );
  await until(() => expect(api.remove.isSuccess).toBe(true));
  await act(() => new Promise((r) => setTimeout(r, 20)));
  expect(toggleOf(host, "Ramen guide").getAttribute("aria-pressed")).toBe("false");
});

test("a saved result offers collections; annotated ones confirm before removal", async () => {
  respond = (c) =>
    c.url === "/api/saved/lookup"
      ? Response.json({ saved: [{ url: web.url, id: 3, collectionIds: [], annotated: true }] })
      : Response.json({ items: [], collections: [{ id: 1, name: "Tokyo", createdAt: "" }] });
  const host = await mount(<SaveToggle result={web} kind="web" />);
  await until(() =>
    expect(host.querySelector('[aria-label="Collections for Ramen guide"]')).not.toBeNull(),
  );
  await act(async () => toggleOf(host, "Ramen guide").click());
  await until(() => expect(document.body.textContent).toContain("Remove from saved?"));
  // No DELETE: the owner is asked first because notes would be lost.
  expect(calls.some((c) => c.method === "DELETE")).toBe(false);
});

test("saved payloads never carry signed proxy URLs", () => {
  const input = savedInputFor(image, "image");
  expect(JSON.stringify(input)).not.toContain("/img?");
  expect(input.image).toEqual({
    originalUrl: "https://cdn.example/full.jpg",
    width: 800,
    height: 600,
  });
  expect(savedKeyFor(image)).toBe("https://cdn.example/full.jpg");
  expect(savedKeyFor(web)).toBe(web.url);
});

test("library search matches every term across fields, tags and collections", () => {
  const text = savedSearchText(
    {
      id: 1,
      kind: "place",
      url: "https://openstreetmap.org/node/1",
      host: "openstreetmap.org",
      title: "Ichiran",
      notes: "Go before noon",
      tags: ["ramen"],
      collectionIds: [1],
      place: { lat: 1, lon: 2, address: "Shibuya, Tokyo" },
      createdAt: "",
      updatedAt: "",
    },
    ["Japan trip"],
  );
  expect(matchesSavedQuery(text, "ichiran tokyo")).toBe(true);
  expect(matchesSavedQuery(text, "#ramen japan")).toBe(true);
  expect(matchesSavedQuery(text, "noon")).toBe(true);
  expect(matchesSavedQuery(text, "sushi")).toBe(false);
});
