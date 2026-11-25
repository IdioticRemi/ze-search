// @vitest-environment jsdom
import { notifyManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import { authSessionQuery } from "../lib/auth";
import { DEFAULT_PREFS, lensesQuery, prefsQuery } from "../lib/queries";
import {
  ApiError,
  createLens,
  updateLens,
  deleteLens,
  createDomainRule,
  deleteDomainRule,
  putDomainTags,
  putPrefs,
} from "../lib/api";
import { SettingsPage } from "./settings";

import { fetchSearch } from "../lib/api";
import type { Prefs, SearchResponse } from "../gen/api";

vi.mock("../lib/device", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/device")>()),
  useTheme: () => "light",
  useDensity: () => "comfortable",
  setTheme: vi.fn(),
  setDensity: vi.fn(),
}));
vi.mock("../components/chrome", () => ({ BackLink: () => null }));
vi.mock("../components/providers-section", () => ({ ProvidersSection: () => null }));
vi.mock("../components/ai-section", () => ({ AISection: () => null }));
vi.mock("../lib/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/api")>()),
  getVerticals: () => new Promise(() => {}),
  getAuthSession: () => Promise.resolve({ authMode: "none", authenticated: true }),

  createDomainRule: vi.fn(),
  listLenses: vi.fn(() => Promise.resolve([])),
  createLens: vi.fn(),
  updateLens: vi.fn(),
  deleteLens: vi.fn(),
  listDomainTags: vi.fn(() => Promise.resolve([])),
  listTagLists: vi.fn(() =>
    Promise.resolve([
      {
        id: "wikipedia-rsp",
        name: "Wikipedia perennial sources",
        shortName: "Wikipedia",
        description: "Wikipedia editors' consensus.",
        source: "https://en.wikipedia.org/wiki/WP:RSP",
        licence: "CC BY-SA 4.0",
        generated: "2026-11-17",
        domains: 367,
        tags: ["unreliable", "trusted"],
      },
    ]),
  ),
  putDomainTags: vi.fn(),
  listDomainRules: () => new Promise(() => {}),
  putPrefs: vi.fn(async (prefs: import("../lib/api").PrefsUpdate) => ({
    articlePaywallCheck: "off",
    ...prefs,
  })),
  fetchSearch: vi.fn(),
  deleteDomainRule: vi.fn(() => Promise.reject(new Error("offline"))),
  deleteCustomBang: vi.fn(() => Promise.reject(new Error("offline"))),
}));
let qc: QueryClient;
let root: Root;
let container: HTMLDivElement;
let frame: FrameRequestCallback;
const originalClipboard = Object.getOwnPropertyDescriptor(navigator, "clipboard");
beforeEach(() => {
  vi.mocked(fetchSearch).mockReset();
  vi.mocked(putPrefs)
    .mockReset()
    .mockImplementation(async (p) => ({ ...DEFAULT_PREFS, ...p }));
  localStorage.clear();
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("requestAnimationFrame", (callback: FrameRequestCallback) => {
    frame = callback;
    return 1;
  });
  vi.stubGlobal("cancelAnimationFrame", vi.fn());
  Object.defineProperty(document.documentElement, "scrollHeight", {
    configurable: true,
    value: 3000,
  });
  notifyManager.setScheduler(queueMicrotask);
  qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  qc.setQueryData(authSessionQuery.queryKey, { authMode: "none", authenticated: true });
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, favicons: false });
  qc.setQueryData(lensesQuery.queryKey, []);
  qc.setQueryData(["domain-rules"], [{ id: 1, domain: "example.com", action: "block" }]);
  qc.setQueryData(
    ["bangs", "custom"],
    [{ trigger: "test", name: "Test", url: "https://example.com/{q}" }],
  );
  qc.setQueryData(["bangs", "search", ""], []);
  container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
});
afterEach(async () => {
  localStorage.clear();
  await act(async () => root.unmount());
  qc.clear();
  container.remove();
  if (originalClipboard) Object.defineProperty(navigator, "clipboard", originalClipboard);
  else Reflect.deleteProperty(navigator, "clipboard");
  vi.unstubAllGlobals();
  Reflect.deleteProperty(document.documentElement, "scrollHeight");
  notifyManager.setScheduler((callback) => setTimeout(callback, 0));
});
async function render() {
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <SettingsPage />
      </QueryClientProvider>,
    ),
  );
}

async function lensField(id: string, value: string) {
  const input = container.querySelector<HTMLInputElement | HTMLTextAreaElement>(`#${id}`)!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(
      id === "lens-name" ? HTMLInputElement.prototype : HTMLTextAreaElement.prototype,
      "value",
    )!.set!.call(input, value);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

test("pending lens saves lock the draft until the response arrives", async () => {
  let finish!: (lens: import("../gen/api").Lens) => void;
  vi.mocked(createLens).mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        finish = resolve;
      }),
  );
  await render();
  await lensField("lens-name", "Forums");
  await lensField("lens-domains", "example.com");
  await act(async () =>
    container
      .querySelector("#lenses form")!
      .dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })),
  );
  for (const id of ["lens-name", "lens-domains"]) {
    expect(container.querySelector<HTMLInputElement>(`#${id}`)!.disabled).toBe(true);
  }
  expect(
    container.querySelector<HTMLButtonElement>('#lenses button[type="submit"]')!.disabled,
  ).toBe(true);
  expect(container.querySelector("#lenses")?.textContent).toContain("Saving…");
  await act(async () => finish({ id: 3, name: "Forums", domains: ["example.com"] }));
  expect(container.querySelector<HTMLInputElement>("#lens-name")!.disabled).toBe(false);
  expect(container.querySelector("#lenses")?.textContent).toContain("Saved");
});

test("adding a starter preserves a half-written draft", async () => {
  vi.mocked(createLens).mockResolvedValueOnce({ id: 3, name: "Forums", domains: ["reddit.com"] });
  await render();
  await lensField("lens-name", "My reading");
  await lensField("lens-domains", "example.com");
  await act(async () =>
    [...container.querySelectorAll<HTMLButtonElement>("#lenses button")]
      .find((button) => button.textContent === "Add Forums")!
      .click(),
  );
  expect(container.querySelector<HTMLInputElement>("#lens-name")!.value).toBe("My reading");
  expect(container.querySelector<HTMLTextAreaElement>("#lens-domains")!.value).toBe("example.com");
});

test.each(["Forums", "Docs"])(
  "lens starter %s creates an editable lens and invalidates results",
  async (name) => {
    const lens = { id: 3, name, domains: ["example.com"] };
    vi.mocked(createLens).mockResolvedValue(lens);
    qc.setQueryData(["search", "old"], {});
    qc.setQueryData(["ai", "answer", "old"], {});
    await render();
    await act(async () =>
      [...container.querySelectorAll<HTMLButtonElement>("#lenses button")]
        .find((button) => button.textContent === `Add ${name}`)!
        .click(),
    );
    expect(createLens).toHaveBeenLastCalledWith(
      expect.objectContaining({ name, domains: expect.any(Array) }),
    );
    expect(vi.mocked(createLens).mock.calls.at(-1)![0].domains).toHaveLength(4);
    expect(qc.getQueryData(["search", "old"])).toBeUndefined();
    expect(qc.getQueryData(["ai", "answer", "old"])).toBeUndefined();
    expect(container.querySelector("#lenses")?.textContent).toContain("Saved");
  },
);

test("lenses create, edit and delete with submitted validation errors", async () => {
  const lens = { id: 3, name: "Forums", domains: ["example.com"] };
  vi.mocked(createLens).mockRejectedValueOnce(
    new ApiError(400, "invalid_domains", "Enter valid domains."),
  );
  await render();
  await lensField("lens-name", "Forums");
  await lensField("lens-domains", "bad domain");
  const submit = () =>
    act(async () =>
      container
        .querySelector("#lenses form")!
        .dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })),
    );
  await submit();
  expect(container.querySelector("#lens-error")?.textContent).toBe("Enter valid domains.");
  expect(container.querySelector("#lens-domains")?.getAttribute("aria-invalid")).toBe("true");
  expect(document.activeElement?.id).toBe("lens-domains");
  await lensField("lens-domains", "https://example.com/path\n\nsub.example.com");
  expect(container.querySelector("#lens-error")).toBeNull();
  vi.mocked(createLens).mockResolvedValue(lens);
  await submit();
  expect(createLens).toHaveBeenLastCalledWith({
    name: "Forums",
    domains: ["https://example.com/path", "sub.example.com"],
  });
  await act(async () => qc.setQueryData(lensesQuery.queryKey, [lens]));
  await act(async () =>
    container.querySelector<HTMLButtonElement>('[aria-label="Edit Forums"]')!.click(),
  );
  expect(container.querySelector<HTMLInputElement>("#lens-name")!.value).toBe("Forums");
  await lensField("lens-name", "Discussion");
  vi.mocked(updateLens).mockResolvedValue({ ...lens, name: "Discussion" });
  await submit();
  expect(updateLens).toHaveBeenLastCalledWith(3, { name: "Discussion", domains: ["example.com"] });
  await act(async () => qc.setQueryData(lensesQuery.queryKey, [lens]));
  vi.mocked(deleteLens).mockRejectedValueOnce(new Error("offline"));
  await act(async () =>
    container.querySelector<HTMLButtonElement>('[aria-label="Delete Forums"]')!.click(),
  );
  expect(container.querySelector("#lenses")?.textContent).toContain("Couldn't delete this lens.");
  vi.mocked(deleteLens).mockResolvedValue(undefined);
  await act(async () =>
    container.querySelector<HTMLButtonElement>('[aria-label="Delete Forums"]')!.click(),
  );
  expect(deleteLens).toHaveBeenLastCalledWith(3, expect.anything());
  expect(container.querySelector("#lenses")?.textContent).toContain("Deleted");
  await lensField("lens-name", "Next lens");
  expect(container.querySelector('#lenses [role="status"]')?.textContent).toBe("");
});

test.each([
  ["Remove rule for example.com", "Couldn't remove this rule."],
  ["Delete !test", "Couldn't delete this bang."],
])("%s reports a failed deletion and keeps the item", async (label, message) => {
  await render();
  await act(async () =>
    container.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)!.click(),
  );
  expect(container.querySelector('[role="alert"]')?.textContent).toContain(message);
  expect(container.querySelector(`button[aria-label="${label}"]`)).not.toBeNull();
});

test.each(["unavailable", "rejected"])(
  "%s clipboard selects the full value and offers manual copy",
  async (mode) => {
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value:
        mode === "unavailable"
          ? undefined
          : { writeText: () => Promise.reject(new Error("denied")) },
    });
    await render();
    await act(async () =>
      container.querySelector<HTMLButtonElement>('button[aria-label="Copy Search URL"]')!.click(),
    );
    const input = container.querySelector<HTMLInputElement>('input[aria-label="Search URL"]')!;
    expect(input).not.toBeNull();
    expect(document.activeElement).toBe(input);
    expect(input.selectionStart).toBe(0);
    expect(input.selectionEnd).toBe(input.value.length);
    expect(container.textContent).toContain("Press Ctrl+C to copy");
  },
);

test.each([
  [false, 400, 500, 200],
  [true, 400, 500, 200],
  [false, -100, 0, -100],
  [true, -100, 0, -100],
  [false, 100, 200, 0],
  [true, 100, 200, 0],
])(
  "section visibility keeps tabs in view (reduced motion: %s, left: %s, right: %s)",
  async (reducedMotion, left, right, delta) => {
    vi.stubGlobal("matchMedia", () => ({ matches: reducedMotion }));
    await render();
    const strip = container.querySelector<HTMLUListElement>("nav ul")!;
    const tab = container.querySelector<HTMLAnchorElement>('nav a[href="#domains"]')!;
    const scrollStrip = vi.fn();
    strip.scrollTo = scrollStrip;
    Object.defineProperty(strip, "clientWidth", { value: 300 });
    strip.getBoundingClientRect = () => ({ left: 0, right: 300 }) as DOMRect;
    tab.getBoundingClientRect = () => ({ left, right }) as DOMRect;
    strip.scrollLeft = 100;
    const pageScroll = vi.spyOn(window, "scrollTo");
    const section = container.querySelector<HTMLElement>("#domains")!;
    const links = () => container.querySelectorAll('nav [aria-current="location"]');
    expect(links()).toHaveLength(1);
    for (const id of ["appearance", "search", "domains", "lenses", "bangs", "browser"]) {
      const target = document.getElementById(id)!;
      target.getBoundingClientRect = () => ({ top: id === "domains" ? 24 : 500 }) as DOMRect;
      target.style.scrollMarginTop = "24px";
    }
    await act(async () => {
      window.dispatchEvent(new Event("scroll"));
      frame(0);
    });
    expect(links()[0].getAttribute("href")).toBe("#domains");
    if (delta) {
      expect(scrollStrip).toHaveBeenLastCalledWith({
        left: 100 + delta,
        behavior: reducedMotion ? "instant" : "smooth",
      });
    } else expect(scrollStrip).not.toHaveBeenCalled();
    expect(pageScroll).not.toHaveBeenCalled();
    pageScroll.mockRestore();
    const scroll = vi.fn();
    section.scrollIntoView = scroll;
    const push = vi.spyOn(window.history, "pushState");
    await act(async () =>
      container.querySelector<HTMLAnchorElement>('nav a[href="#domains"]')!.click(),
    );
    expect(scroll).toHaveBeenCalledOnce();
    expect(document.activeElement).toBe(section);
    expect(push).not.toHaveBeenCalled();
    push.mockRestore();
  },
);

test.each([
  ["bangs", 64, false, "bangs"],
  [null, 300, true, "browser"],
  ["bangs", 300, true, "bangs"],
  ["browser", 700, true, "browser"],
  [null, 24, false, "bangs"],
])(
  "tracks section tops and clamped tab targets (%s, %s, %s)",
  async (clicked, top, bottom, expected) => {
    vi.stubGlobal("scrollY", bottom ? 1200 : 800);
    Object.defineProperty(document.documentElement, "scrollHeight", {
      configurable: true,
      value: 2000,
    });
    vi.stubGlobal("innerHeight", 800);
    await render();
    for (const [index, id] of ["appearance", "search", "domains", "bangs", "browser"].entries()) {
      const section = container.querySelector<HTMLElement>(`#${id}`)!;
      section.style.scrollMarginTop = `${top === 24 ? 24 : 64}px`;
      section.getBoundingClientRect = () =>
        ({ top: top + (index - 3) * 240, bottom: top + (index - 3) * 240 + 200 }) as DOMRect;
      section.scrollIntoView = vi.fn();
    }
    if (clicked)
      await act(async () =>
        container.querySelector<HTMLAnchorElement>(`nav a[href="#${clicked}"]`)!.click(),
      );
    if (clicked)
      expect(container.querySelector('nav [aria-current="location"]')?.getAttribute("href")).toBe(
        `#${clicked}`,
      );
    await act(async () => {
      window.dispatchEvent(new Event("scroll"));
      frame(0);
    });
    expect(container.querySelector('nav [aria-current="location"]')?.getAttribute("href")).toBe(
      `#${expected}`,
    );
    if (clicked) expect(document.activeElement?.id).toBe(clicked);
    if (bottom && clicked) {
      await act(async () => {
        window.dispatchEvent(new Event("touchmove"));
        frame(0);
      });
      expect(container.querySelector('nav [aria-current="location"]')?.getAttribute("href")).toBe(
        "#browser",
      );
    }
  },
);

test("search tabs show locked Web and save the hidden set", async () => {
  await render();
  expect(container.textContent).toContain("Always on (locked)");
  expect(container.querySelector('button[aria-label="Web"]')).toBeNull();
  await act(async () =>
    container.querySelector<HTMLButtonElement>('button[aria-label="Images"]')!.click(),
  );
  expect(JSON.parse(localStorage.getItem("ze.tabs.hidden")!)).toEqual(["images"]);
});

test("site rules can be added with an action, changed and removed", async () => {
  qc.setQueryData(
    ["domain-rules"],
    [
      { id: 1, domain: "example.com", action: "block" },
      { id: 3, domain: "www.publisher.example", action: "block" },
    ],
  );
  vi.mocked(createDomainRule).mockImplementation(async (r) => ({ ...r, id: 2, createdAt: "" }));
  vi.mocked(deleteDomainRule).mockResolvedValue();
  await render();
  const input = container.querySelector<HTMLInputElement>("#block-domain")!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(
      input,
      "https://www.new.example/path",
    );
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  async function select(label: string, option: string) {
    await act(async () =>
      container.querySelector<HTMLButtonElement>('button[aria-label="' + label + '"]')!.click(),
    );
    await act(async () =>
      [
        ...[...document.querySelectorAll('[role="listbox"]')]
          .at(-1)!
          .querySelectorAll<HTMLElement>('[role="option"]'),
      ]
        .find((e) => e.textContent === option)!
        .click(),
    );
  }
  await select("Action for new site rule", "Raise");
  await act(async () =>
    input.closest("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })),
  );
  expect(createDomainRule).toHaveBeenCalledWith(
    {
      domain: "https://www.new.example/path",
      action: "raise",
    },
    expect.anything(),
  );
  await select("Action for example.com", "Pin");
  expect(createDomainRule).toHaveBeenCalledWith(
    { domain: "example.com", action: "pin" },
    expect.anything(),
  );
  await select("Action for www.publisher.example", "Pin");
  expect(createDomainRule).toHaveBeenCalledWith(
    { domain: "www.www.publisher.example", action: "pin" },
    expect.anything(),
  );
  await act(async () =>
    container
      .querySelector<HTMLButtonElement>('[aria-label="Remove rule for example.com"]')!
      .click(),
  );
  expect(deleteDomainRule).toHaveBeenCalledWith(1, expect.anything());
  expect(container.textContent).toContain("Saved");
});

test("places preference saves and turns off through the normal prefs mutation", async () => {
  await render();
  await act(async () =>
    container
      .querySelector<HTMLButtonElement>('button[aria-label="Show places for local searches"]')!
      .click(),
  );
  expect(vi.mocked(putPrefs)).toHaveBeenCalledWith(expect.objectContaining({ placesInWeb: false }));
  expect(qc.getQueryData(prefsQuery.queryKey)).toMatchObject({ placesInWeb: false });
});

test.each([
  ["Paywall", ["Label only", "Lower", "Hide"]],
  ["Cookie wall", ["Label only", "Lower", "Hide"]],
  ["Unreliable", ["Label only", "Lower", "Hide"]],
  ["Trusted", ["Label only", "Raise"]],
] as const)("%s effects offer only allowed choices", async (label, choices) => {
  await render();
  await act(async () =>
    container.querySelector<HTMLButtonElement>('[aria-label="' + label + ' effect"]')!.click(),
  );
  expect([...document.querySelectorAll('[role="option"]')].map((e) => e.textContent)).toEqual(
    choices,
  );
});
test("tag effects save and invalidate browser search pages", async () => {
  qc.setQueryData(["search", "cached"], { results: [] });
  await render();
  await act(async () =>
    container.querySelector<HTMLButtonElement>('[aria-label="Paywall effect"]')!.click(),
  );
  await act(async () =>
    [...document.querySelectorAll<HTMLElement>('[role="option"]')]
      .find((e) => e.textContent === "Hide")!
      .click(),
  );
  expect(putPrefs).toHaveBeenCalled();
  expect(qc.getQueryData<typeof DEFAULT_PREFS>(prefsQuery.queryKey)?.tagEffects.paywall).toBe(
    "hide",
  );
  expect(qc.getQueryData(["search", "cached"])).toBeUndefined();
});
test("typing a domain tags it, preserves existing notes, and supports adding and removing tags", async () => {
  qc.setQueryData(
    ["domain-tags"],
    [{ domain: "example.com", tags: ["consent-wall"], dismissed: ["unreliable"] }],
  );
  vi.mocked(putDomainTags).mockImplementation(async (input) => ({
    ...input,
    domain: "example.com",
  }));
  await render();
  const input = container.querySelector<HTMLInputElement>("#tag-domain")!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(
      input,
      "https://www.example.com/article",
    );
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await act(async () =>
    input.closest("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })),
  );
  expect(putDomainTags).toHaveBeenCalledWith(
    {
      domain: "https://www.example.com/article",
      tags: ["consent-wall", "paywall"],
      dismissed: ["unreliable"],
    },
    expect.anything(),
  );
  expect(container.querySelector('[aria-label="Remove Paywall from example.com"]')).not.toBeNull();
  await act(async () =>
    container.querySelector<HTMLButtonElement>('[aria-label="Add tag to example.com"]')!.click(),
  );
  await act(async () =>
    [...document.querySelectorAll<HTMLElement>('[role="option"]')]
      .find((e) => e.textContent === "Trusted")!
      .click(),
  );
  expect(qc.getQueryData(["domain-tags"])).toEqual([
    {
      domain: "example.com",
      tags: ["consent-wall", "paywall", "trusted"],
      dismissed: ["unreliable"],
    },
  ]);
  // Removing the last tag keeps the site while a dismissal remains.
  for (const label of ["Cookie wall", "Paywall", "Trusted", "Not unreliable"])
    await act(async () =>
      container
        .querySelector<HTMLButtonElement>('[aria-label="Remove ' + label + ' from example.com"]')!
        .click(),
    );
  expect(qc.getQueryData(["domain-tags"])).toEqual([]);
  expect(container.textContent).toContain("No tagged sites yet.");
});
test("failed tag saves preserve the existing site notes", async () => {
  qc.setQueryData(["domain-tags"], [{ domain: "example.com", tags: ["trusted"], dismissed: [] }]);
  vi.mocked(putDomainTags).mockRejectedValue(new Error("offline"));
  await render();
  await act(async () =>
    container
      .querySelector<HTMLButtonElement>('[aria-label="Remove Trusted from example.com"]')!
      .click(),
  );
  expect(container.textContent).toContain("Couldn't save site tags.");
  expect(qc.getQueryData(["domain-tags"])).toEqual([
    { domain: "example.com", tags: ["trusted"], dismissed: [] },
  ]);
});
test("a dismissal can be added for a site that lists tag", async () => {
  qc.setQueryData(["domain-tags"], []);
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, tagLists: ["wikipedia-rsp"] });
  vi.mocked(putDomainTags).mockImplementation(async (input) => ({ ...input, domain: "rt.com" }));
  await render();
  const input = container.querySelector<HTMLInputElement>("#tag-domain")!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(
      input,
      "rt.com",
    );
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await act(async () =>
    container.querySelector<HTMLButtonElement>('[aria-label="Tag for new site"]')!.click(),
  );
  const options = [...document.querySelectorAll<HTMLElement>('[role="option"]')];
  // Only tags a bundled list gives can be dismissed.
  expect(options.map((o) => o.textContent)).not.toContain("No paywall");
  await act(async () => options.find((e) => e.textContent === "Not unreliable")!.click());
  await act(async () =>
    input.closest("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })),
  );
  expect(putDomainTags).toHaveBeenCalledWith(
    { domain: "rt.com", tags: [], dismissed: ["unreliable"] },
    expect.anything(),
  );
  expect(
    container.querySelector('[aria-label="Remove Not unreliable from rt.com"]'),
  ).not.toBeNull();
});
test("reputation lists are off by default and switch individually", async () => {
  await render();
  const toggle = () =>
    container.querySelector<HTMLButtonElement>(
      '[role="switch"][aria-label="Wikipedia perennial sources"]',
    )!;
  expect(container.textContent).toContain("Lists are other people's judgements.");
  expect(container.textContent).toContain("367 sites · CC BY-SA 4.0");
  expect(toggle().getAttribute("aria-checked")).toBe("false");
  await act(async () => toggle().click());
  expect(putPrefs).toHaveBeenLastCalledWith(
    expect.objectContaining({ tagLists: ["wikipedia-rsp"] }),
  );
  expect(toggle().getAttribute("aria-checked")).toBe("true");
  await act(async () => toggle().click());
  expect(putPrefs).toHaveBeenLastCalledWith(expect.objectContaining({ tagLists: [] }));
  vi.mocked(putPrefs).mockRejectedValueOnce(new Error("offline"));
  await act(async () => toggle().click());
  expect(container.textContent).toContain("Couldn't save lists.");
  expect(toggle().getAttribute("aria-checked")).toBe("false");
});
test("list switches wait for the saved prefs instead of saving defaults", async () => {
  qc.removeQueries({ queryKey: prefsQuery.queryKey });
  qc.setQueryDefaults(prefsQuery.queryKey, { queryFn: () => Promise.reject(new Error("offline")) });
  await render();
  expect(
    container.querySelector('[role="switch"][aria-label="Wikipedia perennial sources"]'),
  ).toBeNull();
  expect(container.textContent).toContain("Couldn't load lists.");
  expect(container.querySelector('[aria-label="Paywall effect"]')).toBeNull();
  expect(container.textContent).toContain("Couldn't load tag effects.");
  expect(putPrefs).not.toHaveBeenCalled();
});

const homeMatches: SearchResponse = {
  hidden: 0,
  query: "Ghent",
  results: Array.from({ length: 6 }, (_, i) => ({
    id: String(i),
    kind: "place",
    title: i === 0 ? "Ghent, East Flanders, Belgium" : `Place ${i}`,
    url: "https://openstreetmap.org/node/1",
    host: "openstreetmap.org",
    displayUrl: "",
    snippet: "",
    sources: [],
    place: {
      lat: 51.05 + i / 100,
      lon: 3.72,
      category: "city",
      countryCode: "be",
      country: "Belgium",
      address: "Ghent, Belgium",
    },
  })),
  answers: [],
  suggestions: [],
  corrections: [],
  degraded: [],
  tookMs: 0,
};
async function typeHome(value: string) {
  await act(async () => {
    const input = container.querySelector<HTMLInputElement>("#home-area")!;
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
}
async function findHome() {
  await act(async () =>
    container
      .querySelector<HTMLFormElement>('form[aria-labelledby="home-area-label"]')!
      .dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })),
  );
}

test("home area searches only on Find, limits matches, saves and clears with result invalidation", async () => {
  vi.mocked(fetchSearch).mockResolvedValue(homeMatches);
  const invalidate = vi.spyOn(qc, "removeQueries");
  await render();
  await typeHome("G");
  await typeHome("Ghent");
  expect(fetchSearch).not.toHaveBeenCalled();
  await findHome();
  expect(fetchSearch).toHaveBeenCalledOnce();
  expect(fetchSearch).toHaveBeenCalledWith({ q: "Ghent", type: "maps" }, expect.any(AbortSignal));
  const matches = container.querySelectorAll<HTMLButtonElement>(
    '[aria-label="Home area matches"] button',
  );
  expect(matches).toHaveLength(5);
  let finish!: (p: Prefs) => void;
  vi.mocked(putPrefs).mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        finish = resolve;
      }),
  );
  await act(async () => matches[0].click());
  expect(document.activeElement?.id).toBe("home-area");
  expect(container.textContent).toContain("Saving");
  const saved = vi.mocked(putPrefs).mock.calls[0][0];
  expect(saved.homeArea).toEqual({
    label: "Ghent",
    lat: 51.05,
    lon: 3.72,
    countryCode: "be",
    country: "Belgium",
  });
  await act(async () => finish({ ...DEFAULT_PREFS, ...saved }));
  expect(container.textContent).toContain("Saved");
  expect(qc.getQueryData<Prefs>(prefsQuery.queryKey)?.homeArea?.label).toBe("Ghent");
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ["search"], type: "inactive" });
  const clear = [...container.querySelectorAll<HTMLButtonElement>("button")].find(
    (b) => b.textContent === "Clear",
  )!;
  await act(async () => clear.click());
  expect(document.activeElement?.id).toBe("home-area");
  expect(qc.getQueryData<Prefs>(prefsQuery.queryKey)?.homeArea).toBeUndefined();
  expect(vi.mocked(putPrefs).mock.calls.at(-1)?.[0].homeArea).toBeUndefined();
  expect(fetchSearch).toHaveBeenCalledOnce();
});

test.each(["empty", "failed", "degraded"])(
  "home lookup %s state has no automatic retry",
  async (state) => {
    if (state === "failed") vi.mocked(fetchSearch).mockRejectedValue(new Error("down"));
    else if (state === "degraded")
      vi.mocked(fetchSearch).mockResolvedValue({
        ...homeMatches,
        results: [],
        degraded: [{ provider: "SearXNG", engine: "photon", reason: "unavailable" }],
      });
    else vi.mocked(fetchSearch).mockResolvedValue({ ...homeMatches, results: [] });
    await render();
    await typeHome("Ghent");
    await findHome();
    expect(fetchSearch).toHaveBeenCalledOnce();
    expect(container.textContent).toContain(
      state === "empty" ? "No places found" : "Couldn't find places",
    );
    if (state !== "empty") {
      vi.mocked(fetchSearch).mockResolvedValue(homeMatches);
      const retry = [...container.querySelectorAll<HTMLButtonElement>("button")].find(
        (b) => b.textContent === "Retry lookup",
      )!;
      await act(async () => retry.click());
      expect(fetchSearch).toHaveBeenCalledTimes(2);
      expect(container.querySelector('[aria-label="Home area matches"]')).not.toBeNull();
    }
  },
);

test.each(["street", "city"])(
  "failed %s home save rolls back, reports error and retries the picked place",
  async (kind) => {
    vi.mocked(fetchSearch).mockResolvedValue({
      ...homeMatches,
      results: [
        {
          ...homeMatches.results[0],
          title: kind === "street" ? "Street 9" : "Ghent, East Flanders, Belgium",
          place:
            kind === "street"
              ? {
                  ...homeMatches.results[0].place!,
                  category: "Wohnstraße",
                  locality: "Ghent",
                  isAddress: true,
                }
              : { lat: 51.05, lon: 3.72 },
        },
      ],
    });
    vi.mocked(putPrefs).mockRejectedValueOnce(new Error("offline"));
    await render();
    await typeHome("Street 9 Ghent");
    await findHome();
    await act(async () =>
      container
        .querySelector<HTMLButtonElement>('[aria-label="Home area matches"] button')!
        .click(),
    );
    expect(container.textContent).toContain("Couldn't save");
    expect(qc.getQueryData<Prefs>(prefsQuery.queryKey)?.homeArea).toBeUndefined();
    const retry = [...container.querySelectorAll<HTMLButtonElement>("button")].find(
      (b) => b.textContent === "Retry",
    )!;
    await act(async () => retry.click());
    expect(qc.getQueryData<Prefs>(prefsQuery.queryKey)?.homeArea?.label).toBe("Ghent");
    if (kind === "city")
      expect(qc.getQueryData<Prefs>(prefsQuery.queryKey)?.homeArea?.country).toBe("Belgium");
    expect(fetchSearch).toHaveBeenCalledOnce();
  },
);

test("article paywall checks setting saves, enables paywall dismissal, and rolls back on failure", async () => {
  qc.setQueryData(["domain-tags"], []);
  qc.setQueryData(["paywall-checks", "h1"], { restricted: ["h1"] });
  await render();

  const trigger = container.querySelector<HTMLButtonElement>(
    '[aria-label="Check articles for paywalls"]',
  )!;
  expect(trigger.textContent).toContain("Off");
  expect(container.textContent).toContain("up to three eligible result links per page");

  let finishSave!: (p: Prefs) => void;
  vi.mocked(putPrefs).mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        finishSave = resolve;
      }),
  );

  await act(async () => trigger.click());
  const newsOpt = [...document.querySelectorAll<HTMLElement>('[role="option"]')].find(
    (o) => o.textContent === "News only",
  )!;
  await act(async () => newsOpt.click());
  expect(container.textContent).toContain("Saving…");

  await act(async () =>
    finishSave({ ...DEFAULT_PREFS, favicons: false, articlePaywallCheck: "news" }),
  );
  expect(putPrefs).toHaveBeenLastCalledWith(
    expect.objectContaining({ articlePaywallCheck: "news" }),
  );
  expect(qc.getQueryData(["paywall-checks", "h1"])).toBeUndefined();
  expect(container.textContent).toContain("Saved");

  // Turning paywall checks on exposes "No paywall" dismissal even without BPC enabled.
  await act(async () =>
    container.querySelector<HTMLButtonElement>('[aria-label="Tag for new site"]')!.click(),
  );
  expect([...document.querySelectorAll('[role="option"]')].map((o) => o.textContent)).toContain(
    "No paywall",
  );
  // Close the tag dropdown before opening the paywall check dropdown.
  await act(async () =>
    container.querySelector<HTMLButtonElement>('[aria-label="Tag for new site"]')!.click(),
  );

  // Failed save restores the persisted value and reports an error.
  vi.mocked(putPrefs).mockRejectedValueOnce(new Error("offline"));
  await act(async () => trigger.click());
  const bothOpt = [...document.querySelectorAll<HTMLElement>('[role="option"]')].find(
    (o) => o.textContent === "Web and News",
  )!;
  await act(async () => bothOpt.click());
  expect(qc.getQueryData<Prefs>(prefsQuery.queryKey)?.articlePaywallCheck).toBe("news");
  expect(trigger.textContent).toContain("News only");
  expect(container.textContent).toContain("Couldn't save article paywall checks.");
});

test("overlapping paywall preference saves serialize and cannot undo a later opt-out", async () => {
  qc.setQueryData(["domain-tags"], []);
  await render();

  const trigger = container.querySelector<HTMLButtonElement>(
    '[aria-label="Check articles for paywalls"]',
  )!;
  let resolveFirst!: (p: Prefs) => void;
  let resolveSecond!: (p: Prefs) => void;
  vi.mocked(putPrefs)
    .mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveFirst = resolve;
        }),
    )
    .mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveSecond = resolve;
        }),
    );

  // Rapidly switch Off -> News only -> Off while the first save is pending.
  await act(async () => trigger.click());
  const pick = (label: string) =>
    [...document.querySelectorAll<HTMLElement>('[role="option"]')].find(
      (o) => o.textContent === label,
    )!;
  await act(async () => pick("News only").click());
  await act(async () => trigger.click());
  await act(async () => pick("Off").click());

  // Second save waits behind the first (serialized scope), and optimistic state is Off.
  expect(putPrefs).toHaveBeenCalledTimes(1);
  expect(qc.getQueryData<Prefs>(prefsQuery.queryKey)?.articlePaywallCheck).toBe("off");

  // Even when the first save resolves with "news", it must not overwrite "off".
  await act(async () =>
    resolveFirst({ ...DEFAULT_PREFS, favicons: false, articlePaywallCheck: "news" }),
  );
  expect(qc.getQueryData<Prefs>(prefsQuery.queryKey)?.articlePaywallCheck).toBe("off");
  expect(putPrefs).toHaveBeenCalledTimes(2);
  expect(putPrefs).toHaveBeenLastCalledWith(
    expect.objectContaining({ articlePaywallCheck: "off" }),
  );

  await act(async () =>
    resolveSecond({ ...DEFAULT_PREFS, favicons: false, articlePaywallCheck: "off" }),
  );
  expect(qc.getQueryData<Prefs>(prefsQuery.queryKey)?.articlePaywallCheck).toBe("off");
  expect(trigger.textContent).toContain("Off");
});

test("an unrelated queued save immediately reflects a pending and confirmed opt-out", async () => {
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, articlePaywallCheck: "news" });
  qc.setQueryData(["domain-tags"], []);
  await render();
  const trigger = container.querySelector<HTMLButtonElement>(
    '[aria-label="Check articles for paywalls"]',
  )!;
  const favicons = container.querySelector<HTMLButtonElement>(
    'button[aria-label="Show site icons"]',
  )!;
  let resolveOptOut!: (p: Prefs) => void;
  let resolveFavicons!: (p: Prefs) => void;
  vi.mocked(putPrefs)
    .mockImplementationOnce(() => new Promise((resolve) => (resolveOptOut = resolve)))
    .mockImplementationOnce(() => new Promise((resolve) => (resolveFavicons = resolve)));

  await act(async () => trigger.click());
  const off = [...document.querySelectorAll<HTMLElement>('[role="option"]')].find(
    (o) => o.textContent === "Off",
  )!;
  await act(async () => {
    off.click();
    favicons.click();
  });
  expect(trigger.textContent).toContain("Off");
  expect(putPrefs).toHaveBeenCalledTimes(1);
  expect(qc.getQueryData<Prefs>(prefsQuery.queryKey)?.favicons).toBe(false);

  await act(async () => resolveOptOut({ ...DEFAULT_PREFS, articlePaywallCheck: "off" }));
  expect(trigger.textContent).toContain("Off");
  expect(putPrefs).toHaveBeenCalledTimes(2);
  const faviconPayload = vi.mocked(putPrefs).mock.calls[1][0];
  expect(faviconPayload).not.toHaveProperty("articlePaywallCheck");
  expect(faviconPayload.favicons).toBe(false);
  await act(async () =>
    resolveFavicons({ ...DEFAULT_PREFS, ...faviconPayload, articlePaywallCheck: "off" }),
  );
  expect(trigger.textContent).toContain("Off");
});

test("two consecutive failed paywall saves restore the server-confirmed value and unrelated saves omit paywall pref", async () => {
  qc.setQueryData(["domain-tags"], []);
  await render();

  const trigger = container.querySelector<HTMLButtonElement>(
    '[aria-label="Check articles for paywalls"]',
  )!;
  let rejectFirst!: (err: Error) => void;
  let rejectSecond!: (err: Error) => void;
  vi.mocked(putPrefs)
    .mockImplementationOnce(
      () =>
        new Promise((_, reject) => {
          rejectFirst = reject;
        }),
    )
    .mockImplementationOnce(
      () =>
        new Promise((_, reject) => {
          rejectSecond = reject;
        }),
    );

  const pick = (label: string) =>
    [...document.querySelectorAll<HTMLElement>('[role="option"]')].find(
      (o) => o.textContent === label,
    )!;
  await act(async () => trigger.click());
  await act(async () => pick("News only").click());
  await act(async () => trigger.click());
  await act(async () => pick("Web and News").click());

  await act(async () => rejectFirst(new Error("offline")));
  await act(async () => rejectSecond(new Error("offline")));
  // Must roll back to the server-confirmed "off", not the first failed optimistic "news".
  expect(qc.getQueryData<Prefs>(prefsQuery.queryKey)?.articlePaywallCheck).toBe("off");
  expect(trigger.textContent).toContain("Off");

  // Unrelated preference save (e.g. toggling Places in Web) must omit articlePaywallCheck
  // so a stale device cannot re-enable checks turned off on another device.
  qc.setQueryData(prefsQuery.queryKey, {
    ...DEFAULT_PREFS,
    favicons: false,
    articlePaywallCheck: "news",
  });
  await render();
  vi.mocked(putPrefs).mockImplementationOnce(async (p) => ({
    ...DEFAULT_PREFS,
    ...p,
    articlePaywallCheck: "off", // server reports opt-out from another device
  }));
  await act(async () =>
    container
      .querySelector<HTMLButtonElement>('button[aria-label="Show places for local searches"]')!
      .click(),
  );
  const sentPayload = vi.mocked(putPrefs).mock.calls.at(-1)![0];
  expect("articlePaywallCheck" in sentPayload).toBe(false);
  expect(qc.getQueryData<Prefs>(prefsQuery.queryKey)?.articlePaywallCheck).toBe("off");

  // Retrying a failed Search preference save after opting out of paywall checks
  // must merge only the edited Search field over current prefs, never re-sending "news".
  qc.setQueryData(prefsQuery.queryKey, {
    ...DEFAULT_PREFS,
    favicons: false,
    articlePaywallCheck: "news",
  });
  await render();
  vi.mocked(putPrefs).mockRejectedValueOnce(new Error("offline"));
  await act(async () =>
    container
      .querySelector<HTMLButtonElement>('button[aria-label="Show places for local searches"]')!
      .click(),
  );
  // Now opt out in Site Tags before clicking Retry in Search.
  vi.mocked(putPrefs).mockImplementationOnce(async (p) => ({ ...DEFAULT_PREFS, ...p }));
  await act(async () => trigger.click());
  await act(async () => pick("Off").click());
  expect(qc.getQueryData<Prefs>(prefsQuery.queryKey)?.articlePaywallCheck).toBe("off");

  vi.mocked(putPrefs).mockImplementationOnce(async (p) => ({
    ...DEFAULT_PREFS,
    ...p,
    articlePaywallCheck: "off",
  }));
  const searchRetry = [...container.querySelectorAll<HTMLButtonElement>("#search button")].find(
    (b) => b.textContent === "Retry",
  )!;
  await act(async () => searchRetry.click());
  const retryPayload = vi.mocked(putPrefs).mock.calls.at(-1)![0];
  expect(retryPayload.placesInWeb).toBe(false);
  expect("articlePaywallCheck" in retryPayload).toBe(false);
  expect(qc.getQueryData<Prefs>(prefsQuery.queryKey)?.articlePaywallCheck).toBe("off");
});

test("back-to-back unrelated saves and overlapping failed opt-out preserve server paywall policy and error state", async () => {
  qc.setQueryData(["domain-tags"], []);
  qc.setQueryData(prefsQuery.queryKey, {
    ...DEFAULT_PREFS,
    favicons: true,
    placesInWeb: true,
    articlePaywallCheck: "news",
  });
  await render();

  // Sol R4 P2 repro: two unrelated saves queued back-to-back before re-render where the
  // first gets "off" from another device must never include articlePaywallCheck in either PUT.
  let resolveFirst!: (p: Prefs) => void;
  let resolveSecond!: (p: Prefs) => void;
  vi.mocked(putPrefs)
    .mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveFirst = resolve;
        }),
    )
    .mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveSecond = resolve;
        }),
    );

  const faviconsSwitch = container.querySelector<HTMLButtonElement>(
    'button[aria-label="Show site icons"]',
  )!;
  const placesSwitch = container.querySelector<HTMLButtonElement>(
    'button[aria-label="Show places for local searches"]',
  )!;
  await act(async () => {
    faviconsSwitch.click();
    placesSwitch.click();
  });

  const firstPayload = vi.mocked(putPrefs).mock.calls.at(-1)![0];
  expect("articlePaywallCheck" in firstPayload).toBe(false);
  expect(firstPayload.favicons).toBe(false);

  await act(async () =>
    resolveFirst({
      ...DEFAULT_PREFS,
      ...firstPayload,
      articlePaywallCheck: "off",
    }),
  );

  const secondPayload = vi.mocked(putPrefs).mock.calls.at(-1)![0];
  expect("articlePaywallCheck" in secondPayload).toBe(false);
  expect(secondPayload.favicons).toBe(false);
  expect(secondPayload.placesInWeb).toBe(false);

  await act(async () =>
    resolveSecond({
      ...DEFAULT_PREFS,
      ...secondPayload,
      articlePaywallCheck: "off",
    }),
  );
  expect(qc.getQueryData<Prefs>(prefsQuery.queryKey)?.articlePaywallCheck).toBe("off");

  // Opus R4 minor: failed paywall opt-out overlapping a succeeding tag-effect save keeps
  // the paywall error visible and restores server-confirmed "news".
  qc.setQueryData(prefsQuery.queryKey, {
    ...DEFAULT_PREFS,
    favicons: true,
    placesInWeb: true,
    articlePaywallCheck: "news",
  });
  await render();

  let rejectPaywall!: (err: Error) => void;
  vi.mocked(putPrefs)
    .mockImplementationOnce(
      () =>
        new Promise((_, reject) => {
          rejectPaywall = reject;
        }),
    )
    .mockImplementationOnce(async (p) => ({
      ...DEFAULT_PREFS,
      ...p,
      articlePaywallCheck: "news",
    }));

  const paywallTrigger = container.querySelector<HTMLButtonElement>(
    '[aria-label="Check articles for paywalls"]',
  )!;
  const effectTrigger = container.querySelector<HTMLButtonElement>(
    '[aria-label="Paywall effect"]',
  )!;
  const pick = (label: string) =>
    [...document.querySelectorAll<HTMLElement>('[role="option"]')].find(
      (o) => o.textContent === label,
    )!;

  await act(async () => paywallTrigger.click());
  await act(async () => pick("Off").click());
  await act(async () => effectTrigger.click());
  await act(async () => pick("Lower").click());

  await act(async () => rejectPaywall(new Error("offline")));

  expect(qc.getQueryData<Prefs>(prefsQuery.queryKey)?.articlePaywallCheck).toBe("news");
  expect(paywallTrigger.textContent).toContain("News only");
  expect(container.textContent).toContain("Couldn't save article paywall checks.");
  expect(container.textContent).toContain("Saved");
});

test("results language shares the expected option order and preserves legacy saved values", async () => {
  const langTrigger = () => {
    const label = [...container.querySelectorAll("label")].find(
      (el) => el.textContent === "Results language",
    )!;
    return container.querySelector<HTMLButtonElement>(`#${CSS.escape(label.htmlFor)}`)!;
  };
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <SettingsPage />
      </QueryClientProvider>,
    ),
  );
  await act(async () => langTrigger().click());
  const labels = [...document.querySelectorAll<HTMLElement>('[role="option"]')].map(
    (o) => o.textContent,
  );
  expect(labels).toEqual([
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
  await act(async () => langTrigger().click());

  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, favicons: false, language: "nl-BE" });
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <SettingsPage />
      </QueryClientProvider>,
    ),
  );
  expect(langTrigger().textContent).toContain("nl-BE");
});
