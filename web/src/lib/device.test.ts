// @vitest-environment jsdom
/// <reference types="node" />
import { runInNewContext } from "node:vm";
import { afterAll, afterEach, beforeAll, beforeEach, expect, test, vi } from "vite-plus/test";
import html from "../../index.html?raw";
import type { Theme } from "./device";

let device: typeof import("./device");
const media = { matches: false, addEventListener: vi.fn() };
const boot = /<script id="ze-boot">([\s\S]*?)<\/script>/.exec(html)![1];

beforeAll(async () => {
  vi.stubGlobal("matchMedia", () => media);
  device = await import("./device");
});
beforeEach(() => {
  localStorage.clear();
  document.documentElement.className = "";
  document.head.innerHTML = '<meta name="theme-color" content="#fafaf9">';
});
afterEach(() => {
  localStorage.clear();
});
afterAll(() => vi.unstubAllGlobals());

test("accent matches the saved preference at first paint and falls back to vermilion", () => {
  for (const value of [...device.ACCENTS, "invalid", ""]) {
    localStorage.setItem("ze.accent", value);
    runInNewContext(boot, {
      localStorage,
      matchMedia: () => media,
      document,
      location: { pathname: "/" },
    });
    expect(document.documentElement.dataset.accent).toBe(device.getAccent());
    expect(device.getAccent()).toBe(value === "invalid" || !value ? "vermilion" : value);
  }
});

test.each([
  { theme: "light", systemDark: true, color: "#fafaf9", dark: false },
  { theme: "dark", systemDark: false, color: "#111113", dark: true },
  { theme: "black", systemDark: false, color: "#000000", dark: true },
  { theme: "system", systemDark: false, color: "#fafaf9", dark: false },
  { theme: "system", systemDark: true, color: "#111113", dark: true },
])(
  "$theme (system dark: $systemDark) matches browser chrome at boot and on change",
  ({ theme, systemDark, color, dark }) => {
    media.matches = systemDark;
    localStorage.setItem("ze.theme", theme);
    runInNewContext(boot, {
      localStorage,
      matchMedia: () => media,
      document,
      location: { pathname: "/" },
    });
    const check = () => {
      expect(document.querySelector('meta[name="theme-color"]')?.getAttribute("content")).toBe(
        color,
      );
      expect(document.documentElement.classList.contains("dark")).toBe(dark);
      expect(document.documentElement.classList.contains("black")).toBe(theme === "black");
    };
    check();
    device.setTheme(theme === "light" ? "black" : "light");
    device.setTheme(theme as Theme);
    check();
  },
);

test.each([
  { state: null, search: "?q=cats", want: "/api/search?q=cats" },
  { state: null, search: "?q=cats&lang=nl", want: "/api/search?q=cats&lang=nl" },
  {
    state: { zeProfile: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa" },
    search: "?q=cats&lang=nl",
    want: "/api/search?q=cats&lang=nl&_p=prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
  },
])(
  "boot search prefetch binds a restored entry to its owning profile ($want)",
  ({ state, search, want }) => {
    const fetch = vi.fn(() => Promise.resolve(new Response("{}")));
    const win: { __zeBoot?: { search: string } } = {};
    runInNewContext(boot, {
      localStorage,
      matchMedia: () => media,
      document,
      location: { pathname: "/search", search },
      history: { state },
      fetch,
      window: win,
    });
    expect(fetch).toHaveBeenCalledWith(
      want,
      expect.objectContaining({ headers: { Accept: "application/json" } }),
    );
    expect(win.__zeBoot?.search).toBe(want.slice("/api/search".length));
  },
);

test.each([
  { search: "?q=cats&compare=1", skip: true },
  { search: "?q=cats&type=web&compare=1", skip: true },
  { search: "?q=cats&type=bogus&compare=1", skip: true },
  { search: "?q=cats&%63ompare=1", skip: true },
  { search: "?q=cats&type=images&type=web&compare=1", skip: true },
  { search: "?q=cats&compare=1&type=images", skip: false },
  { search: "?q=cats&compare=1&page=2", skip: false },
  { search: "?q=cats&compare=1&compare=0", skip: false },
])("boot search prefetch compare handling ($search -> skip=$skip)", ({ search, skip }) => {
  const fetch = vi.fn(() => Promise.resolve(new Response("{}")));
  const win: { __zeBoot?: { search: string } } = {};
  runInNewContext(boot, {
    localStorage,
    matchMedia: () => media,
    document,
    location: { pathname: "/search", search },
    history: { state: null },
    fetch,
    window: win,
  });
  if (skip) {
    expect(fetch).not.toHaveBeenCalled();
    expect(win.__zeBoot).toBeUndefined();
  } else {
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(win.__zeBoot?.search).toBe(search);
  }
});

test.each([
  ['["images"]', ["images"]],
  ['["web","junk","images","images"]', ["images"]],
  ["{}", []],
  ["null", []],
  ["broken", []],
])("hidden tabs sanitise %s", (stored, expected) => {
  localStorage.setItem("ze.tabs.hidden", stored);
  expect(device.getHiddenTabs()).toEqual(expected);
  device.setTabHidden("images", true);
  expect(device.getHiddenTabs()).toEqual(["images"]);
  device.setTabHidden("web", true);
  expect(device.getHiddenTabs()).toEqual(["images"]);
  device.setTabHidden("images", false);
  expect(device.getHiddenTabs()).toEqual([]);
});

test("hidden tabs survive unavailable storage for the session", () => {
  const write = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new Error("disabled");
  });
  device.setTabHidden("images", true);
  expect(device.getHiddenTabs()).toEqual(["images"]);
  device.setTabHidden("images", false);
  write.mockRestore();
});

test.each([
  ["Android", null, "device"],
  ["Desktop", null, "osm"],
  ["Android", "google", "google"],
  ["Desktop", "apple", "apple"],
  ["Desktop", "device", "osm"],
  ["Android", "junk", "device"],
])("maps preference on %s with %s", (agent, stored, expected) => {
  vi.spyOn(navigator, "userAgent", "get").mockReturnValue(agent);
  if (stored) localStorage.setItem("ze.maps", stored);
  expect(device.getMapsTarget()).toBe(expected);
  device.setMapsTarget("google");
  expect(device.getMapsTarget()).toBe("google");
  vi.restoreAllMocks();
});
