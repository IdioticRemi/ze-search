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
