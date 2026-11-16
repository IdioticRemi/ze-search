// @vitest-environment jsdom
import { notifyManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import { DEFAULT_PREFS, prefsQuery } from "../lib/queries";
import { createDomainRule, deleteDomainRule, putDomainTags, putPrefs } from "../lib/api";
import { SettingsPage } from "./settings";
import { putPrefs } from "../lib/api";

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

  createDomainRule: vi.fn(),
  listDomainTags: vi.fn(() => Promise.resolve([])),
  putDomainTags: vi.fn(),
  putPrefs: vi.fn(async (prefs) => prefs),
  listDomainRules: () => new Promise(() => {}),
  putPrefs: vi.fn(async (prefs: import("../gen/api").Prefs) => prefs),
  deleteDomainRule: vi.fn(() => Promise.reject(new Error("offline"))),
  deleteCustomBang: vi.fn(() => Promise.reject(new Error("offline"))),
}));
let qc: QueryClient;
let root: Root;
let container: HTMLDivElement;
let frame: FrameRequestCallback;
const originalClipboard = Object.getOwnPropertyDescriptor(navigator, "clipboard");
beforeEach(() => {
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
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, favicons: false });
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
    for (const id of ["appearance", "search", "domains", "bangs", "browser"]) {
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
  expect(vi.mocked(putPrefs)).toHaveBeenCalledWith(
    expect.objectContaining({ placesInWeb: false }),
    expect.anything(),
  );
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
  qc.setQueryData(["domain-tags"], [{ domain: "example.com", tags: ["consent-wall"] }]);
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
    { domain: "https://www.example.com/article", tags: ["consent-wall", "paywall"] },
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
    { domain: "example.com", tags: ["consent-wall", "paywall", "trusted"] },
  ]);
  for (const label of ["Cookie wall", "Paywall", "Trusted"])
    await act(async () =>
      container
        .querySelector<HTMLButtonElement>('[aria-label="Remove ' + label + ' from example.com"]')!
        .click(),
    );
  expect(qc.getQueryData(["domain-tags"])).toEqual([]);
  expect(container.textContent).toContain("No tagged sites yet.");
});
test("failed tag saves preserve the existing site notes", async () => {
  qc.setQueryData(["domain-tags"], [{ domain: "example.com", tags: ["trusted"] }]);
  vi.mocked(putDomainTags).mockRejectedValue(new Error("offline"));
  await render();
  await act(async () =>
    container
      .querySelector<HTMLButtonElement>('[aria-label="Remove Trusted from example.com"]')!
      .click(),
  );
  expect(container.textContent).toContain("Couldn't save site tags.");
  expect(qc.getQueryData(["domain-tags"])).toEqual([{ domain: "example.com", tags: ["trusted"] }]);
});
