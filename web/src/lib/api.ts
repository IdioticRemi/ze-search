import type { SearchLanguage } from "./languages";
import { formatMapBounds, parseMapBounds } from "./map-bounds";
import { parseOmitParam } from "./omit";
import type { VerticalId } from "./verticals";
import type {
  AccessResponse,
  AICapabilities,
  AIConfig,
  AIConfigInput,
  AIFollowUpRequest,
  AIModelsRequest,
  AIModelsResponse,
  AlertItemsResponse,
  AlertReadInput,
  AlertsStatus,
  AlertsSummary,
  AuthSession,
  Bang,
  BangInput,
  ClaimPreviewResponse,
  CompareRequest,
  CompareResponse,
  CompareSourcesResponse,
  Definition,
  DomainRule,
  DomainRuleInput,
  DomainTags,
  ErrorResponse,
  IssuedKeyResponse,
  JapaneseAnswer,
  JapaneseSettingsInput,
  JapaneseStatus,
  Lens,
  LensInput,
  ManagementSession,
  PaywallChecksResponse,
  PeekArticle,
  Prefs,
  ProviderInput,
  ProvidersResponse,
  ProviderTestResult,
  Rates,
  ReadingsAnswer,
  SavedCollection,
  SavedInput,
  SavedItem,
  SavedLibrary,
  SavedLookupResponse,
  SavedUpdate,
  SearchResponse,
  SetupProgressInput,
  SetupState,
  TabSettings,
  TabSettingsInput,
  TagList,
  TranslateAnswer,
  TranslateConfig,
  TranslateConfigInput,
  TranslateRequest,
  TranslateTestResult,
  VerticalsResponse,
  Watch,
  WatchInput,
  Weather,
} from "../gen/api";

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  constructor(status: number, code: string, message: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

/** Search errors that settings fix, not retries: no provider, or a tab turned off. */
export function isSetupGap(error: unknown): boolean {
  return (
    error instanceof ApiError &&
    (error.code === "no_providers" || error.code === "vertical_disabled")
  );
}

const networkError = () =>
  new ApiError(0, "network", "Can't reach ze-search. Check your connection and try again.");

// In-memory profile precondition sent as X-Ze-Profile on profile API calls so
// a stale tab from Profile A can neither read nor overwrite Profile B after a
// cross-tab cookie switch. Never persisted to browser storage.
let activeProfileHeader: string | null = null;
let scopedProfileOverride: string | null | undefined;

export function setActiveProfileHeader(profileId: string | null) {
  activeProfileHeader = profileId || null;
}

export function getActiveProfileHeader(): string | null {
  return activeProfileHeader;
}

/**
 * A full-page /search URL bound to the active profile with `_p`, so the server
 * refuses it (303 to /) if another tab switched the cookie first.
 */
export function boundSearchURL(qs: string): string {
  const params = new URLSearchParams(qs);
  if (activeProfileHeader) params.set("_p", activeProfileHeader);
  return `/search?${params.toString()}`;
}

/**
 * Synchronously pins X-Ze-Profile for the request initiated by `fn()` to the
 * profile captured when a mutation was enqueued, without changing API arity.
 */
export function withProfileHeader<T>(profileId: string | null, fn: () => T): T {
  const prev = scopedProfileOverride;
  scopedProfileOverride = profileId;
  try {
    return fn();
  } finally {
    scopedProfileOverride = prev;
  }
}

// Monotonically incremented whenever profile client state is wiped (logout,
// profile switch, rotation, 401/409). In-flight queries and queued mutations
// check this epoch so stale Profile A work can never write into Profile B.
let authEpoch = 0;

export function getAuthEpoch(): number {
  return authEpoch;
}

export function bumpAuthEpoch(): number {
  authEpoch += 1;
  return authEpoch;
}

type InvalidationListener = (reason: "unauthenticated" | "profile_mismatch") => void;
const invalidationListeners = new Set<InvalidationListener>();

export function onAuthInvalidated(fn: InvalidationListener): () => void {
  invalidationListeners.add(fn);
  return () => invalidationListeners.delete(fn);
}

function notifyAuthInvalidated(reason: "unauthenticated" | "profile_mismatch") {
  for (const fn of invalidationListeners) fn(reason);
}

const manageInvalidationListeners = new Set<() => void>();

export function onManagementInvalidated(fn: () => void): () => void {
  manageInvalidationListeners.add(fn);
  return () => manageInvalidationListeners.delete(fn);
}

function notifyManagementInvalidated() {
  for (const fn of manageInvalidationListeners) fn();
}

function isProfileScopedPath(path: string): boolean {
  if (path.startsWith("/suggest")) return true;
  if (!path.startsWith("/api/")) return false;
  if (
    path.startsWith("/api/auth/session") ||
    path.startsWith("/api/auth/login") ||
    path.startsWith("/api/auth/access") ||
    path.startsWith("/api/auth/claim/")
  ) {
    return false;
  }
  return true;
}

async function parse<T>(res: Response, path: string): Promise<T> {
  if (res.ok) return (res.status === 204 ? undefined : await res.json()) as T;
  let body: Partial<ErrorResponse> = {};
  try {
    body = (await res.json()) as ErrorResponse;
  } catch {
    // non-JSON error body (e.g. reverse proxy page)
  }
  const code = body.code ?? `http_${res.status}`;
  if (isProfileScopedPath(path)) {
    if (res.status === 409 && code === "profile_mismatch") {
      notifyAuthInvalidated("profile_mismatch");
    } else if (res.status === 401 && code === "unauthenticated") {
      notifyAuthInvalidated("unauthenticated");
    }
  } else if (
    path.startsWith("/manage/api/") &&
    !path.startsWith("/manage/api/session") &&
    !path.startsWith("/manage/api/login") &&
    res.status === 401 &&
    code === "management_unauthenticated"
  ) {
    notifyManagementInvalidated();
  }
  throw new ApiError(res.status, code, body.error ?? res.statusText);
}

async function request<T>(
  path: string,
  init: RequestInit = {},
  profileHeaderOverride?: string | null,
): Promise<T> {
  const headers: Record<string, string> = { Accept: "application/json" };
  if (init.body) headers["Content-Type"] = "application/json";
  const headerProfile =
    profileHeaderOverride !== undefined
      ? profileHeaderOverride
      : scopedProfileOverride !== undefined
        ? scopedProfileOverride
        : activeProfileHeader;
  if (headerProfile && isProfileScopedPath(path)) {
    headers["X-Ze-Profile"] = headerProfile;
  }
  let res: Response;
  try {
    res = await fetch(path, { ...init, headers, credentials: "same-origin" });
  } catch (err) {
    if (err instanceof DOMException && err.name === "AbortError") throw err;
    throw networkError();
  }
  return parse<T>(res, path);
}

// ---- auth & claims ----

export type ClaimKind = "owner_claim" | "invite" | "recovery";

export const getAuthSession = (signal?: AbortSignal) =>
  request<AuthSession>("/api/auth/session", { signal });
export const loginWithKey = (key: string) =>
  request<AuthSession>("/api/auth/login", { method: "POST", body: JSON.stringify({ key }) });
export const exchangeAccessKey = (
  key: string,
  confirmSwitch = false,
  expectedCurrentProfileId?: string,
) =>
  request<AccessResponse>("/api/auth/access", {
    method: "POST",
    body: JSON.stringify({
      key,
      confirmSwitch,
      ...(expectedCurrentProfileId ? { expectedCurrentProfileId } : {}),
    }),
  });
export const previewClaim = (kind: ClaimKind, token: string) =>
  request<ClaimPreviewResponse>("/api/auth/claim/preview", {
    method: "POST",
    body: JSON.stringify({ kind, token }),
  });
export const redeemClaim = (
  kind: ClaimKind,
  token: string,
  confirmSwitch = false,
  expectedCurrentProfileId?: string,
) =>
  request<IssuedKeyResponse>("/api/auth/claim/redeem", {
    method: "POST",
    body: JSON.stringify({
      kind,
      token,
      confirmSwitch,
      ...(expectedCurrentProfileId ? { expectedCurrentProfileId } : {}),
    }),
  });
export const logoutProfile = () => request<void>("/api/auth/logout", { method: "POST" });
export const rotateProfileKey = () =>
  request<IssuedKeyResponse>("/api/auth/rotate-key", { method: "POST" });
export const deleteProfile = () => request<void>("/api/auth/profile", { method: "DELETE" });

// ---- installation management (/manage/api/*) ----

export const getManageSession = () => request<ManagementSession>("/manage/api/session");
export const loginManage = (key: string) =>
  request<ManagementSession>("/manage/api/login", {
    method: "POST",
    body: JSON.stringify({ key }),
  });
export const logoutManage = () => request<void>("/manage/api/logout", { method: "POST" });

export const manageListProviders = () => request<ProvidersResponse>("/manage/api/providers");
export const manageCreateProvider = (p: ProviderInput) =>
  request<ProvidersResponse>("/manage/api/providers", { method: "POST", body: JSON.stringify(p) });
export const manageUpdateProvider = (id: number, p: ProviderInput) =>
  request<ProvidersResponse>(`/manage/api/providers/${id}`, {
    method: "PUT",
    body: JSON.stringify(p),
  });
export const manageDeleteProvider = (id: number) =>
  request<ProvidersResponse>(`/manage/api/providers/${id}`, { method: "DELETE" });
export const manageReorderProviders = (ids: number[]) =>
  request<ProvidersResponse>("/manage/api/providers/order", {
    method: "PUT",
    body: JSON.stringify({ ids }),
  });
export const manageTestProvider = (p: ProviderInput & { id?: number }) =>
  request<ProviderTestResult>("/manage/api/providers/test", {
    method: "POST",
    body: JSON.stringify(p),
  });
export const manageGetAIConfig = () => request<AIConfig>("/manage/api/ai/config");
export const managePutAIConfig = (c: AIConfigInput) =>
  request<AIConfig>("/manage/api/ai/config", { method: "PUT", body: JSON.stringify(c) });
export const manageDiscoverAIModels = (r: AIModelsRequest) =>
  request<AIModelsResponse>("/manage/api/ai/models", { method: "POST", body: JSON.stringify(r) });

export const manageGetTabs = () => request<TabSettings>("/manage/api/tabs");
export const managePutTabs = (t: TabSettingsInput) =>
  request<TabSettings>("/manage/api/tabs", { method: "PUT", body: JSON.stringify(t) });

export const manageGetJapanese = () => request<JapaneseStatus>("/manage/api/japanese");
export const managePutJapanese = (s: JapaneseSettingsInput) =>
  request<JapaneseStatus>("/manage/api/japanese", { method: "PUT", body: JSON.stringify(s) });

export const manageGetTranslate = () => request<TranslateConfig>("/manage/api/translate");
export const managePutTranslate = (c: TranslateConfigInput) =>
  request<TranslateConfig>("/manage/api/translate", { method: "PUT", body: JSON.stringify(c) });
export const manageTestTranslate = (url: string) =>
  request<TranslateTestResult>("/manage/api/translate/test", {
    method: "POST",
    body: JSON.stringify({ url }),
  });

// ---- first-run setup (/setup/api/*) ----

export const openSetupLink = (token: string) =>
  request<void>("/setup/api/session", { method: "POST", body: JSON.stringify({ token }) });
export const getSetupState = () => request<SetupState>("/setup/api/state");
export const chooseSetupAuthMode = (mode: "none" | "key") =>
  request<void>("/setup/api/auth-mode", { method: "POST", body: JSON.stringify({ mode }) });
export const issueSetupProfileKey = (replace = false) =>
  request<IssuedKeyResponse>("/setup/api/profile", {
    method: "POST",
    body: JSON.stringify(replace ? { replace } : {}),
  });
export const putSetupProgress = (p: SetupProgressInput) =>
  request<SetupState>("/setup/api/progress", { method: "PUT", body: JSON.stringify(p) });
export const completeSetup = () => request<void>("/setup/api/complete", { method: "POST" });
export const setupListProviders = () => request<ProvidersResponse>("/setup/api/providers");
export const setupCreateProvider = (p: ProviderInput) =>
  request<ProvidersResponse>("/setup/api/providers", { method: "POST", body: JSON.stringify(p) });
export const setupUpdateProvider = (id: number, p: ProviderInput) =>
  request<ProvidersResponse>(`/setup/api/providers/${id}`, {
    method: "PUT",
    body: JSON.stringify(p),
  });
export const setupDeleteProvider = (id: number) =>
  request<ProvidersResponse>(`/setup/api/providers/${id}`, { method: "DELETE" });
export const setupReorderProviders = (ids: number[]) =>
  request<ProvidersResponse>("/setup/api/providers/order", {
    method: "PUT",
    body: JSON.stringify({ ids }),
  });
export const setupTestProvider = (p: ProviderInput & { id?: number }) =>
  request<ProviderTestResult>("/setup/api/providers/test", {
    method: "POST",
    body: JSON.stringify(p),
  });
export const setupGetTabs = () => request<TabSettings>("/setup/api/tabs");
export const setupPutTabs = (t: TabSettingsInput) =>
  request<TabSettings>("/setup/api/tabs", { method: "PUT", body: JSON.stringify(t) });
export const setupGetAIConfig = () => request<AIConfig>("/setup/api/ai/config");
export const setupPutAIConfig = (c: AIConfigInput) =>
  request<AIConfig>("/setup/api/ai/config", { method: "PUT", body: JSON.stringify(c) });
export const setupDiscoverAIModels = (r: AIModelsRequest) =>
  request<AIModelsResponse>("/setup/api/ai/models", { method: "POST", body: JSON.stringify(r) });

// ---- search ----

export type SearchParams = {
  q: string;
  page?: string;
  time?: string;
  type?: VerticalId;
  lens?: string;
  lang?: SearchLanguage;
  omit?: string;
  bbox?: string;
  /** "Search the web": search even when q clearly asks for a translation. */
  web?: "1";
};

declare global {
  interface Window {
    /** Set by the inline boot script in index.html on direct /search loads. */
    __zeBoot?: { search: string; res: Promise<Response>; abort?: AbortController | null };
  }
}

/**
 * Consumes the request the boot script started, if it matches exactly. Once
 * adopted, it is no longer reachable through `window.__zeBoot`, so `signal`
 * (the adopting query's) takes over cancelling it.
 */
function takeBootRequest(
  p: SearchParams,
  signal?: AbortSignal,
): { res: Promise<Response>; wantProfile: string | null } | undefined {
  const boot = window.__zeBoot;
  if (!boot) return undefined;
  window.__zeBoot = undefined;
  const b = new URLSearchParams(boot.search);
  const langs = b.getAll("lang");
  const langMatch = p.lang ? langs.length === 1 && langs[0] === p.lang : !b.has("lang");
  const omits = b.getAll("omit");
  const omitMatch = p.omit
    ? omits.length === 1 && parseOmitParam(omits[0]) === p.omit
    : !b.has("omit");
  const bboxes = b.getAll("bbox");
  const bootBbox = bboxes.length === 1 ? parseMapBounds(bboxes[0]) : null;
  const bboxMatch = p.bbox
    ? bboxes.length === 1 && bootBbox !== null && formatMapBounds(bootBbox) === p.bbox
    : !b.has("bbox");
  const same =
    b.get("q") === p.q &&
    (b.get("page") ?? "") === (p.page ?? "") &&
    (b.get("time") ?? "") === (p.time ?? "") &&
    (b.get("type") ?? "") === (p.type ?? "") &&
    (b.get("lens") ?? "") === (p.lens ?? "") &&
    (b.get("web") === "1") === (p.web === "1") &&
    langMatch &&
    omitMatch &&
    bboxMatch;
  if (!same) return undefined;
  const abort = () => boot.abort?.abort();
  if (signal?.aborted) abort();
  else signal?.addEventListener("abort", abort, { once: true });
  return { res: boot.res, wantProfile: b.get("_p")?.trim() || null };
}

export function searchQueryString(p: SearchParams): string {
  const qs = new URLSearchParams({ q: p.q });
  if (p.page) qs.set("page", p.page);
  if (p.time) qs.set("time", p.time);
  if (p.type) qs.set("type", p.type);
  if (p.lens) qs.set("lens", p.lens);
  if (p.lang) qs.set("lang", p.lang);
  if (p.omit) qs.set("omit", p.omit);
  if (p.bbox) qs.set("bbox", p.bbox);
  if (p.web) qs.set("web", p.web);
  return qs.toString();
}

export async function fetchSearch(p: SearchParams, signal?: AbortSignal): Promise<SearchResponse> {
  const boot = takeBootRequest(p, signal);
  if (boot) {
    // If this search came from an /access?_p=<profileId> handoff and the active
    // profile already changed, abort instead of falling back to another profile!
    if (boot.wantProfile && activeProfileHeader && boot.wantProfile !== activeProfileHeader) {
      throw new ApiError(409, "profile_mismatch", "profile switched before search could run");
    }
    let res: Response | null = null;
    try {
      res = await boot.res;
    } catch {
      res = null;
    }
    // A cancelled query must not fall back to a fresh request.
    signal?.throwIfAborted();
    if (boot.wantProfile && res && res.status === 409) {
      notifyAuthInvalidated("profile_mismatch");
      throw new ApiError(409, "profile_mismatch", "profile switched before search could run");
    }
    // Only adopt the inline boot prefetch when it succeeded AND (in key mode)
    // the server confirmed it belongs to the currently active profile. A stale
    // 401 or a response fetched under another profile cookie is discarded and
    // re-requested cleanly with X-Ze-Profile (unless bound to _p, which aborts).
    if (res && res.ok) {
      const bootProfile = res.headers.get("X-Ze-Profile");
      if (boot.wantProfile && bootProfile && bootProfile !== boot.wantProfile) {
        notifyAuthInvalidated("profile_mismatch");
        throw new ApiError(409, "profile_mismatch", "profile switched before search could run");
      }
      if (!activeProfileHeader || bootProfile === activeProfileHeader) {
        return parse<SearchResponse>(res, "/api/search");
      }
      if (boot.wantProfile) {
        throw new ApiError(409, "profile_mismatch", "profile switched before search could run");
      }
    }
  }
  return request<SearchResponse>(`/api/search?${searchQueryString(p)}`, { signal });
}

export const checkPaywalls = (handles: string[], signal?: AbortSignal) =>
  request<PaywallChecksResponse>("/api/paywall-checks", {
    method: "POST",
    body: JSON.stringify({ handles }),
    signal,
  });

export const getCompareSources = (signal?: AbortSignal) =>
  request<CompareSourcesResponse>("/api/compare/sources", { signal });

export const runCompare = (body: CompareRequest, signal?: AbortSignal) =>
  request<CompareResponse>("/api/compare", {
    method: "POST",
    body: JSON.stringify(body),
    signal,
  });

export async function fetchSuggestions(q: string, signal?: AbortSignal): Promise<string[]> {
  const res = await request<[string, string[]]>(`/suggest?q=${encodeURIComponent(q)}`, { signal });
  return Array.isArray(res?.[1]) ? res[1] : [];
}

// ---- settings ----

export const listLenses = () => request<Lens[]>("/api/lenses");
export const createLens = (lens: LensInput) =>
  request<Lens>("/api/lenses", { method: "POST", body: JSON.stringify(lens) });
export const updateLens = (id: number, lens: LensInput) =>
  request<Lens>(`/api/lenses/${id}`, { method: "PUT", body: JSON.stringify(lens) });
export const deleteLens = (id: number) => request<void>(`/api/lenses/${id}`, { method: "DELETE" });

// ---- saved library ----

export const listSaved = (signal?: AbortSignal) => request<SavedLibrary>("/api/saved", { signal });
export const createSaved = (input: SavedInput) =>
  request<SavedItem>("/api/saved", { method: "POST", body: JSON.stringify(input) });
export const updateSaved = (id: number, update: SavedUpdate) =>
  request<SavedItem>(`/api/saved/${id}`, { method: "PATCH", body: JSON.stringify(update) });
export const deleteSaved = (id: number) => request<void>(`/api/saved/${id}`, { method: "DELETE" });
export const lookupSaved = (urls: string[], signal?: AbortSignal) =>
  request<SavedLookupResponse>("/api/saved/lookup", {
    method: "POST",
    body: JSON.stringify({ urls }),
    signal,
  });
/** Creates a collection; with `itemId`, files that item in it atomically. */
export const createSavedCollection = (name: string, itemId?: number) =>
  request<SavedCollection>("/api/saved/collections", {
    method: "POST",
    body: JSON.stringify({ name, itemId }),
  });
export const renameSavedCollection = (id: number, name: string) =>
  request<SavedCollection>(`/api/saved/collections/${id}`, {
    method: "PUT",
    body: JSON.stringify({ name }),
  });
export const deleteSavedCollection = (id: number) =>
  request<void>(`/api/saved/collections/${id}`, { method: "DELETE" });

// ---- alerts (explicit watches + in-app inbox) ----

export const getAlertsStatus = () => request<AlertsStatus>("/api/alerts/status");
export const getAlertsSummary = () => request<AlertsSummary>("/api/alerts/summary");
export const listWatches = () => request<Watch[]>("/api/alerts/watches");
export const createWatch = (w: WatchInput) =>
  request<Watch>("/api/alerts/watches", { method: "POST", body: JSON.stringify(w) });
export const setWatchPaused = (id: number, paused: boolean) =>
  request<Watch>(`/api/alerts/watches/${id}`, {
    method: "PUT",
    body: JSON.stringify({ paused }),
  });
export const deleteWatch = (id: number) =>
  request<void>(`/api/alerts/watches/${id}`, { method: "DELETE" });
export const checkWatchNow = (id: number) =>
  request<Watch>(`/api/alerts/watches/${id}/check`, { method: "POST" });
export const listAlertItems = (
  opts: { watch?: number; unread?: boolean; before?: number } = {},
) => {
  const qs = new URLSearchParams();
  if (opts.watch) qs.set("watch", String(opts.watch));
  if (opts.unread) qs.set("unread", "1");
  if (opts.before) qs.set("before", String(opts.before));
  const s = qs.toString();
  return request<AlertItemsResponse>(`/api/alerts/items${s ? `?${s}` : ""}`);
};
/** `keepalive` lets the request finish when it races a same-tab navigation (opening an item). */
export const markAlertItemsRead = (input: AlertReadInput, keepalive = false) =>
  request<AlertsSummary>("/api/alerts/items/read", {
    method: "POST",
    body: JSON.stringify(input),
    keepalive,
  });

/** Reads one result's text through the server. Never retried. */
export const peekPage = (url: string, signature: string, signal: AbortSignal) =>
  request<PeekArticle>("/api/peek", {
    method: "POST",
    body: JSON.stringify({ url, signature }),
    signal,
  });

/** Omitted optional fields keep their stored value. */
type OptionalPrefs = "articlePaywallCheck" | "peek" | "shortcuts" | "frontends" | "weather";
export type PrefsUpdate = Omit<Prefs, OptionalPrefs> & Partial<Pick<Prefs, OptionalPrefs>>;

/** Result links wait for the preferences, so a stalled request must fail. */
export const getPrefs = () => request<Prefs>("/api/prefs", { signal: AbortSignal.timeout(10_000) });
export const putPrefs = (p: PrefsUpdate, profileHeaderOverride?: string | null) =>
  request<Prefs>(
    "/api/prefs",
    {
      method: "PUT",
      body: JSON.stringify({ ...p, homeArea: p.homeArea ?? null }),
    },
    profileHeaderOverride,
  );

/** Looks a word up in the server's bundled dictionary; no groups when it's unknown. */
export const getDefinition = (word: string, signal?: AbortSignal) =>
  request<Definition>("/api/define", { method: "POST", body: JSON.stringify({ word }), signal });

/** Looks a query up in the server's Japanese dictionary; no entries when it isn't a request for one. */
export const lookupJapanese = (text: string, signal?: AbortSignal) =>
  request<JapaneseAnswer>("/api/japanese", {
    method: "POST",
    body: JSON.stringify({ text }),
    signal,
  });

/** How the kanji in a Japanese text are read, from the server's own dictionaries. */
export const getReadings = (text: string, signal?: AbortSignal) =>
  request<ReadingsAnswer>("/api/japanese/readings", {
    method: "POST",
    body: JSON.stringify({ text }),
    signal,
  });

/** Translates with the server's dictionary, or else with the installation's own service. */
export const translateText = (r: TranslateRequest, signal?: AbortSignal) =>
  request<TranslateAnswer>("/api/translate", { method: "POST", body: JSON.stringify(r), signal });

/** ECB reference rates, downloaded by the server; 404 rates_disabled when turned off. */
export const getRates = (signal?: AbortSignal) => request<Rates>("/api/rates", { signal });

/** The home area's forecast; 404 weather_disabled or home_area_required without one. */
export const getWeather = (signal?: AbortSignal) => request<Weather>("/api/weather", { signal });

export const listDomainRules = () => request<DomainRule[]>("/api/domain-rules");
export const createDomainRule = (r: DomainRuleInput) =>
  request<DomainRule>("/api/domain-rules", { method: "POST", body: JSON.stringify(r) });
export const deleteDomainRule = (id: number) =>
  request<void>(`/api/domain-rules/${id}`, { method: "DELETE" });

export const listDomainTags = () => request<DomainTags[]>("/api/domain-tags");
export const putDomainTags = (tags: DomainTags) =>
  request<DomainTags>("/api/domain-tags", { method: "PUT", body: JSON.stringify(tags) });

/** Bundled reputation lists; the data itself stays on the server. */
export const listTagLists = () => request<TagList[]>("/api/tag-lists");

export const searchBangs = (q: string, limit = 8, signal?: AbortSignal) =>
  request<Bang[]>(`/api/bangs?q=${encodeURIComponent(q)}&limit=${limit}`, { signal });
export const listCustomBangs = () => request<Bang[]>("/api/bangs/custom");
export const putCustomBang = (b: BangInput) =>
  request<Bang[]>("/api/bangs/custom", { method: "PUT", body: JSON.stringify(b) });
export const deleteCustomBang = (trigger: string) =>
  request<void>(`/api/bangs/custom/${encodeURIComponent(trigger)}`, { method: "DELETE" });

// ---- providers (none mode legacy API) ----

export const listProviders = () => request<ProvidersResponse>("/api/providers");
export const createProvider = (p: ProviderInput) =>
  request<ProvidersResponse>("/api/providers", { method: "POST", body: JSON.stringify(p) });
export const updateProvider = (id: number, p: ProviderInput) =>
  request<ProvidersResponse>(`/api/providers/${id}`, { method: "PUT", body: JSON.stringify(p) });
export const deleteProvider = (id: number) =>
  request<ProvidersResponse>(`/api/providers/${id}`, { method: "DELETE" });
export const reorderProviders = (ids: number[]) =>
  request<ProvidersResponse>("/api/providers/order", {
    method: "PUT",
    body: JSON.stringify({ ids }),
  });
export const testProvider = (p: ProviderInput & { id?: number }) =>
  request<ProviderTestResult>("/api/providers/test", { method: "POST", body: JSON.stringify(p) });

/** Installation-wide search tabs (none mode; key mode uses /manage). */
export const getTabs = () => request<TabSettings>("/api/tabs");
export const putTabs = (t: TabSettingsInput) =>
  request<TabSettings>("/api/tabs", { method: "PUT", body: JSON.stringify(t) });

/** The optional Japanese dictionary (none mode; key mode uses /manage). */
export const getJapaneseSettings = () => request<JapaneseStatus>("/api/japanese/settings");
export const putJapaneseSettings = (s: JapaneseSettingsInput) =>
  request<JapaneseStatus>("/api/japanese/settings", { method: "PUT", body: JSON.stringify(s) });

/** The optional translation service (none mode; key mode uses /manage). */
export const getTranslateConfig = () => request<TranslateConfig>("/api/translate/settings");
export const putTranslateConfig = (c: TranslateConfigInput) =>
  request<TranslateConfig>("/api/translate/settings", { method: "PUT", body: JSON.stringify(c) });
export const testTranslateService = (url: string) =>
  request<TranslateTestResult>("/api/translate/settings/test", {
    method: "POST",
    body: JSON.stringify({ url }),
  });

/** Resolves an exact bang trigger (or alias); null when unknown. */
export async function lookupBang(trigger: string, signal?: AbortSignal): Promise<Bang | null> {
  try {
    // Revalidate: the browser may still hold a bang that was just deleted.
    return await request<Bang>(`/api/bangs/lookup?t=${encodeURIComponent(trigger)}`, {
      signal,
      cache: "no-cache",
    });
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) return null;
    throw err;
  }
}

// ---- AI ----

export const getAIStatus = () => request<AICapabilities>("/api/ai/status");
export const getAIConfig = () => request<AIConfig>("/api/ai/config");
export const putAIConfig = (c: AIConfigInput) =>
  request<AIConfig>("/api/ai/config", { method: "PUT", body: JSON.stringify(c) });
export const discoverAIModels = (r: AIModelsRequest) =>
  request<AIModelsResponse>("/api/ai/models", { method: "POST", body: JSON.stringify(r) });

/** URL of the server-sent event stream for an AI answer (see api.AIAnswerMeta). */
export const aiAnswerURL = (p: SearchParams) => `/api/ai/answer?${searchQueryString(p)}`;

// ---- server-sent events over fetch (EventSource can only GET) ----

export type SSEEvent = { event: string; data: string };

/**
 * Incremental SSE parser. Chunks may split a line, or a multi-byte
 * character, anywhere; the streaming TextDecoder and line buffer absorb that.
 * end() flushes a final event even without its trailing blank line.
 */
export function sseParser(onEvent: (e: SSEEvent) => void) {
  const decoder = new TextDecoder();
  let buf = "";
  let event = "";
  let data: string[] = [];
  const line = (l: string) => {
    if (l === "") {
      if (data.length) onEvent({ event: event || "message", data: data.join("\n") });
      event = "";
      data = [];
      return;
    }
    if (l.startsWith(":")) return; // comment / keep-alive
    const i = l.indexOf(":");
    const field = i < 0 ? l : l.slice(0, i);
    let value = i < 0 ? "" : l.slice(i + 1);
    if (value.startsWith(" ")) value = value.slice(1);
    if (field === "event") event = value;
    else if (field === "data") data.push(value);
  };
  const lines = () => {
    for (let i = buf.indexOf("\n"); i >= 0; i = buf.indexOf("\n")) {
      line(buf.slice(0, i).replace(/\r$/, ""));
      buf = buf.slice(i + 1);
    }
  };
  return {
    push(chunk: Uint8Array) {
      buf += decoder.decode(chunk, { stream: true });
      lines();
    },
    end() {
      buf += decoder.decode();
      lines();
      if (buf) line(buf.replace(/\r$/, ""));
      buf = "";
      line("");
    },
  };
}

/**
 * Streams an AI follow-up (same events as aiAnswerURL). Never retries.
 * Aborting `signal` cancels the request, and the server cancels the model
 * call with it. Rejects with ApiError for JSON errors (400, 409…).
 */
export async function streamAIFollowUp(
  body: AIFollowUpRequest,
  signal: AbortSignal,
  onEvent: (e: SSEEvent) => void,
): Promise<void> {
  const headers: Record<string, string> = {
    Accept: "text/event-stream",
    "Content-Type": "application/json",
  };
  if (activeProfileHeader) headers["X-Ze-Profile"] = activeProfileHeader;
  let res: Response;
  try {
    res = await fetch("/api/ai/followup", {
      method: "POST",
      body: JSON.stringify(body),
      headers,
      credentials: "same-origin",
      signal,
    });
  } catch (err) {
    if (err instanceof DOMException && err.name === "AbortError") throw err;
    throw networkError();
  }
  if (!res.ok) await parse<never>(res, "/api/ai/followup");
  if (!res.body) throw networkError();
  const reader = res.body.getReader();
  const parser = sseParser(onEvent);
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      parser.push(value);
    }
  } catch (err) {
    if (signal.aborted) throw err;
    throw networkError();
  }
  parser.end();
}

/**
 * Streams an AI answer over fetch+SSE so X-Ze-Profile is sent in key mode and
 * 401/409 stale-tab responses trigger auth invalidation.
 */
export async function streamAIAnswer(
  url: string,
  signal: AbortSignal,
  onEvent: (e: SSEEvent) => void,
): Promise<void> {
  const headers: Record<string, string> = { Accept: "text/event-stream" };
  if (activeProfileHeader) headers["X-Ze-Profile"] = activeProfileHeader;
  let res: Response;
  try {
    res = await fetch(url, {
      method: "GET",
      headers,
      credentials: "same-origin",
      signal,
    });
  } catch (err) {
    if (err instanceof DOMException && err.name === "AbortError") throw err;
    throw networkError();
  }
  if (!res.ok) await parse<never>(res, "/api/ai/answer");
  if (!res.body) throw networkError();
  const reader = res.body.getReader();
  const parser = sseParser(onEvent);
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      parser.push(value);
    }
  } catch (err) {
    if (signal.aborted) throw err;
    throw networkError();
  }
  parser.end();
}

export const getVerticals = () => request<VerticalsResponse>("/api/verticals");
