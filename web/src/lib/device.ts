import { useSyncExternalStore } from "react";

// Device-local presentation preferences. They live in localStorage (not the
// server) so a phone and a desktop can differ, and so the boot script can
// apply them before first paint.

export type Theme = "system" | "light" | "dark" | "black";
export type Density = "comfortable" | "compact";

const listeners = new Set<() => void>();
const dark = window.matchMedia("(prefers-color-scheme: dark)");

function read<T extends string>(key: string, allowed: readonly T[], fallback: T): T {
  try {
    const v = localStorage.getItem(key);
    return allowed.includes(v as T) ? (v as T) : fallback;
  } catch {
    return fallback;
  }
}

const THEMES = ["system", "light", "dark", "black"] as const;
const DENSITIES = ["comfortable", "compact"] as const;

export const getTheme = () => read<Theme>("ze.theme", THEMES, "system");
export const getDensity = () => read<Density>("ze.density", DENSITIES, "comfortable");

function apply() {
  const t = getTheme();
  const el = document.documentElement;
  el.classList.toggle("dark", t === "dark" || t === "black" || (t === "system" && dark.matches));
  el.classList.toggle("black", t === "black");
  document
    .querySelector('meta[name="theme-color"]')
    ?.setAttribute(
      "content",
      t === "black" ? "#000000" : el.classList.contains("dark") ? "#111113" : "#fafaf9",
    );
  el.dataset.density = getDensity();
}

function write(key: string, value: string) {
  try {
    localStorage.setItem(key, value);
  } catch {
    // private mode / storage disabled: still apply for this session
  }
  apply();
  listeners.forEach((l) => l());
}

export const setTheme = (t: Theme) => write("ze.theme", t);
export const setDensity = (d: Density) => write("ze.density", d);

dark.addEventListener("change", apply);
window.addEventListener("storage", (e) => {
  if (e.key?.startsWith("ze.")) {
    apply();
    listeners.forEach((l) => l());
  }
});

function subscribe(l: () => void) {
  listeners.add(l);
  return () => listeners.delete(l);
}

export const useTheme = () => useSyncExternalStore(subscribe, getTheme);
export const useDensity = () => useSyncExternalStore(subscribe, getDensity);
