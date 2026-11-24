// @vitest-environment jsdom
import { notifyManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, createRef } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import { DEFAULT_PREFS, prefsQuery, ratesQuery } from "../lib/queries";
import { getRates } from "../lib/api";
import { SearchBox, type SearchBoxHandle } from "./search-box";

const navigate = vi.hoisted(() => vi.fn());
vi.mock("@tanstack/react-router", () => ({ useNavigate: () => navigate }));
vi.mock("../lib/api", async (original) => ({
  ...(await original<typeof import("../lib/api")>()),
  getRates: vi.fn(() => new Promise(() => {})),
}));
vi.mock("../lib/instant", async (original) => ({
  ...(await original<typeof import("../lib/instant")>()),
  deviceContext: () => ({
    now: new Date("2026-11-17T12:00:00Z"),
    timeZone: "Europe/Brussels",
    locale: "en-US",
  }),
}));
let qc: QueryClient;
let root: Root;
let container: HTMLDivElement;
let frames: FrameRequestCallback[];
beforeEach(() => {
  notifyManager.setScheduler(queueMicrotask);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  frames = [];
  vi.stubGlobal("requestAnimationFrame", (callback: FrameRequestCallback) => frames.push(callback));
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  vi.stubGlobal("matchMedia", () => ({ matches: true }));
  navigate.mockClear();
  vi.mocked(getRates)
    .mockReset()
    .mockReturnValue(new Promise(() => {}));
  qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, favicons: false });
  container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  qc.clear();
  container.remove();
  vi.unstubAllGlobals();
  vi.useRealTimers();
  notifyManager.setScheduler((callback) => setTimeout(callback, 0));
});

test("new searches from results preserve the lens and vertical, without carrying lang", async () => {
  window.history.replaceState(null, "", "/search?q=cats&type=images&lens=3&lang=nl");
  try {
    await act(async () =>
      root.render(
        <QueryClientProvider client={qc}>
          <SearchBox initial="cats" type="images" lens="3" />
        </QueryClientProvider>,
      ),
    );
    const input = container.querySelector("textarea")!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(
        input,
        "dogs",
      );
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () =>
      input.dispatchEvent(
        new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }),
      ),
    );
    expect(navigate).toHaveBeenLastCalledWith({
      to: "/search",
      search: { q: "dogs", type: "images", lens: "3" },
    });
    expect("lang" in navigate.mock.calls.at(-1)![0].search).toBe(false);
  } finally {
    window.history.replaceState(null, "", "/");
  }
});

test.each(["composing", "Safari 229"])(
  "%s keys leave IME candidates and the bang chip alone",
  async (mode) => {
    const ref = createRef<SearchBoxHandle>();
    qc.setQueryData(["suggest", "cats"], ["cats and dogs"]);
    qc.setQueryData(
      ["bangs", "suggest", "w"],
      [
        {
          trigger: "w",
          name: "Wikipedia",
          domain: "wikipedia.org",
          url: "https://wikipedia.org/{q}",
          source: "builtin",
        },
      ],
    );
    qc.setQueryData(["bangs", "lookup", "w"], {
      trigger: "w",
      name: "Wikipedia",
      domain: "wikipedia.org",
      url: "https://wikipedia.org/{q}",
      source: "builtin",
    });
    const render = (initial: string) =>
      act(async () =>
        root.render(
          <QueryClientProvider client={qc}>
            <SearchBox key={initial} initial={initial} ref={ref} />
          </QueryClientProvider>,
        ),
      );
    const send = async (input: HTMLTextAreaElement, key: string) => {
      const event = new KeyboardEvent("keydown", {
        key,
        bubbles: true,
        cancelable: true,
        isComposing: mode === "composing",
        keyCode: mode === "Safari 229" ? 229 : 0,
      });
      await act(async () => {
        input.dispatchEvent(event);
      });
      expect(event.defaultPrevented).toBe(false);
    };
    await render("cats");
    let input = container.querySelector("textarea")!;
    await act(async () => input.focus());
    for (const key of ["ArrowDown", "ArrowUp", "Escape", "Enter"]) {
      await send(input, key);
      expect(input.value).toBe("cats");
      expect(input.getAttribute("aria-expanded")).toBe("true");
      expect(document.activeElement).toBe(input);
    }
    expect(navigate).not.toHaveBeenCalled();
    await render("!w");
    input = container.querySelector("textarea")!;
    await act(async () => input.focus());
    await send(input, "Tab");
    expect(container.querySelector('[aria-label^="Bang active"]')).toBeNull();
    await act(async () => ref.current!.insertBang("w"));
    input.setSelectionRange(0, 0);
    await send(input, "Backspace");
    expect(container.querySelector('[aria-label^="Bang active"]')).not.toBeNull();
  },
);

test("Enter submits without a newline, pasted lines become spaces, and Backspace restores the bang", async () => {
  const ref = createRef<SearchBoxHandle>();
  qc.setQueryData(["bangs", "lookup", "w"], {
    trigger: "w",
    name: "Wikipedia",
    domain: "wikipedia.org",
    url: "https://wikipedia.org/{q}",
    source: "builtin",
  });
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <SearchBox initial="cats" ref={ref} />
      </QueryClientProvider>,
    ),
  );
  const input = container.querySelector("textarea")!;
  const enter = new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true });
  await act(async () => input.dispatchEvent(enter));
  expect(enter.defaultPrevented).toBe(true);
  expect(input.value).toBe("cats");
  expect(navigate).toHaveBeenCalledWith({ to: "/search", search: { q: "cats", type: undefined } });
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(
      input,
      "cats\nand\r\ndogs",
    );
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  expect(input.value).toBe("cats and dogs");
  await act(async () => ref.current!.insertBang("w"));
  expect(container.querySelector('[aria-label^="Bang active"]')).not.toBeNull();
  input.setSelectionRange(0, 0);
  const backspace = new KeyboardEvent("keydown", {
    key: "Backspace",
    bubbles: true,
    cancelable: true,
  });
  await act(async () => input.dispatchEvent(backspace));
  await act(async () => frames.splice(0).forEach((callback) => callback(0)));
  expect(backspace.defaultPrevented).toBe(true);
  expect(container.querySelector('[aria-label^="Bang active"]')).toBeNull();
  expect(input.value).toBe("!w cats and dogs");
  expect(input.selectionStart).toBe(2);
});

const typeInto = (input: HTMLTextAreaElement, text: string) =>
  act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(input, text);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });

test.each(["cached", "loading", "disabled", "failed"])("currency dropdown: %s", async (state) => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  qc.setQueryData(prefsQuery.queryKey, {
    ...DEFAULT_PREFS,
    suggestions: false,
    currencyRates: state !== "disabled",
  });
  const snapshot = { base: "EUR", date: "2026-11-16", rates: { USD: 1.1014 } };
  if (state === "cached") qc.setQueryData(ratesQuery.queryKey, snapshot);
  if (state === "failed") vi.mocked(getRates).mockRejectedValue(new Error("offline"));
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <SearchBox />
      </QueryClientProvider>,
    ),
  );
  const input = container.querySelector("textarea")!;
  await act(async () => input.focus());
  await typeInto(input, "100 usd to eur");
  const row = () => container.querySelector("[data-instant]");
  if (state === "cached") expect(row()?.textContent).toContain("90.79 EUR");
  else expect(row()).toBeNull();
  await act(async () => vi.advanceTimersByTime(150));
  expect(getRates).toHaveBeenCalledTimes(state === "loading" || state === "failed" ? 1 : 0);
  await typeInto(input, "1000 usd to eur");
  await act(async () => vi.advanceTimersByTime(150));
  expect(getRates).toHaveBeenCalledTimes(state === "loading" || state === "failed" ? 1 : 0);
  if (state === "loading") {
    await act(async () => qc.setQueryData(ratesQuery.queryKey, snapshot));
    expect(row()?.textContent).toContain("907.94 EUR");
    expect(row()?.textContent).toContain("ECB reference rate, 16 Nov 2026");
  }
  if (state === "disabled" || state === "failed") expect(row()).toBeNull();
  await typeInto(input, "cats");
  expect(row()).toBeNull();
});

test("an instant answer row appears while typing, arrow keys skip it, and Enter still searches", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  qc.setQueryData(["suggest", "2+2"], ["2+2 song"]);
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <SearchBox />
      </QueryClientProvider>,
    ),
  );
  const input = container.querySelector("textarea")!;
  await act(async () => input.focus());
  await typeInto(input, "2+2");
  const row = container.querySelector("[data-instant]")!;
  expect(row.getAttribute("role")).toBe("presentation");
  expect(row.textContent).toContain("= 4");
  expect(container.querySelector('[role="listbox"]')!.hasAttribute("hidden")).toBe(false);
  // Suggestions arrive after the debounce; the row stays first.
  await act(async () => vi.advanceTimersByTime(200));
  expect(container.querySelector('[role="option"]')?.textContent).toContain("2+2 song");
  const key = (k: string) =>
    act(async () => {
      input.dispatchEvent(
        new KeyboardEvent("keydown", { key: k, bubbles: true, cancelable: true }),
      );
    });
  await key("ArrowDown");
  expect(input.value).toBe("2+2 song");
  expect(input.getAttribute("aria-activedescendant")).toMatch(/-0$/);
  await key("ArrowUp");
  expect(input.value).toBe("2+2");
  await key("Enter");
  expect(navigate).toHaveBeenCalledWith({ to: "/search", search: { q: "2+2", type: undefined } });
  vi.useRealTimers();
});

test("the instant answer opens the list without suggestions and is hidden with a bang", async () => {
  const ref = createRef<SearchBoxHandle>();
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, favicons: false, suggestions: false });
  qc.setQueryData(["bangs", "lookup", "w"], {
    trigger: "w",
    name: "Wikipedia",
    domain: "wikipedia.org",
    url: "https://wikipedia.org/{q}",
    source: "builtin",
  });
  const render = (initial = "") =>
    act(async () =>
      root.render(
        <QueryClientProvider client={qc}>
          <SearchBox key={initial} initial={initial} ref={ref} />
        </QueryClientProvider>,
      ),
    );
  const listHidden = () => container.querySelector('[role="listbox"]')!.hasAttribute("hidden");
  const row = () => container.querySelector("[data-instant]");
  await render();
  let input = container.querySelector("textarea")!;
  await act(async () => input.focus());
  await typeInto(input, "15% of 80");
  expect(row()?.textContent).toContain("= 12");
  expect(listHidden()).toBe(false);
  expect(input.getAttribute("aria-expanded")).toBe("false");
  // Escape closes it like any open list.
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
  });
  expect(listHidden()).toBe(true);

  for (const text of ["2+2 !w", "!", "!w"]) {
    await typeInto(input, text);
    expect(row(), text).toBeNull();
  }
  await typeInto(input, "2+2");
  expect(row()).not.toBeNull();
  await act(async () => ref.current!.insertBang("w"));
  expect(container.querySelector('[aria-label^="Bang active"]')).not.toBeNull();
  expect(row()).toBeNull();
  // A typed leading bang becomes the chip too, and the row stays hidden.
  await render("x");
  input = container.querySelector("textarea")!;
  await act(async () => input.focus());
  await typeInto(input, "!w 2+2");
  expect(container.querySelector('[aria-label^="Bang active"]')).not.toBeNull();
  expect(row()).toBeNull();

  // On the results page the card shows the unedited query; editing brings the row back.
  await render("2+2");
  input = container.querySelector("textarea")!;
  await act(async () => input.focus());
  expect(row()).toBeNull();
  await typeInto(input, "2+3");
  expect(row()?.textContent).toContain("= 5");
});
