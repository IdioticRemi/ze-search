export const ALL_THEMES = ["light", "dark", "black"] as const;
export type ThemeName = (typeof ALL_THEMES)[number];

export const ALL_WIDTHS = [
  { name: "desktop", width: 1440, height: 900 },
  { name: "mobile", width: 390, height: 844 },
] as const;
export type WidthName = (typeof ALL_WIDTHS)[number]["name"];

export type ViewGroup =
  | "none"
  | "none-rules"
  | "none-ai"
  | "none-saved"
  | "none-compare"
  | "none-alerts"
  | "none-shortcuts"
  | "none-japanese"
  | "none-frontends"
  | "none-weather"
  | "none-translate"
  | "key"
  | "setup";

export const VIEW_DEFS = [
  // Core default (preserves original `vp run shots <label>` 5-view matrix).
  { name: "home", group: "none", core: true },
  { name: "results", group: "none", core: true },
  { name: "results-menu", group: "none", core: true },
  { name: "images", group: "none", core: true },
  { name: "settings", group: "none", core: true },

  // Verticals & search states.
  { name: "infobox", group: "none", core: false },
  { name: "infobox-expanded", group: "none", core: false },
  { name: "news", group: "none", core: false },
  { name: "videos", group: "none", core: false },
  { name: "maps", group: "none", core: false },
  { name: "maps-details", group: "none", core: false },
  { name: "suggestions", group: "none", core: false },
  { name: "history-suggestions", group: "none", core: false },
  { name: "paste-error", group: "none", core: false },
  { name: "paste-credential", group: "none", core: false },
  { name: "definition", group: "none", core: false },
  { name: "definition-suggestions", group: "none", core: false },
  { name: "viewer", group: "none", core: false },
  { name: "empty-web", group: "none", core: false },
  { name: "empty-images", group: "none", core: false },
  { name: "empty-news", group: "none", core: false },
  { name: "empty-videos", group: "none", core: false },
  { name: "empty-maps", group: "none", core: false },
  { name: "down", group: "none", core: false },
  { name: "peek", group: "none", core: false },
  { name: "peek-failed", group: "none", core: false },
  { name: "not-found", group: "none", core: false },

  // Settings sections (empty / default state).
  { name: "settings-appearance", group: "none", core: false },
  { name: "settings-search", group: "none", core: false },
  { name: "settings-history", group: "none", core: false },
  { name: "settings-history-notice", group: "none", core: false },
  { name: "settings-providers", group: "none", core: false },
  { name: "settings-tabs", group: "none", core: false },
  { name: "settings-ai", group: "none", core: false },
  { name: "settings-domains", group: "none", core: false },
  { name: "settings-lenses", group: "none", core: false },
  { name: "settings-bangs", group: "none", core: false },
  { name: "settings-browser", group: "none", core: false },

  // Seeded states (isolated stacks so mutations never bleed into other views).
  { name: "settings-rules-populated", group: "none-rules", core: false },
  { name: "ai-answer", group: "none-ai", core: false },
  { name: "results-compare", group: "none-compare", core: false },
  { name: "compare-select", group: "none-compare", core: false },
  { name: "compare-results", group: "none-compare", core: false },

  // Saved library (seeded by saving results through the UI).
  { name: "saved-empty", group: "none", core: false },
  { name: "results-saved", group: "none-saved", core: false },
  { name: "results-library", group: "none-saved", core: false },
  { name: "saved-library", group: "none-saved", core: false },
  { name: "saved-places", group: "none-saved", core: false },
  // Alerts: opt-in dialog, empty inbox, and a seeded inbox with watches.
  { name: "watch-dialog", group: "none", core: false },
  { name: "alerts-empty", group: "none", core: false },
  { name: "alerts", group: "none-alerts", core: false },
  // Home shortcuts: one of each kind plus a deleted lens.
  { name: "home-shortcuts", group: "none-shortcuts", core: false },
  { name: "settings-shortcuts", group: "none-shortcuts", core: false },

  // Preferred front ends: rules for YouTube and docs.rs.
  { name: "frontends-results", group: "none-frontends", core: false },
  { name: "frontends-videos", group: "none-frontends", core: false },
  { name: "frontends-menu", group: "none-frontends", core: false },
  { name: "settings-frontends", group: "none-frontends", core: false },

  // Japanese dictionary, downloaded from the stub.
  { name: "japanese", group: "none-japanese", core: false },
  { name: "japanese-phrase", group: "none-japanese", core: false },
  { name: "settings-japanese", group: "none-japanese", core: false },
  { name: "japanese-readings", group: "none-japanese", core: false },

  // Weather for the home area, with a made-up forecast.
  { name: "weather", group: "none-weather", core: false },
  { name: "weather-tomorrow", group: "none-weather", core: false },
  { name: "weather-failed", group: "none-weather", core: false },
  { name: "weather-no-home", group: "none-weather", core: false },
  { name: "settings-weather", group: "none-weather", core: false },
  // Translation service, answered by the stub.
  { name: "translate", group: "none-translate", core: false },
  { name: "translate-dictionary", group: "none-translate", core: false },
  { name: "translate-readings", group: "none-translate", core: false },
  { name: "translate-readings-below", group: "none-translate", core: false },
  { name: "translate-readings-word", group: "none-translate", core: false },
  // The same, with AI enabled. A base binary from before the actions has none.
  { name: "translate-ai", group: "none-translate", core: false },
  { name: "translate-ai-polite", group: "none-translate", core: false },
  { name: "translate-ai-explain", group: "none-translate", core: false },
  { name: "translate-offer", group: "none-translate", core: false },
  { name: "translate-offer-japanese", group: "none-translate", core: false },
  // The service is still working on it.
  { name: "translate-waiting", group: "none-translate", core: false },
  { name: "settings-translate", group: "none-translate", core: false },

  // Private profile / key mode views.
  { name: "sign-in", group: "key", core: false },
  { name: "claim", group: "key", core: false },
  { name: "manage", group: "key", core: false },

  // First-run setup wizard.
  { name: "setup", group: "setup", core: false },
] as const satisfies ReadonlyArray<{ name: string; group: ViewGroup; core: boolean }>;

export type ViewName = (typeof VIEW_DEFS)[number]["name"];

export const CORE_VIEWS: ViewName[] = VIEW_DEFS.filter((v) => v.core).map((v) => v.name);
export const ALL_VIEWS: ViewName[] = VIEW_DEFS.map((v) => v.name);

const viewGroupByName = new Map<string, ViewGroup>(VIEW_DEFS.map((v) => [v.name, v.group]));

export function viewsInGroup(selected: readonly string[], group: ViewGroup): ViewName[] {
  return selected.filter((name): name is ViewName => viewGroupByName.get(name) === group);
}

export function parseCsvList<T extends string>(
  raw: string,
  allowed: readonly T[],
  kind: string,
): T[] {
  const allowedSet = new Set<string>(allowed);
  const out: T[] = [];
  const seen = new Set<string>();
  for (const part of raw.split(",")) {
    const item = part.trim();
    if (!item) continue;
    if (!allowedSet.has(item)) {
      throw new Error(`Unknown ${kind} "${item}". Allowed: ${allowed.join(", ")}`);
    }
    if (!seen.has(item)) {
      seen.add(item);
      out.push(item as T);
    }
  }
  if (out.length === 0) throw new Error(`At least one ${kind} is required.`);
  return out;
}

export function parseViews(raw: string): ViewName[] {
  const trimmed = raw.trim();
  if (trimmed === "core") return [...CORE_VIEWS];
  if (trimmed === "all") return [...ALL_VIEWS];
  return parseCsvList(trimmed, ALL_VIEWS, "view");
}
