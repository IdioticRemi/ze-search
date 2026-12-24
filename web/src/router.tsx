import { createRootRoute, createRoute, createRouter } from "@tanstack/react-router";
import { RootLayout } from "./components/root-layout";
import type { SavedKind } from "./gen/api";
import { isSearchLanguage, type SearchLanguage } from "./lib/languages";
import { parseOmitParam } from "./lib/omit";
import { clipQuery } from "./lib/translate";
import { isVerticalId, supportsOmit, type VerticalId } from "./lib/verticals";
import { parseOpenAt } from "./lib/opening-hours";
import { parsePlaceCategory, parseRadiusKm, type RadiusKm } from "./lib/place-filters";
import { AccessPage } from "./routes/access";
import { AlertsPage } from "./routes/alerts";
import { ClaimPage } from "./routes/claim";
import { HomePage } from "./routes/home";
import { ManagePage } from "./routes/manage";
import { NotFound } from "./routes/not-found";
import { SavedPage } from "./routes/saved";
import { SearchPage } from "./routes/search";
import { SettingsPage } from "./routes/settings";
import { SetupPage } from "./routes/setup";

const rootRoute = createRootRoute({
  component: RootLayout,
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
  lang?: SearchLanguage;
  omit?: string;
  ai?: "1";
  /** Web only, first page: opens the explicit provider ranking comparison view. */
  compare?: "1";
  /** "Search the web": search even when q clearly asks for a translation. */
  web?: "1";
  /** Vertical; absent means web, so plain `?q=` URLs stay web searches. */
  type?: VerticalId;
  /** Image viewer: the open image's id and the cursor of the page it came from. */
  img?: string;
  ip?: string;
  /** Maps only: `YYYY-MM-DDTHH:mm` wall-clock time at the venue. Never in the provider query or cache key. */
  openAt?: string;
  /** Maps only: canonical `west,south,east,north` viewport bounds for bounded area search. */
  bbox?: string;
  /** Maps only: normalized place category filter. Never in the provider query or cache key. */
  category?: string;
  /** Maps only: max distance in km from configured home area. Never in the provider query or cache key. */
  radiusKm?: RadiusKm;
};

const TIME_RANGES = new Set(["day", "week", "month", "year"]);

export const searchRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/search",
  validateSearch: (raw: Record<string, unknown>): SearchRouteParams => {
    const str = (v: unknown) => (typeof v === "string" ? v : undefined);
    const time = str(raw.time);
    const lang = str(raw.lang);
    const type = isVerticalId(raw.type) && raw.type !== "web" ? raw.type : undefined;
    const openAt = str(raw.openAt);
    return {
      q: clipQuery(str(raw.q) ?? ""),
      page: str(raw.page) || undefined,
      lens: str(raw.lens) || undefined,
      time: time && TIME_RANGES.has(time) ? time : undefined,
      lang: isSearchLanguage(lang) ? lang : undefined,
      omit: supportsOmit(type ?? "web") ? parseOmitParam(raw.omit) : undefined,
      ai: raw.ai === "1" || raw.ai === 1 ? "1" : undefined,
      compare: !type && (raw.compare === "1" || raw.compare === 1) ? "1" : undefined,
      web: raw.web === "1" || raw.web === 1 ? "1" : undefined,
      type,
      img: str(raw.img) || undefined,
      ip: str(raw.ip) || undefined,
      openAt: raw.type === "maps" && parseOpenAt(openAt) ? openAt : undefined,
      bbox:
        raw.type === "maps" && raw.bbox !== undefined
          ? typeof raw.bbox === "string"
            ? raw.bbox
            : "__invalid__"
          : undefined,
      category: raw.type === "maps" ? parsePlaceCategory(raw.category) : undefined,
      radiusKm: raw.type === "maps" ? parseRadiusKm(raw.radiusKm) : undefined,
    };
  },
  search: {
    middlewares: [
      // Filters, tabs and pages of a search that was asked for keep it that way.
      ({ search, next }) => {
        const out = next(search);
        return search.web && out.q === search.q ? { ...out, web: search.web } : out;
      },
    ],
  },
  component: SearchPage,
});

export type SavedRouteParams = {
  /** Local library search text; never sent to a provider. */
  q?: string;
  /** Collection id; absent means All saved. */
  c?: string;
  tag?: string;
  kind?: SavedKind;
  view?: "places";
};

const SAVED_KINDS = new Set<string>(["web", "news", "image", "place", "video"]);

const savedRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/saved",
  validateSearch: (raw: Record<string, unknown>): SavedRouteParams => {
    const str = (v: unknown) => (typeof v === "string" && v ? v : undefined);
    const c = str(raw.c);
    const kind = str(raw.kind);
    return {
      q: str(raw.q)?.slice(0, 200),
      c: c && /^[1-9]\d{0,15}$/.test(c) ? c : undefined,
      tag: str(raw.tag)?.slice(0, 40),
      kind: kind && SAVED_KINDS.has(kind) ? (kind as SavedKind) : undefined,
      view: raw.view === "places" ? "places" : undefined,
    };
  },
  component: SavedPage,
});

const settingsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/settings",
  component: SettingsPage,
});

const alertsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/alerts",
  component: AlertsPage,
});

const accessRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/access",
  component: AccessPage,
});

const claimRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/claim",
  component: () => <ClaimPage kind="owner_claim" />,
});

const inviteRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/invite",
  component: () => <ClaimPage kind="invite" />,
});

const recoverRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/recover",
  component: () => <ClaimPage kind="recovery" />,
});

const manageRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/manage",
  component: ManagePage,
});

const setupRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/setup",
  component: SetupPage,
});

const routeTree = rootRoute.addChildren([
  homeRoute,
  searchRoute,
  savedRoute,
  settingsRoute,
  alertsRoute,
  accessRoute,
  claimRoute,
  inviteRoute,
  recoverRoute,
  manageRoute,
  setupRoute,
]);

export const router = createRouter({
  routeTree,
  scrollRestoration: true,
  // Plain `?q=rust+lang` URLs (the default JSON encoding would quote values,
  // which breaks browser search-engine templates and looks noisy).
  parseSearch: (s) => {
    const qs = new URLSearchParams(s);
    const obj: Record<string, string> = Object.fromEntries(qs);
    // Keep duplicate bbox params as an invalid composite value so validation
    // rejects them instead of silently running the last box.
    const bboxes = qs.getAll("bbox");
    if (bboxes.length > 1) obj.bbox = bboxes.join(";");
    return obj;
  },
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
    /** Key-mode profile that owns this /search entry (non-secret handle), so
     *  Back/Forward after a profile switch never replays its query. */
    zeProfile?: string;
  }
}
