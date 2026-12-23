import { useEffect, useSyncExternalStore } from "react";
import type { AuthSession } from "../gen/api";
import { hasBang } from "./format";

/**
 * Browser-only, per-device, per-profile recent search history.
 *
 * Never written to server preferences, analytics, URL parameters, or logs.
 * Disabled by default in both auth modes.
 *
 * Owner keys are strictly isolated:
 * - authMode "none" -> "none" (legacy single-owner bucket)
 * - authMode "key" (authenticated) -> validated profileId ("prf_...")
 * - signed out / unknown -> null (no reads, no writes)
 */

export const HISTORY_KEY_PREFIX = "ze.history.v1.";
export const LEGACY_HISTORY_OWNER = "none";
export const MAX_HISTORY_ENTRIES = 50;
export const HISTORY_RETENTION_DAYS = 30;
export const HISTORY_RETENTION_MS = HISTORY_RETENTION_DAYS * 24 * 60 * 60 * 1000;
export const MAX_HISTORY_QUERY_LENGTH = 512;

const PROFILE_ID_RE = /^prf_[A-Za-z0-9_-]+$/;

export type HistoryOwner = string;

export type HistoryEntry = {
  q: string;
  at: number;
};

export type HistoryState = {
  enabled: boolean;
  entries: HistoryEntry[];
  storageError: boolean;
};

type StoredHistoryV1 = {
  v: 1;
  enabled: boolean;
  entries: HistoryEntry[];
};

const EMPTY_STATE: HistoryState = Object.freeze({
  enabled: false,
  entries: [],
  storageError: false,
});

const UNAVAILABLE_STATE: HistoryState = Object.freeze({
  enabled: false,
  entries: [],
  storageError: true,
});

type CacheEntry = {
  raw: string | null;
  state: HistoryState;
  nextExpiry: number;
};

const cache = new Map<string, CacheEntry>();
const listeners = new Set<() => void>();

function notify() {
  for (const fn of listeners) fn();
}

export function subscribeHistory(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/** Resolves the strict storage owner from the current auth session, or null when unauthenticated. */
export function historyOwnerFromSession(session: AuthSession | undefined): HistoryOwner | null {
  if (!session) return null;
  if (session.authMode === "none") return LEGACY_HISTORY_OWNER;
  if (
    session.authMode === "key" &&
    session.authenticated &&
    session.profileId &&
    PROFILE_ID_RE.test(session.profileId)
  ) {
    return session.profileId;
  }
  return null;
}

export function historyStorageKey(owner: HistoryOwner): string {
  return `${HISTORY_KEY_PREFIX}${owner}`;
}

export function isValidHistoryOwner(owner: string | null | undefined): owner is HistoryOwner {
  return owner === LEGACY_HISTORY_OWNER || (typeof owner === "string" && PROFILE_ID_RE.test(owner));
}

/** Collapses line breaks and repeated spaces without altering query casing or spelling. */
export function normalizeHistoryQuery(raw: string): string {
  return raw
    .replace(/[\r\n\t]+/g, " ")
    .replace(/\s+/g, " ")
    .trim();
}

/** Case- and Unicode-normalization-insensitive key used for deduplication and prefix matching. */
export function historyMatchKey(raw: string): string {
  return normalizeHistoryQuery(raw).normalize("NFC").toLowerCase();
}

const STANDALONE_BASE64URL_KEY_RE = /^[A-Za-z0-9_-]{43}$/;
const EMBEDDED_BASE64URL_TOKEN_RE = /(?<![A-Za-z0-9_-])([A-Za-z0-9_-]{43})(?![A-Za-z0-9_-])/g;
const URL_TOKEN_PARAM_RE = /(?:^|[\s/?&#])(?:k|t)=[A-Za-z0-9_-]{16,}/i;
const AUTH_ROUTE_FRAGMENT_RE = /\/(?:access|claim|invite|recover|setup)#/i;
const URL_USERINFO_RE = /[a-z][a-z0-9+.-]*:\/\/[^/\s:@]+:[^/\s@]+@/i;
const BEARER_RE = /\bbearer\s+[A-Za-z0-9._~+/=-]{16,}/i;
const CREDENTIAL_ASSIGN_RE =
  /\b(?:password|passwd|passphrase|api[_-]?key|account[_ -]?key|recovery[_ -]?key|invite[_ -]?token|claim[_ -]?token|secret|token|client_secret|auth_token|access_token)\s*[:=]\s*["']?[^\s"']{4,}/i;
const SECRET_PREFIX_RE =
  /\b(?:sk-[A-Za-z0-9_-]{16,}|(?:pk|sk|rk)_(?:live|test)_[A-Za-z0-9]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{30,}|xox[baprs]-[A-Za-z0-9-]{10,}|eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,})/;

function looksLikeRandomBase64UrlKey(token: string): boolean {
  let classes = 0;
  if (/[a-z]/.test(token)) classes++;
  if (/[A-Z]/.test(token)) classes++;
  if (/[0-9]/.test(token)) classes++;
  if (/[-_]/.test(token)) classes++;
  return classes >= 2;
}

/**
 * Obvious credentials, API keys, JWTs, and auth-link tokens: kept out of local
 * history and never sent to autocomplete. Mirrored by internal/server/sensitive.go.
 */
export function looksSensitiveQuery(raw: string): boolean {
  const q = normalizeHistoryQuery(raw);
  if (!q) return false;
  if (STANDALONE_BASE64URL_KEY_RE.test(q)) return true;
  for (const m of q.matchAll(EMBEDDED_BASE64URL_TOKEN_RE)) {
    if (m[1] && looksLikeRandomBase64UrlKey(m[1])) return true;
  }
  if (URL_TOKEN_PARAM_RE.test(q)) return true;
  if (AUTH_ROUTE_FRAGMENT_RE.test(q)) return true;
  if (URL_USERINFO_RE.test(q)) return true;
  if (BEARER_RE.test(q)) return true;
  if (CREDENTIAL_ASSIGN_RE.test(q)) return true;
  if (SECRET_PREFIX_RE.test(q)) return true;
  return false;
}

/** Returns the normalized query if eligible to store in local history, or null otherwise. */
export function sanitizeHistoryQuery(raw: string): string | null {
  const q = normalizeHistoryQuery(raw);
  if (!q || q.length > MAX_HISTORY_QUERY_LENGTH) return null;
  if (q === "!" || hasBang(q)) return null;
  if (looksSensitiveQuery(q)) return null;
  return q;
}

function isEntryActive(at: number, now: number): boolean {
  return Number.isFinite(at) && at > 0 && now - at < HISTORY_RETENTION_MS && at <= now + 60_000;
}

function sanitizeEntries(rawEntries: unknown, now: number): HistoryEntry[] {
  if (!Array.isArray(rawEntries)) return [];
  const valid: HistoryEntry[] = [];
  for (const item of rawEntries) {
    if (!item || typeof item !== "object") continue;
    const rec = item as Record<string, unknown>;
    if (typeof rec.q !== "string" || typeof rec.at !== "number") continue;
    const q = sanitizeHistoryQuery(rec.q);
    if (!q || !isEntryActive(rec.at, now)) continue;
    valid.push({ q, at: rec.at });
  }
  valid.sort((a, b) => b.at - a.at);
  const seen = new Set<string>();
  const deduped: HistoryEntry[] = [];
  for (const entry of valid) {
    const key = historyMatchKey(entry.q);
    if (seen.has(key)) continue;
    seen.add(key);
    deduped.push(entry);
    if (deduped.length >= MAX_HISTORY_ENTRIES) break;
  }
  return deduped;
}

function earliestExpiry(entries: HistoryEntry[]): number {
  if (entries.length === 0) return Number.POSITIVE_INFINITY;
  let minAt = entries[0].at;
  for (let i = 1; i < entries.length; i++) {
    if (entries[i].at < minAt) minAt = entries[i].at;
  }
  return minAt + HISTORY_RETENTION_MS;
}

export type HistoryMutationResult = {
  ok: boolean;
  error?: string;
  /** True when Clear all had to remove the storage key (turning history off) to guarantee deletion. */
  turnedOff?: boolean;
};

const MAX_TIMEOUT_MS = 2_147_483_647;

const REMOVE_FAILED_ERROR =
  "Could not remove this entry from browser storage. It may still be saved on this device.";
const CLEAR_FAILED_ERROR =
  "Could not clear saved history from browser storage. Your saved searches may still be present on this device.";
const DISABLE_FAILED_ERROR =
  "Could not remove saved history from browser storage. Your saved searches may still be present on this device.";

function entriesMatchRaw(rawEntries: unknown, sanitized: HistoryEntry[]): boolean {
  if (!Array.isArray(rawEntries) || rawEntries.length !== sanitized.length) return false;
  for (let i = 0; i < sanitized.length; i++) {
    const item = rawEntries[i];
    if (!item || typeof item !== "object") return false;
    const rec = item as Record<string, unknown>;
    if (rec.q !== sanitized[i].q || rec.at !== sanitized[i].at) return false;
  }
  return true;
}

function readRaw(key: string): { ok: true; raw: string | null } | { ok: false } {
  try {
    return { ok: true, raw: localStorage.getItem(key) };
  } catch {
    return { ok: false };
  }
}

function tryWritePayload(
  key: string,
  entries: HistoryEntry[],
): { ok: true; raw: string } | { ok: false } {
  const raw = JSON.stringify({ v: 1, enabled: true, entries } satisfies StoredHistoryV1);
  try {
    localStorage.setItem(key, raw);
    // Verify persisted bytes when storage is readable to catch silent no-op writes.
    const check = readRaw(key);
    if (check.ok && check.raw !== raw) return { ok: false };
    return { ok: true, raw };
  } catch {
    return { ok: false };
  }
}

function tryRemoveKey(key: string): boolean {
  try {
    localStorage.removeItem(key);
    // Verify removal when storage is readable to catch silent no-op deletes.
    const check = readRaw(key);
    return !check.ok || check.raw === null;
  } catch {
    return false;
  }
}

/**
 * Purges expired, invalid, duplicate, or excess raw entries from localStorage for one owner
 * while preserving fresh entries and the opt-in setting.
 * Call only outside React render (startup, effects, event handlers).
 */
export function pruneStoredHistory(owner: HistoryOwner | null, now = Date.now()): boolean {
  if (!isValidHistoryOwner(owner)) return false;
  const key = historyStorageKey(owner);
  const res = readRaw(key);
  if (!res.ok || !res.raw) return false;

  let parsed: unknown;
  try {
    parsed = JSON.parse(res.raw);
  } catch {
    if (tryRemoveKey(key)) {
      cache.set(owner, { raw: null, state: EMPTY_STATE, nextExpiry: Number.POSITIVE_INFINITY });
      notify();
      return true;
    }
    cache.delete(owner);
    return false;
  }

  if (!parsed || typeof parsed !== "object") {
    if (tryRemoveKey(key)) {
      cache.set(owner, { raw: null, state: EMPTY_STATE, nextExpiry: Number.POSITIVE_INFINITY });
      notify();
      return true;
    }
    cache.delete(owner);
    return false;
  }

  const obj = parsed as Record<string, unknown>;
  if (obj.v !== 1 || obj.enabled !== true) {
    if (tryRemoveKey(key)) {
      cache.set(owner, { raw: null, state: EMPTY_STATE, nextExpiry: Number.POSITIVE_INFINITY });
      notify();
      return true;
    }
    cache.delete(owner);
    return false;
  }

  const sanitized = sanitizeEntries(obj.entries, now);
  if (entriesMatchRaw(obj.entries, sanitized)) return false;

  const written = tryWritePayload(key, sanitized);
  if (!written.ok) {
    // Keep the existing key intact so fresh entries and opt-in state are preserved
    // on transient write failures; getHistoryState still hides expired items.
    return false;
  }
  cache.set(owner, {
    raw: written.raw,
    state: { enabled: true, entries: sanitized, storageError: false },
    nextExpiry: earliestExpiry(sanitized),
  });
  notify();
  return true;
}

/**
 * Scans all ze.history.v1.* keys in localStorage and purges expired, corrupt, or
 * disabled raw data on startup while preserving fresh entries and opt-in settings.
 */
export function pruneAllStoredSearchHistory(now = Date.now()): void {
  let keys: string[] = [];
  try {
    for (let i = 0; i < localStorage.length; i++) {
      const key = localStorage.key(i);
      if (key && key.startsWith(HISTORY_KEY_PREFIX)) keys.push(key);
    }
  } catch {
    return;
  }
  for (const key of keys) {
    const owner = key.slice(HISTORY_KEY_PREFIX.length);
    if (isValidHistoryOwner(owner)) {
      pruneStoredHistory(owner, now);
    }
  }
}

/** Reads and caches the current history state for an owner (pure; no storage writes). */
export function getHistoryState(owner: HistoryOwner | null, now = Date.now()): HistoryState {
  if (!isValidHistoryOwner(owner)) return EMPTY_STATE;
  const key = historyStorageKey(owner);
  const res = readRaw(key);
  if (!res.ok) {
    cache.delete(owner);
    return UNAVAILABLE_STATE;
  }
  const existing = cache.get(owner);
  if (existing && existing.raw === res.raw && now < existing.nextExpiry) {
    return existing.state;
  }
  if (!res.raw) {
    cache.set(owner, { raw: null, state: EMPTY_STATE, nextExpiry: Number.POSITIVE_INFINITY });
    return EMPTY_STATE;
  }
  let parsed: unknown;
  try {
    parsed = JSON.parse(res.raw);
  } catch {
    cache.set(owner, { raw: res.raw, state: EMPTY_STATE, nextExpiry: Number.POSITIVE_INFINITY });
    return EMPTY_STATE;
  }
  if (!parsed || typeof parsed !== "object") {
    cache.set(owner, { raw: res.raw, state: EMPTY_STATE, nextExpiry: Number.POSITIVE_INFINITY });
    return EMPTY_STATE;
  }
  const obj = parsed as Record<string, unknown>;
  if (obj.v !== 1 || obj.enabled !== true) {
    cache.set(owner, { raw: res.raw, state: EMPTY_STATE, nextExpiry: Number.POSITIVE_INFINITY });
    return EMPTY_STATE;
  }
  const entries = sanitizeEntries(obj.entries, now);
  const state: HistoryState = { enabled: true, entries, storageError: false };
  cache.set(owner, { raw: res.raw, state, nextExpiry: earliestExpiry(entries) });
  return state;
}

/** Hook returning the reactive local search history state and pruning expired raw data outside render. */
export function useSearchHistory(owner: HistoryOwner | null): HistoryState {
  const state = useSyncExternalStore(subscribeHistory, () => getHistoryState(owner));

  useEffect(() => {
    if (!isValidHistoryOwner(owner)) return;
    pruneStoredHistory(owner);
    const onCheck = () => {
      if (document.visibilityState === "hidden") return;
      pruneStoredHistory(owner);
    };
    window.addEventListener("focus", onCheck);
    window.addEventListener("pageshow", onCheck);
    document.addEventListener("visibilitychange", onCheck);
    return () => {
      window.removeEventListener("focus", onCheck);
      window.removeEventListener("pageshow", onCheck);
      document.removeEventListener("visibilitychange", onCheck);
    };
  }, [owner]);

  useEffect(() => {
    if (!isValidHistoryOwner(owner) || !state.enabled || state.entries.length === 0) return;
    const expiry = earliestExpiry(state.entries);
    if (!Number.isFinite(expiry)) return;
    let timer = 0;
    const schedule = () => {
      const remaining = expiry - Date.now();
      if (remaining <= 0) {
        pruneStoredHistory(owner);
        return;
      }
      timer = window.setTimeout(schedule, Math.min(remaining, MAX_TIMEOUT_MS));
    };
    schedule();
    return () => window.clearTimeout(timer);
  }, [owner, state.enabled, state.entries]);

  return state;
}

/** Reads and parses directly from localStorage, bypassing cache so mutations avoid stale snapshots. */
function readFreshState(owner: HistoryOwner, now: number): HistoryState {
  const key = historyStorageKey(owner);
  const res = readRaw(key);
  if (!res.ok) return UNAVAILABLE_STATE;
  if (!res.raw) return EMPTY_STATE;
  let parsed: unknown;
  try {
    parsed = JSON.parse(res.raw);
  } catch {
    return EMPTY_STATE;
  }
  if (!parsed || typeof parsed !== "object") return EMPTY_STATE;
  const obj = parsed as Record<string, unknown>;
  if (obj.v !== 1 || obj.enabled !== true) return EMPTY_STATE;
  return { enabled: true, entries: sanitizeEntries(obj.entries, now), storageError: false };
}

/**
 * Enables or disables local search history for an owner.
 * Disabling immediately purges all stored entries and removes the key.
 * Enabling preserves existing entries if already enabled and fails honestly when storage fails.
 */
export function setSearchHistoryEnabled(
  owner: HistoryOwner | null,
  enabled: boolean,
  now = Date.now(),
): HistoryMutationResult {
  if (!isValidHistoryOwner(owner)) {
    return { ok: false, error: "Sign in to change local search history settings." };
  }
  const key = historyStorageKey(owner);
  if (!enabled) {
    if (!tryRemoveKey(key)) {
      cache.delete(owner);
      notify();
      return { ok: false, error: DISABLE_FAILED_ERROR };
    }
    cache.set(owner, { raw: null, state: EMPTY_STATE, nextExpiry: Number.POSITIVE_INFINITY });
    notify();
    return { ok: true };
  }
  const current = readFreshState(owner, now);
  if (current.storageError) {
    cache.delete(owner);
    notify();
    return {
      ok: false,
      error:
        "Browser storage is unavailable, so local search history can't be saved on this device.",
    };
  }
  const entries = current.enabled ? current.entries : [];
  const written = tryWritePayload(key, entries);
  if (!written.ok) {
    cache.delete(owner);
    notify();
    return {
      ok: false,
      error:
        "Browser storage is unavailable, so local search history can't be saved on this device.",
    };
  }
  const nextState: HistoryState = { enabled: true, entries, storageError: false };
  cache.set(owner, {
    raw: written.raw,
    state: nextState,
    nextExpiry: earliestExpiry(entries),
  });
  notify();
  return { ok: true };
}

/** Records an intentional non-bang, non-sensitive search when history is enabled for this owner. */
export function recordSearchHistory(
  owner: HistoryOwner | null,
  rawQuery: string,
  now = Date.now(),
): boolean {
  if (!isValidHistoryOwner(owner)) return false;
  const current = readFreshState(owner, now);
  if (!current.enabled) {
    cache.delete(owner);
    return false;
  }
  const q = sanitizeHistoryQuery(rawQuery);
  if (!q) return false;
  const matchKey = historyMatchKey(q);
  const nextEntries: HistoryEntry[] = [
    { q, at: now },
    ...current.entries.filter((e) => historyMatchKey(e.q) !== matchKey),
  ].slice(0, MAX_HISTORY_ENTRIES);
  const key = historyStorageKey(owner);
  const written = tryWritePayload(key, nextEntries);
  if (!written.ok) return false;
  cache.set(owner, {
    raw: written.raw,
    state: { enabled: true, entries: nextEntries, storageError: false },
    nextExpiry: earliestExpiry(nextEntries),
  });
  notify();
  return true;
}

/** Removes a single entry (matched normalized) from an owner's local history. */
export function removeSearchHistoryEntry(
  owner: HistoryOwner | null,
  query: string,
  now = Date.now(),
): HistoryMutationResult {
  if (!isValidHistoryOwner(owner)) {
    return { ok: false, error: REMOVE_FAILED_ERROR };
  }
  const current = readFreshState(owner, now);
  if (current.storageError) {
    cache.delete(owner);
    notify();
    return { ok: false, error: REMOVE_FAILED_ERROR };
  }
  const key = historyStorageKey(owner);
  if (!current.enabled) {
    if (!tryRemoveKey(key)) {
      cache.delete(owner);
      notify();
      return { ok: false, error: REMOVE_FAILED_ERROR };
    }
    cache.set(owner, { raw: null, state: EMPTY_STATE, nextExpiry: Number.POSITIVE_INFINITY });
    notify();
    return { ok: true };
  }
  const target = historyMatchKey(query);
  const nextEntries = current.entries.filter((e) => historyMatchKey(e.q) !== target);
  const written = tryWritePayload(key, nextEntries);
  if (!written.ok) {
    // Do not poison the cache or silently drop other fresh entries/opt-in state.
    cache.delete(owner);
    notify();
    return { ok: false, error: REMOVE_FAILED_ERROR };
  }
  cache.set(owner, {
    raw: written.raw,
    state: { enabled: true, entries: nextEntries, storageError: false },
    nextExpiry: earliestExpiry(nextEntries),
  });
  notify();
  return { ok: true };
}

/** Clears all saved entries while keeping the history setting enabled when writable. */
export function clearSearchHistory(
  owner: HistoryOwner | null,
  now = Date.now(),
): HistoryMutationResult {
  if (!isValidHistoryOwner(owner)) {
    return { ok: false, error: CLEAR_FAILED_ERROR };
  }
  const current = readFreshState(owner, now);
  const key = historyStorageKey(owner);
  if (current.storageError || !current.enabled) {
    if (!tryRemoveKey(key)) {
      cache.delete(owner);
      notify();
      return { ok: false, error: CLEAR_FAILED_ERROR };
    }
    cache.set(owner, { raw: null, state: EMPTY_STATE, nextExpiry: Number.POSITIVE_INFINITY });
    notify();
    return { ok: true, ...(current.storageError ? { turnedOff: true } : {}) };
  }
  const written = tryWritePayload(key, []);
  if (!written.ok) {
    // Clearing all entries has no remaining entries to protect: fall back to removing the key
    // and report failure honestly if data remains readable in storage.
    if (tryRemoveKey(key)) {
      cache.set(owner, { raw: null, state: EMPTY_STATE, nextExpiry: Number.POSITIVE_INFINITY });
      notify();
      return { ok: true, turnedOff: true };
    }
    cache.delete(owner);
    notify();
    return { ok: false, error: CLEAR_FAILED_ERROR };
  }
  cache.set(owner, {
    raw: written.raw,
    state: { enabled: true, entries: [], storageError: false },
    nextExpiry: Number.POSITIVE_INFINITY,
  });
  notify();
  return { ok: true };
}

/** Completely removes persisted history and setting for a specific owner. Returns true if removed. */
export function purgeSearchHistory(owner: HistoryOwner | null): boolean {
  if (!isValidHistoryOwner(owner)) return false;
  const removed = tryRemoveKey(historyStorageKey(owner));
  cache.delete(owner);
  notify();
  return removed;
}

/**
 * Clears all in-memory history snapshots synchronously so a prior profile never flashes.
 */
export function clearInMemorySearchHistory(): void {
  cache.clear();
  try {
    sessionStorage.removeItem(INTERNAL_NAV_SKIP_KEY);
  } catch {
    /* Optional. */
  }
  notify();
}

/**
 * Returns local history items matching the current input:
 * - Empty input: most recent entries.
 * - Non-empty input: case/Unicode-normalized prefix matches.
 */
export function matchHistoryEntries(
  entries: HistoryEntry[],
  rawTyped: string,
  limit: number,
): HistoryEntry[] {
  if (entries.length === 0 || limit <= 0) return [];
  const typed = normalizeHistoryQuery(rawTyped);
  if (!typed) return entries.slice(0, limit);
  const prefix = historyMatchKey(typed);
  const out: HistoryEntry[] = [];
  for (const entry of entries) {
    if (historyMatchKey(entry.q).startsWith(prefix)) {
      out.push(entry);
      if (out.length >= limit) break;
    }
  }
  return out;
}

/**
 * Removes remote suggestions that duplicate either an already-displayed local history item
 * or an earlier remote suggestion (compared with normalized keys).
 */
export function dedupeRemoteSuggestions(remote: string[], localItems: HistoryEntry[]): string[] {
  const seen = new Set(localItems.map((e) => historyMatchKey(e.q)));
  const out: string[] = [];
  for (const s of remote) {
    const key = historyMatchKey(s);
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(s);
  }
  return out;
}

// Keep all open tabs consistent and purge expired raw entries on startup outside React render.
if (typeof window !== "undefined") {
  pruneAllStoredSearchHistory();
  window.addEventListener("storage", (e) => {
    if (e.key === null) {
      cache.clear();
      notify();
      return;
    }
    if (e.key.startsWith(HISTORY_KEY_PREFIX)) {
      const owner = e.key.slice(HISTORY_KEY_PREFIX.length);
      cache.delete(owner);
      notify();
    }
  });
}

// ---- address-bar search detection ----

const FILTER_OR_AUTH_PARAMS = [
  "_p",
  "page",
  "time",
  "lens",
  "lang",
  "omit",
  "type",
  "ai",
  "compare",
  "img",
  "ip",
  "openAt",
  "k",
  "t",
] as const;

const INTERNAL_NAV_SKIP_KEY = "ze.history.skip_once";

/**
 * Marks the next same-tab full-page /search navigation as an internal link click
 * (e.g. "More from this site") using a query-less flag, only when the active owner
 * has local history enabled.
 */
export function markInternalSearchNavigation(owner: HistoryOwner | null): void {
  if (!isValidHistoryOwner(owner) || !getHistoryState(owner).enabled) return;
  try {
    sessionStorage.setItem(INTERNAL_NAV_SKIP_KEY, "1");
  } catch {
    /* Optional; never block navigation. */
  }
}

function consumeInternalNavSkip(): boolean {
  try {
    const val = sessionStorage.getItem(INTERNAL_NAV_SKIP_KEY);
    if (val !== null) sessionStorage.removeItem(INTERNAL_NAV_SKIP_KEY);
    return val === "1";
  } catch {
    return false;
  }
}

type InitialDocumentSearch = {
  search: string;
  hadZeProfile: boolean;
  handled: boolean;
  referrer: string;
  navType?: string;
  navName?: string;
  skipInternalNav: boolean;
};

function captureInitialDocumentSearch(): InitialDocumentSearch | null {
  const skipInternalNav = typeof window !== "undefined" ? consumeInternalNavSkip() : false;
  if (typeof window === "undefined" || window.location.pathname !== "/search") return null;
  const state = window.history.state as { zeProfile?: unknown; zeHistoryHandled?: unknown } | null;
  const navEntry = performance.getEntriesByType?.("navigation")?.[0] as
    | PerformanceNavigationTiming
    | undefined;
  return {
    search: window.location.search,
    hadZeProfile: Boolean(state?.zeProfile),
    handled: Boolean(state?.zeHistoryHandled),
    referrer: document.referrer || "",
    navType: navEntry?.type,
    navName: navEntry?.name,
    skipInternalNav,
  };
}

const INITIAL_DOC_SEARCH = captureInitialDocumentSearch();
let initialAddressBarConsumed = false;

export type AddressBarCheckInput = {
  pathname: string;
  search: string;
  hadZeProfile?: boolean;
  handled?: boolean;
  referrer?: string;
  origin?: string;
  navType?: string;
  navName?: string;
};

/**
 * Determines whether a search page load represents a direct, intentional address-bar
 * search (excluding reloads, back/forward, pagination, filters, auth handoffs including
 * resumed `_p` navigations, link clicks with any referrer, bangs, and credentials).
 * Returns the normalized query to record, or null.
 */
export function extractAddressBarQuery(input: AddressBarCheckInput): string | null {
  if (input.pathname !== "/search") return null;
  if (input.hadZeProfile || input.handled) return null;
  if (input.navType && input.navType !== "navigate") return null;
  // Any non-empty referrer (cross-origin or same-origin) indicates a link/redirect visit,
  // not an omnibox / OpenSearch address-bar submission.
  if (input.referrer && input.referrer.trim() !== "") return null;
  if (input.navName) {
    try {
      const origin = input.origin ?? (typeof window !== "undefined" ? window.location.origin : "");
      const navUrl = new URL(input.navName, origin || "http://localhost");
      if (navUrl.pathname !== "/search") return null;
    } catch {
      return null;
    }
  }
  const params = new URLSearchParams(input.search);
  for (const param of FILTER_OR_AUTH_PARAMS) {
    if (params.has(param)) return null;
  }
  const raw = params.get("q");
  if (!raw) return null;
  return sanitizeHistoryQuery(raw);
}

/**
 * Consumes the initial document load's address-bar search candidate at most once
 * and records it if history is enabled for `owner`. Skips speculative prerenders.
 */
export function recordInitialAddressBarSearch(
  owner: HistoryOwner | null,
  currentQuery: string,
): boolean {
  if (initialAddressBarConsumed || !INITIAL_DOC_SEARCH) return false;
  if (
    typeof document !== "undefined" &&
    "prerendering" in document &&
    (document as Document & { prerendering?: boolean }).prerendering
  ) {
    return false;
  }
  initialAddressBarConsumed = true;
  const candidate = extractAddressBarQuery({
    pathname: "/search",
    search: INITIAL_DOC_SEARCH.search,
    hadZeProfile: INITIAL_DOC_SEARCH.hadZeProfile,
    handled: INITIAL_DOC_SEARCH.handled,
    referrer: INITIAL_DOC_SEARCH.referrer,
    navType: INITIAL_DOC_SEARCH.navType,
    navName: INITIAL_DOC_SEARCH.navName,
  });
  if (
    INITIAL_DOC_SEARCH.skipInternalNav ||
    !candidate ||
    historyMatchKey(candidate) !== historyMatchKey(currentQuery)
  ) {
    return false;
  }
  try {
    const state = window.history.state as Record<string, unknown> | null;
    window.history.replaceState({ ...state, zeHistoryHandled: true }, "");
  } catch {
    /* Best effort. */
  }
  return recordSearchHistory(owner, candidate);
}
