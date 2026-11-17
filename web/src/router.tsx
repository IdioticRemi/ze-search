import { isVerticalId, type VerticalId } from "./lib/verticals";
import { createRootRoute, createRoute, createRouter, Outlet } from "@tanstack/react-router";
import { HomePage } from "./routes/home";
import { SearchPage } from "./routes/search";
import { SettingsPage } from "./routes/settings";
import { NotFound } from "./routes/not-found";

const rootRoute = createRootRoute({
  component: Outlet,
  notFoundComponent: NotFound,
});

const homeRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/",
  component: HomePage,
});

export type SearchRouteParams = {
  q: string;
  page?: string;
  lens?: string;
  time?: string;
  ai?: "1";
  /** Vertical; absent means web, so plain `?q=` URLs stay web searches. */
  type?: VerticalId;
  /** Image viewer: the open image's id and the cursor of the page it came from. */
  img?: string;
  ip?: string;
};

const TIME_RANGES = new Set(["day", "week", "month", "year"]);

export const searchRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/search",
  validateSearch: (raw: Record<string, unknown>): SearchRouteParams => {
    const str = (v: unknown) => (typeof v === "string" ? v : undefined);
    const time = str(raw.time);
    return {
      q: (str(raw.q) ?? "").slice(0, 512),
      page: str(raw.page) || undefined,
      lens: str(raw.lens) || undefined,
      time: time && TIME_RANGES.has(time) ? time : undefined,
      ai: raw.ai === "1" || raw.ai === 1 ? "1" : undefined,
      type: isVerticalId(raw.type) && raw.type !== "web" ? raw.type : undefined,
      img: str(raw.img) || undefined,
      ip: str(raw.ip) || undefined,
    };
  },
  component: SearchPage,
});

const settingsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/settings",
  component: SettingsPage,
});

const routeTree = rootRoute.addChildren([homeRoute, searchRoute, settingsRoute]);

export const router = createRouter({
  routeTree,
  scrollRestoration: true,
  // Plain `?q=rust+lang` URLs (the default JSON encoding would quote values,
  // which breaks browser search-engine templates and looks noisy).
  parseSearch: (s) => Object.fromEntries(new URLSearchParams(s)),
  stringifySearch: (obj) => {
    const qs = new URLSearchParams();
    for (const [k, v] of Object.entries(obj)) {
      if (v !== undefined && v !== null && v !== "") qs.set(k, String(v));
    }
    const s = qs.toString();
    return s ? `?${s}` : "";
  },
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
  interface HistoryState {
    /** Set on history entries where the image viewer was opened from the grid. */
    zeViewer?: boolean;
    /** Revealed video rows for this history entry, before scroll restoration. */
    zeVideoLimit?: { key: string; count: number };
  }
}
