// @vitest-environment jsdom
import { notifyManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import { DEFAULT_PREFS, prefsQuery } from "../lib/queries";
import { SettingsPage } from "./settings";

vi.mock("../lib/device", () => ({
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
  deleteDomainRule: vi.fn(() => Promise.reject(new Error("offline"))),
  deleteCustomBang: vi.fn(() => Promise.reject(new Error("offline"))),
}));
let qc: QueryClient;
let root: Root;
let container: HTMLDivElement;
let onIntersect: IntersectionObserverCallback;
const originalClipboard = Object.getOwnPropertyDescriptor(navigator, "clipboard");
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      constructor(callback: IntersectionObserverCallback) {
        onIntersect = callback;
      }
      observe() {}
      disconnect() {}
    },
  );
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
  await act(async () => root.unmount());
  qc.clear();
  container.remove();
  if (originalClipboard) Object.defineProperty(navigator, "clipboard", originalClipboard);
  else Reflect.deleteProperty(navigator, "clipboard");
  vi.unstubAllGlobals();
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
  ["Unblock example.com", "Couldn't unblock this site."],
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

test("section visibility updates aria-current and section links focus without history entries", async () => {
  await render();
  const section = container.querySelector<HTMLElement>("#domains")!;
  const links = () => container.querySelectorAll('nav [aria-current="location"]');
  expect(links()).toHaveLength(1);
  await act(async () =>
    onIntersect(
      [
        {
          target: section,
          isIntersecting: true,
          intersectionRatio: 1,
          time: 0,
          boundingClientRect: section.getBoundingClientRect(),
          intersectionRect: section.getBoundingClientRect(),
          rootBounds: null,
        },
      ],
      {} as IntersectionObserver,
    ),
  );
  expect(links()[0].getAttribute("href")).toBe("#domains");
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
});
