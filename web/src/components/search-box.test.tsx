// @vitest-environment jsdom
import { notifyManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, createRef } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import type { Bang, Definition } from "../gen/api";
import { DEFAULT_PREFS, prefsQuery, ratesQuery } from "../lib/queries";
import { fetchSuggestions, getDefinition, getRates, lookupBang, searchBangs } from "../lib/api";
import {
  clearInMemorySearchHistory,
  getHistoryState,
  recordSearchHistory,
  setSearchHistoryEnabled,
} from "../lib/history";
import { SearchBox, type SearchBoxHandle } from "./search-box";

const navigate = vi.hoisted(() => vi.fn());
vi.mock("@tanstack/react-router", () => ({ useNavigate: () => navigate }));
vi.mock("../lib/api", async (original) => ({
  ...(await original<typeof import("../lib/api")>()),
  fetchSuggestions: vi.fn(() => Promise.resolve([])),
  getRates: vi.fn(() => new Promise(() => {})),
  lookupBang: vi.fn(),
  searchBangs: vi.fn(() => Promise.resolve([])),
  getDefinition: vi.fn(),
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
beforeEach(() => {
  notifyManager.setScheduler(queueMicrotask);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("requestAnimationFrame", () => 0);
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  vi.stubGlobal("matchMedia", () => ({ matches: true }));
  navigate.mockClear();
  localStorage.clear();
  clearInMemorySearchHistory();
  vi.mocked(fetchSuggestions).mockReset().mockResolvedValue([]);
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
  localStorage.clear();
  clearInMemorySearchHistory();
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

test("a definition appears once typing pauses, and never for older text", async () => {
  vi.useFakeTimers();
  qc.setQueryData(["bangs", "lookup", "w"], null);
  const pending = new Map<string, (d: Definition) => void>();
  vi.mocked(getDefinition)
    .mockReset()
    .mockImplementation((word) => new Promise((resolve) => pending.set(word, resolve)));
  const entry = (word: string): Definition => ({
    groups: [
      {
        word,
        partOfSpeech: "noun",
        senses: [{ definition: `what ${word} means`, synonyms: ["other"] }],
      },
    ],
  });
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <SearchBox />
      </QueryClientProvider>,
    ),
  );
  const input = container.querySelector("textarea")!;
  const card = () => container.querySelector('[aria-label="Definition"]');
  const settle = () => act(async () => vi.advanceTimersByTime(150));
  await act(async () => input.focus());

  for (const text of ["define c", "define ca", "define cat"]) await typeInto(input, text);
  expect(getDefinition).not.toHaveBeenCalled();
  await settle();
  expect([...pending.keys()]).toEqual(["cat"]);

  // The answer for "cat" arrives after the text moved on.
  await typeInto(input, "define dog");
  await act(async () => pending.get("cat")!(entry("cat")));
  expect(card()).toBeNull();
  await settle();
  expect(card()).toBeNull();
  await act(async () => pending.get("dog")!(entry("dog")));
  expect(card()?.textContent).toContain("what dog means");
  expect(card()!.closest("[hidden]")).toBeNull();

  // A synonym needs no submitted search and leaves the text alone.
  await act(async () => card()!.querySelector<HTMLButtonElement>("li button")!.click());
  await act(async () => pending.get("other")!(entry("other")));
  expect(card()?.textContent).toContain("what other means");
  expect(input.value).toBe("define dog");
  expect(navigate).not.toHaveBeenCalled();

  // An unknown word shows nothing; other text asks nothing.
  await typeInto(input, "define function in python");
  await settle();
  await act(async () => pending.get("function in python")!({ groups: [] }));
  expect(card()).toBeNull();
  for (const text of ["dog", "define dog !w", "!w define dog"]) {
    await typeInto(input, text);
    await settle();
    expect(card(), text).toBeNull();
  }
  expect(getDefinition).toHaveBeenCalledTimes(4);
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
  const listHidden = () =>
    container.querySelector('[role="listbox"]')!.closest("[hidden]") !== null;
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

test("history on with remote suggestions off shows recent and prefix matches with zero suggestion requests", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  const owner = "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa";
  const now = Date.now();
  setSearchHistoryEnabled(owner, true);
  recordSearchHistory(owner, "rust axum", now - 3_000);
  recordSearchHistory(owner, "sqlite wal", now - 2_000);
  recordSearchHistory(owner, "rust tutorial", now - 1_000);
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, favicons: false, suggestions: false });

  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <SearchBox historyOwner={owner} />
      </QueryClientProvider>,
    ),
  );
  const input = container.querySelector("textarea")!;
  await act(async () => input.focus());
  expect(container.textContent).toContain("Recent searches · On this device");
  expect([...container.querySelectorAll('[role="option"]')].map((o) => o.textContent)).toEqual([
    "rust tutorial",
    "sqlite wal",
    "rust axum",
  ]);

  await typeInto(input, "rust");
  await act(async () => vi.advanceTimersByTime(300));
  expect(fetchSuggestions).not.toHaveBeenCalled();
  expect([...container.querySelectorAll('[role="option"]')].map((o) => o.textContent)).toEqual([
    "rust tutorial",
    "rust axum",
  ]);

  // ArrowDown previews, Escape restores typed, Enter selects and navigates.
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }));
  });
  expect(input.value).toBe("rust tutorial");
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
  });
  expect(input.value).toBe("rust");
  // After Escape closes the list, first ArrowDown reopens without selecting.
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }));
  });
  expect(input.value).toBe("rust");
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }));
  });
  expect(input.value).toBe("rust tutorial");
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }));
  });
  expect(input.value).toBe("rust axum");
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
  });
  expect(navigate).toHaveBeenLastCalledWith({
    to: "/search",
    search: { q: "rust axum", type: undefined, lens: undefined },
  });
});

test("a pasted credential never reaches autocomplete, and suggestions resume for ordinary text", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, favicons: false, suggestions: true });
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <SearchBox />
      </QueryClientProvider>,
    ),
  );
  const input = container.querySelector("textarea")!;
  await act(async () => input.focus());
  await typeInto(input, `401 with ghp_${"F".repeat(24)}`);
  await act(async () => vi.advanceTimersByTime(300));
  expect(fetchSuggestions).not.toHaveBeenCalled();

  await typeInto(input, "401 unauthorized");
  await act(async () => vi.advanceTimersByTime(300));
  expect(vi.mocked(fetchSuggestions).mock.calls.map((c) => c[0])).toEqual(["401 unauthorized"]);
});

test("held text never leaves through a debounce or a bang lookup", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, favicons: false, suggestions: true });
  vi.mocked(searchBangs).mockClear();
  vi.mocked(lookupBang).mockClear();
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <SearchBox />
      </QueryClientProvider>,
    ),
  );
  const input = container.querySelector("textarea")!;
  const wait = () => act(async () => vi.advanceTimersByTime(300));
  const error = "Error: boom\n    at load (/home/alice/app.js:1:1)";
  await act(async () => input.focus());

  // Dropped text and a phone keyboard's clipboard button fire no paste event.
  await typeInto(input, "fix ");
  await typeInto(input, `fix ${error}`);
  await wait();
  expect(container.textContent).toContain("fix Error: boom");
  expect(container.textContent).toContain("Search for just the error?");
  // The pause that settles the paste must not send it once it is replaced.
  await typeInto(input, "cats");
  await wait();
  expect(container.textContent).not.toContain("Search for just the error?");

  // Replacing text that starts the same hides part of what was inserted.
  await typeInto(input, "Error: ENOENT ");
  await typeInto(input, "Error: ENOENT /tmp/db");
  await wait();
  expect(container.textContent).toContain("Search for just the error?");
  // Once declined, more words typed in one go don't ask again.
  await act(async () =>
    [...container.querySelectorAll("button")]
      .find((b) => b.textContent === "Keep original")!
      .click(),
  );
  await typeInto(input, "Error: ENOENT /tmp/db undefined");
  await wait();
  expect(container.textContent).not.toContain("Search for just the error?");
  await typeInto(input, "cats");

  // An ordinary paste that shares a word with it brings nothing back.
  await typeInto(input, "app.js:1 loader");
  await wait();
  expect(container.textContent).not.toContain("Search for just the error?");

  // Undo brings it back on one line, and holds it again.
  Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(
    input,
    "/home/alice/app.js",
  );
  await act(async () =>
    input.dispatchEvent(new InputEvent("input", { bubbles: true, inputType: "historyUndo" })),
  );
  await wait();
  await typeInto(input, "/home/alice/app");
  await wait();
  await typeInto(input, `!ghp_${"F".repeat(24)}`);
  await wait();
  await typeInto(input, `!ghp_${"F".repeat(24)} x`);
  await wait();
  expect(vi.mocked(fetchSuggestions).mock.calls.map((c) => c[0])).toEqual([
    "cats",
    "app.js:1 loader",
  ]);
  expect(searchBangs).not.toHaveBeenCalled();
  expect(lookupBang).not.toHaveBeenCalled();
});

test("merges labeled local history and remote suggestions without duplicates and supports remove/clear", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  const owner = "none";
  const now = Date.now();
  setSearchHistoryEnabled(owner, true);
  recordSearchHistory(owner, "rust tutorial", now - 2_000);
  recordSearchHistory(owner, "rust axum", now - 1_000);
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, favicons: false, suggestions: true });
  qc.setQueryData(["suggest", "rust"], ["rust axum", "rust examples", "RUST TUTORIAL"]);

  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <SearchBox historyOwner={owner} />
      </QueryClientProvider>,
    ),
  );
  const input = container.querySelector("textarea")!;
  await act(async () => input.focus());
  await typeInto(input, "rust");
  await act(async () => vi.advanceTimersByTime(150));

  expect(container.textContent).toContain("Recent searches · On this device");
  expect(container.textContent).toContain("Suggestions");
  expect([...container.querySelectorAll('[role="option"]')].map((o) => o.textContent)).toEqual([
    "rust axum",
    "rust tutorial",
    "rust examples",
  ]);

  // Remove a single history item without closing the listbox.
  await act(async () =>
    container
      .querySelector<HTMLButtonElement>('[aria-label="Remove rust axum from history"]')!
      .click(),
  );
  expect(getHistoryState(owner).entries.map((e) => e.q)).toEqual(["rust tutorial"]);
  expect(input.getAttribute("aria-expanded")).toBe("true");

  // Clear all history items without closing remote suggestions.
  await act(async () =>
    [...container.querySelectorAll("button")].find((b) => b.textContent === "Clear all")!.click(),
  );
  expect(getHistoryState(owner).entries).toEqual([]);
  expect(container.textContent).not.toContain("Recent searches · On this device");
  expect([...container.querySelectorAll('[role="option"]')].map((o) => o.textContent)).toContain(
    "rust examples",
  );
});

test("submitting a bang does not record history and activating a bang chip hides history", async () => {
  const owner = "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa";
  const now = Date.now();
  const ref = createRef<SearchBoxHandle>();
  setSearchHistoryEnabled(owner, true);
  recordSearchHistory(owner, "rust axum", now - 1_000);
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
        <SearchBox ref={ref} historyOwner={owner} />
      </QueryClientProvider>,
    ),
  );
  const input = container.querySelector("textarea")!;
  await act(async () => input.focus());
  expect(container.querySelectorAll('[role="option"]')).toHaveLength(1);
  // Submitting a bang must not record history.
  const origLocation = window.location;
  const assign = vi.fn();
  Object.defineProperty(window, "location", {
    configurable: true,
    value: {
      href: origLocation.href,
      origin: origLocation.origin,
      pathname: origLocation.pathname,
      search: origLocation.search,
      hash: origLocation.hash,
      assign,
    },
  });
  try {
    await typeInto(input, "!w rust");
    await act(async () => {
      input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
    });
    expect(assign).toHaveBeenCalledTimes(1);
    expect(getHistoryState(owner).entries.map((e) => e.q)).toEqual(["rust axum"]);
  } finally {
    Object.defineProperty(window, "location", { configurable: true, value: origLocation });
  }
  await act(async () => ref.current!.insertBang("w"));
  expect(container.querySelectorAll('[role="option"]')).toHaveLength(0);
});

test("autoFocus does not immediately open empty recent searches, while pointerDown does", async () => {
  const owner = "none";
  setSearchHistoryEnabled(owner, true);
  recordSearchHistory(owner, "recent item", Date.now() - 1_000);
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, favicons: false, suggestions: false });

  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <SearchBox autoFocus historyOwner={owner} />
      </QueryClientProvider>,
    ),
  );
  const input = container.querySelector("textarea")!;
  // Initial mount (even with autoFocus) keeps the empty recent-searches dropdown closed.
  expect(container.querySelector('[role="listbox"]')?.closest("[hidden]")).not.toBeNull();

  // Subsequent manual focus / pointerDown opens it.
  await act(async () => {
    input.dispatchEvent(new Event("pointerdown", { bubbles: true }));
  });
  expect(container.querySelector('[role="listbox"]')?.closest("[hidden]")).toBeNull();
  expect(container.querySelector('[role="group"]')?.getAttribute("aria-labelledby")).toBeTruthy();
  expect([...container.querySelectorAll('[role="option"]')].map((o) => o.textContent)).toEqual([
    "recent item",
  ]);
});

test("clearing history in another tab resets a previewed input term even when a remote duplicate exists", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  const owner = "none";
  setSearchHistoryEnabled(owner, true);
  recordSearchHistory(owner, "private saved term", Date.now() - 1_000);
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, favicons: false, suggestions: true });
  qc.setQueryData(["suggest", "priv"], ["private saved term"]);

  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <SearchBox historyOwner={owner} />
      </QueryClientProvider>,
    ),
  );
  const input = container.querySelector("textarea")!;
  await act(async () => input.focus());
  await typeInto(input, "priv");
  await act(async () => vi.advanceTimersByTime(150));
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }));
  });
  expect(input.value).toBe("private saved term");

  // Simulate another tab clearing history (remote duplicate becomes visible).
  const key = "ze.history.v1.none";
  localStorage.setItem(key, JSON.stringify({ v: 1, enabled: true, entries: [] }));
  await act(async () => {
    window.dispatchEvent(new StorageEvent("storage", { key }));
  });
  expect(input.value).toBe("priv");
  expect(input.getAttribute("aria-activedescendant")).toBeNull();
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
  });
  expect(navigate).toHaveBeenLastCalledWith({
    to: "/search",
    search: { q: "priv", type: undefined, lens: undefined },
  });
});

test("failed history removal or clear in the combobox reports an alert and keeps readable items", async () => {
  const owner = "none";
  const now = Date.now();
  setSearchHistoryEnabled(owner, true);
  recordSearchHistory(owner, "rust axum", now - 1_000);
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, favicons: false, suggestions: false });

  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <SearchBox historyOwner={owner} />
      </QueryClientProvider>,
    ),
  );
  const input = container.querySelector("textarea")!;
  await act(async () => input.focus());
  expect(container.querySelectorAll('[role="option"]')).toHaveLength(1);

  const setSpy = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new Error("quota");
  });
  const removeSpy = vi.spyOn(Storage.prototype, "removeItem").mockImplementation(() => {
    throw new Error("denied");
  });
  try {
    await act(async () =>
      container
        .querySelector<HTMLButtonElement>('[aria-label="Remove rust axum from history"]')!
        .click(),
    );
    expect(container.querySelector('[role="alert"]')?.textContent).toContain(
      "Could not remove this entry",
    );
    expect([...container.querySelectorAll('[role="option"]')].map((o) => o.textContent)).toEqual([
      "rust axum",
    ]);

    await act(async () =>
      [...container.querySelectorAll("button")].find((b) => b.textContent === "Clear all")!.click(),
    );
    expect(container.querySelector('[role="alert"]')?.textContent).toContain(
      "Could not clear saved history",
    );
    expect([...container.querySelectorAll('[role="option"]')].map((o) => o.textContent)).toEqual([
      "rust axum",
    ]);
  } finally {
    setSpy.mockRestore();
    removeSpy.mockRestore();
  }
});

test("hover highlights without overwriting input or hijacking Enter, submit button matches keyboard preview, blur clears selection, and duplicate remote suggestions never trap ArrowDown", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, favicons: false, suggestions: true });
  qc.setQueryData(["suggest", "ru"], ["rust one", "rust one", "rust two"]);

  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <SearchBox historyOwner="none" />
      </QueryClientProvider>,
    ),
  );
  const input = container.querySelector("textarea")!;
  await act(async () => input.focus());
  await typeInto(input, "ru");
  await act(async () => vi.advanceTimersByTime(150));

  // Duplicate remote suggestions are deduplicated.
  const opts = () => [...container.querySelectorAll<HTMLElement>('[role="option"]')];
  expect(opts().map((o) => o.textContent)).toEqual(["rust one", "rust two"]);

  // Hover highlights row without replacing input text or hijacking Enter.
  await act(async () => {
    opts()[1].dispatchEvent(new MouseEvent("mousemove", { bubbles: true }));
  });
  expect(opts()[1].getAttribute("aria-selected")).toBe("true");
  expect(input.value).toBe("ru");
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
  });
  expect(navigate).toHaveBeenLastCalledWith({
    to: "/search",
    search: { q: "ru", type: undefined, lens: undefined },
  });

  // Reopen, ArrowDown steps through both unique options cleanly and previews text.
  await act(async () => input.focus());
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }));
  });
  expect(input.value).toBe("rust one");
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }));
  });
  expect(input.value).toBe("rust two");
  // ArrowDown from last wraps to -1 (typed), then back to first ("rust one").
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }));
  });
  expect(input.value).toBe("ru");
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }));
  });
  expect(input.value).toBe("rust one");

  // Clicking the submit button submits the previewed value (matching Enter) and keeps it in the input.
  await act(async () => {
    container
      .querySelector("form")!
      .dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  });
  expect(navigate).toHaveBeenLastCalledWith({
    to: "/search",
    search: { q: "rust one", type: undefined, lens: undefined },
  });
  expect(input.value).toBe("rust one");

  // Moving the mouse after ArrowDown preview keeps the previewed text instead of discarding it,
  // and ArrowDown wrap still restores the original typed query.
  await act(async () => input.focus());
  await typeInto(input, "ru");
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }));
  });
  expect(input.value).toBe("rust one");
  await act(async () => {
    opts()[1].dispatchEvent(new MouseEvent("mousemove", { bubbles: true }));
  });
  expect(input.value).toBe("rust one");
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }));
  });
  expect(input.value).toBe("ru");

  // Grouped path: hovering a remote suggestion while history is shown preserves history preview,
  // and clearing history in another tab still reverts the input back to typed.
  const owner = "none";
  setSearchHistoryEnabled(owner, true);
  recordSearchHistory(owner, "rust saved", Date.now() - 1_000);
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <SearchBox historyOwner={owner} />
      </QueryClientProvider>,
    ),
  );
  await act(async () => input.focus());
  await typeInto(input, "ru");
  await act(async () => vi.advanceTimersByTime(150));
  expect(opts().map((o) => o.textContent)).toEqual(["rust saved", "rust one", "rust two"]);
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }));
  });
  expect(input.value).toBe("rust saved");
  await act(async () => {
    opts()[1].dispatchEvent(new MouseEvent("mousemove", { bubbles: true }));
  });
  expect(input.value).toBe("rust saved");
  const key = "ze.history.v1.none";
  localStorage.setItem(key, JSON.stringify({ v: 1, enabled: true, entries: [] }));
  await act(async () => {
    window.dispatchEvent(new StorageEvent("storage", { key }));
  });
  expect(input.value).toBe("ru");

  // Blur clears selection so refocusing doesn't resurrect an old preview.
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }));
  });
  expect(input.value).toBe("rust two");
  await act(async () => input.blur());
  await act(async () => input.focus());
  expect(input.value).toBe("ru");
});

test("a failed bang lookup keeps the bang as text, and a late one can't undo a newer choice", async () => {
  const ref = createRef<SearchBoxHandle>();
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <SearchBox ref={ref} />
      </QueryClientProvider>,
    ),
  );
  const input = container.querySelector("textarea")!;
  vi.stubGlobal("requestAnimationFrame", (run: () => void) => (run(), 0));
  const bang = { name: "Bang", domain: "example.com", url: "", source: "custom" };
  vi.mocked(lookupBang).mockResolvedValueOnce({ ...bang, trigger: "old" });
  await act(async () => ref.current!.insertBang("old"));
  expect(container.querySelector('[aria-label^="Bang active"]')).not.toBeNull();
  await typeInto(input, "css !important rules");
  vi.mocked(lookupBang).mockRejectedValueOnce(new Error("offline"));
  await act(async () => ref.current!.insertBang("zz"));
  expect(input.value).toBe("!zz css !important rules");
  expect(container.querySelector('[aria-label^="Bang active"]')).toBeNull();
  expect(document.activeElement).toBe(input);

  let finish!: (bang: Bang) => void;
  vi.mocked(lookupBang).mockReturnValueOnce(new Promise((done) => (finish = done)));
  await act(async () => ref.current!.insertBang("late"));
  await act(async () => ref.current!.clearBang());
  await act(async () => finish({ ...bang, trigger: "late" }));
  expect(input.value).toBe("css !important rules");
  expect(container.querySelector('[aria-label^="Bang active"]')).toBeNull();
});
