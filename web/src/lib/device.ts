import { isVerticalId, VERTICALS, type VerticalId } from "./verticals";
import { useSyncExternalStore } from "react";

// Device-local presentation preferences. They live in localStorage (not the
// server) so a phone and a desktop can differ, and so the boot script can
// apply them before first paint.

export type Theme = "system" | "light" | "dark" | "black";
export type Density = "comfortable" | "compact";
export const ACCENTS = ["vermilion", "ember", "coral", "blue"] as const;
export type Accent = (typeof ACCENTS)[number];

const session = new Map<string, string>();
const listeners = new Set<() => void>();
const dark = window.matchMedia?.("(prefers-color-scheme: dark)");

function read<T extends string>(key: string, allowed: readonly T[], fallback: T): T {
  try {
    const v = session.get(key) ?? localStorage.getItem(key);
    return allowed.includes(v as T) ? (v as T) : fallback;
  } catch {
    return fallback;
  }
}

const THEMES = ["system", "light", "dark", "black"] as const;
const DENSITIES = ["comfortable", "compact"] as const;

export const getTheme = () => read<Theme>("ze.theme", THEMES, "system");
export const getAccent = () => read<Accent>("ze.accent", ACCENTS, "vermilion");
export const getDensity = () => read<Density>("ze.density", DENSITIES, "comfortable");

function apply() {
  const t = getTheme();
  const el = document.documentElement;
  el.classList.toggle("dark", t === "dark" || t === "black" || (t === "system" && dark?.matches));
  el.classList.toggle("black", t === "black");
  document
    .querySelector('meta[name="theme-color"]')
    ?.setAttribute(
      "content",
      t === "black" ? "#000000" : el.classList.contains("dark") ? "#111113" : "#fafaf9",
    );
  el.dataset.density = getDensity();
  el.dataset.accent = getAccent();
}

function write(key: string, value: string) {
  try {
    localStorage.setItem(key, value);
    session.delete(key);
  } catch {
    session.set(key, value);
  }
  apply();
  listeners.forEach((l) => l());
}

export const setTheme = (t: Theme) => write("ze.theme", t);
export const setAccent = (accent: Accent) => write("ze.accent", accent);
export const setDensity = (d: Density) => write("ze.density", d);

dark?.addEventListener("change", apply);
window.addEventListener("storage", (e) => {
  if (e.key?.startsWith("ze.")) {
    session.delete(e.key);
    apply();
    listeners.forEach((l) => l());
  }
});

function subscribe(l: () => void) {
  listeners.add(l);
  return () => listeners.delete(l);
}

export const useTheme = () => useSyncExternalStore(subscribe, getTheme);
export const useAccent = () => useSyncExternalStore(subscribe, getAccent);
export const useDensity = () => useSyncExternalStore(subscribe, getDensity);

const getSavedInResults = () => read("ze.saved.results", ["on", "off"], "on") === "on";
export const setSavedInResults = (on: boolean) => write("ze.saved.results", on ? "on" : "off");
export const useSavedInResults = () => useSyncExternalStore(subscribe, getSavedInResults);

export type Readings = "above" | "below" | "off";
/** Hiragana readings over or under kanji. Off until someone asks for them. */
const getReadings = () => read<Readings>("ze.readings", ["above", "below", "off"], "off");
export const useReadings = () => useSyncExternalStore(subscribe, getReadings);
export function setReadings(readings: Readings) {
  // The switch on a card brings them back where they were.
  if (readings !== "off") write("ze.readings.place", readings);
  write("ze.readings", readings);
}
export const toggleReadings = () =>
  setReadings(
    getReadings() === "off" ? read("ze.readings.place", ["above", "below"], "above") : "off",
  );

let hiddenSnapshot = "[]";
let hiddenValue: VerticalId[] = [];
export function getHiddenTabs(): VerticalId[] {
  let value: unknown;
  try {
    value = JSON.parse(
      session.get("ze.tabs.hidden") ?? localStorage.getItem("ze.tabs.hidden") ?? "[]",
    );
  } catch {
    value = [];
  }
  const ids = Array.isArray(value)
    ? value.filter((v): v is VerticalId => isVerticalId(v) && v !== "web")
    : [];
  const next = JSON.stringify(VERTICALS.filter((v) => ids.includes(v.id)).map((v) => v.id));
  if (next !== hiddenSnapshot) {
    hiddenSnapshot = next;
    hiddenValue = JSON.parse(next) as VerticalId[];
  }
  return hiddenValue;
}
export const useHiddenTabs = () => useSyncExternalStore(subscribe, getHiddenTabs);
export function setTabHidden(id: VerticalId, hidden: boolean) {
  if (id === "web") return;
  const ids = new Set(getHiddenTabs());
  if (hidden) ids.add(id);
  else ids.delete(id);
  write("ze.tabs.hidden", JSON.stringify([...ids]));
}

export type MapsTarget = "device" | "osm" | "google" | "apple";
export const isAndroid = () => /Android/i.test(navigator.userAgent);
export const getMapsTarget = (): MapsTarget =>
  read(
    "ze.maps",
    isAndroid() ? ["device", "osm", "google", "apple"] : ["osm", "google", "apple"],
    isAndroid() ? "device" : "osm",
  );
export const setMapsTarget = (target: MapsTarget) => write("ze.maps", target);
export const useMapsTarget = () => useSyncExternalStore(subscribe, getMapsTarget);

// Which profiles on this device have alerts (non-secret handles or "local"),
// so the header only asks for an unread count when there can be one.
const ALERTS_HINT_KEY = "ze.alerts.watching";

export function readAlertsHints(): string[] {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(ALERTS_HINT_KEY) ?? "[]");
    return Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [];
  } catch {
    return [];
  }
}

export function writeAlertsHints(hints: string[]) {
  try {
    if (hints.length) localStorage.setItem(ALERTS_HINT_KEY, JSON.stringify(hints));
    else localStorage.removeItem(ALERTS_HINT_KEY);
  } catch {
    /* Optional: the badge just stays hidden. */
  }
}
