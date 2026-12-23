// @vitest-environment jsdom
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import {
  HISTORY_RETENTION_MS,
  LEGACY_HISTORY_OWNER,
  MAX_HISTORY_ENTRIES,
  clearInMemorySearchHistory,
  clearSearchHistory,
  dedupeRemoteSuggestions,
  extractAddressBarQuery,
  getHistoryState,
  historyOwnerFromSession,
  historyStorageKey,
  looksSensitiveQuery,
  markInternalSearchNavigation,
  matchHistoryEntries,
  pruneAllStoredSearchHistory,
  pruneStoredHistory,
  purgeSearchHistory,
  recordSearchHistory,
  removeSearchHistoryEntry,
  setSearchHistoryEnabled,
  subscribeHistory,
  useSearchHistory,
} from "./history";
import sensitiveQueries from "../../../internal/server/testdata/sensitive-queries.json";
import { act, createElement } from "react";
import { createRoot } from "react-dom/client";

const PROF_A = "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa";
const PROF_B = "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb";
const NOW = Date.UTC(2026, 5, 15, 12, 0, 0);

beforeEach(() => {
  localStorage.clear();
  clearInMemorySearchHistory();
  vi.restoreAllMocks();
});

afterEach(() => {
  localStorage.clear();
  clearInMemorySearchHistory();
  vi.restoreAllMocks();
});

test("default off in both auth modes stores nothing", () => {
  expect(historyOwnerFromSession(undefined)).toBeNull();
  expect(historyOwnerFromSession({ authMode: "none", authenticated: true })).toBe(
    LEGACY_HISTORY_OWNER,
  );
  expect(historyOwnerFromSession({ authMode: "key", authenticated: false })).toBeNull();
  expect(historyOwnerFromSession({ authMode: "key", authenticated: true, profileId: PROF_A })).toBe(
    PROF_A,
  );
  expect(
    historyOwnerFromSession({ authMode: "key", authenticated: true, profileId: "none" }),
  ).toBeNull();

  expect(getHistoryState(LEGACY_HISTORY_OWNER, NOW).enabled).toBe(false);
  expect(getHistoryState(PROF_A, NOW).enabled).toBe(false);
  expect(recordSearchHistory(LEGACY_HISTORY_OWNER, "cats", NOW)).toBe(false);
  expect(recordSearchHistory(PROF_A, "dogs", NOW)).toBe(false);
  expect(localStorage.length).toBe(0);
});

test("owners are strictly isolated including legacy none bucket", () => {
  expect(setSearchHistoryEnabled(LEGACY_HISTORY_OWNER, true).ok).toBe(true);
  expect(setSearchHistoryEnabled(PROF_A, true).ok).toBe(true);
  expect(recordSearchHistory(LEGACY_HISTORY_OWNER, "legacy query", NOW)).toBe(true);
  expect(recordSearchHistory(PROF_A, "profile a query", NOW)).toBe(true);

  expect(getHistoryState(LEGACY_HISTORY_OWNER, NOW).entries.map((e) => e.q)).toEqual([
    "legacy query",
  ]);
  expect(getHistoryState(PROF_A, NOW).entries.map((e) => e.q)).toEqual(["profile a query"]);
  expect(getHistoryState(PROF_B, NOW)).toEqual({
    enabled: false,
    entries: [],
    storageError: false,
  });

  purgeSearchHistory(PROF_A);
  expect(getHistoryState(PROF_A, NOW).enabled).toBe(false);
  expect(getHistoryState(LEGACY_HISTORY_OWNER, NOW).entries.map((e) => e.q)).toEqual([
    "legacy query",
  ]);
});

test("deduplicates normalized terms keeping latest spelling and recency", () => {
  setSearchHistoryEnabled(PROF_A, true);
  recordSearchHistory(PROF_A, "  rust   axum  ", NOW);
  recordSearchHistory(PROF_A, "sqlite wal", NOW + 1000);
  recordSearchHistory(PROF_A, "Rust Axum", NOW + 2000);

  expect(getHistoryState(PROF_A, NOW + 2000).entries).toEqual([
    { q: "Rust Axum", at: NOW + 2000 },
    { q: "sqlite wal", at: NOW + 1000 },
  ]);

  // Unicode NFC normalization.
  recordSearchHistory(PROF_A, "cafe\u0301", NOW + 3000);
  recordSearchHistory(PROF_A, "Caf\u00e9", NOW + 4000);
  expect(getHistoryState(PROF_A, NOW + 4000).entries.slice(0, 1)).toEqual([
    { q: "Caf\u00e9", at: NOW + 4000 },
  ]);
});

test("enforces 50-entry cap and 30-day expiry", () => {
  setSearchHistoryEnabled(PROF_A, true);
  for (let i = 0; i < MAX_HISTORY_ENTRIES + 10; i++) {
    recordSearchHistory(PROF_A, `query ${i}`, NOW + i * 1000);
  }
  const full = getHistoryState(PROF_A, NOW + 100_000).entries;
  expect(full).toHaveLength(MAX_HISTORY_ENTRIES);
  expect(full[0].q).toBe("query 59");
  expect(full.at(-1)?.q).toBe("query 10");

  // Just before 30 days: still retained.
  const justBefore = NOW + 59_000 + HISTORY_RETENTION_MS - 1;
  expect(getHistoryState(PROF_A, justBefore).entries.some((e) => e.q === "query 59")).toBe(true);
  // At 30 days: expired automatically without needing a write.
  const afterAll = NOW + 59_000 + HISTORY_RETENTION_MS;
  expect(getHistoryState(PROF_A, afterAll).entries).toEqual([]);
});

test("excludes bangs, credentials, empty, and oversized queries", () => {
  setSearchHistoryEnabled(PROF_A, true);
  const excluded = [
    "",
    "   ",
    "!",
    "!w rust",
    "rust !gh",
    "x".repeat(513),
    "A".repeat(43),
    "account key: " + "A".repeat(21) + "b".repeat(22),
    "my key " + "1".repeat(10) + "a".repeat(20) + "Z".repeat(13),
    "my recovery key is " + "A".repeat(21) + "b".repeat(22) + ".",
    "key " + "A".repeat(21) + "b".repeat(22) + "?",
    "z".repeat(43) + " " + "A".repeat(21) + "b".repeat(22),
    "recovery key: shortsecret",
    "https://search.example/access#k=" + "B".repeat(43),
    "https://search.example/invite#t=" + "C".repeat(43),
    "https://user:pass@example.com/private",
    "bearer " + "D".repeat(24),
    "api_key=supersecret123",
    "password:mysecretpassword",
    "sk-" + "E".repeat(24),
    "ghp_" + "F".repeat(24),
    "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.signature123456",
  ];
  for (const q of excluded) {
    expect(recordSearchHistory(PROF_A, q, NOW), q).toBe(false);
  }
  expect(looksSensitiveQuery("how to rotate api key")).toBe(false);
  expect(looksSensitiveQuery("my account key settings")).toBe(false);
  expect(recordSearchHistory(PROF_A, "how to rotate api key", NOW)).toBe(true);
  expect(getHistoryState(PROF_A, NOW).entries.map((e) => e.q)).toEqual(["how to rotate api key"]);
});

test("recognises the same credentials as the server", () => {
  for (const q of sensitiveQueries.sensitive) expect(looksSensitiveQuery(q), q).toBe(true);
  for (const q of sensitiveQueries.ordinary) expect(looksSensitiveQuery(q), q).toBe(false);
});

test("removal, clear all, disable with immediate purge, and corrupted data", () => {
  setSearchHistoryEnabled(PROF_A, true);
  recordSearchHistory(PROF_A, "alpha", NOW);
  recordSearchHistory(PROF_A, "beta", NOW + 1);
  recordSearchHistory(PROF_A, "gamma", NOW + 2);

  removeSearchHistoryEntry(PROF_A, "BETA", NOW + 3);
  expect(getHistoryState(PROF_A, NOW + 3).entries.map((e) => e.q)).toEqual(["gamma", "alpha"]);

  clearSearchHistory(PROF_A, NOW + 4);
  expect(getHistoryState(PROF_A, NOW + 4)).toEqual({
    enabled: true,
    entries: [],
    storageError: false,
  });

  recordSearchHistory(PROF_A, "delta", NOW + 5);
  setSearchHistoryEnabled(PROF_A, false);
  expect(localStorage.getItem(historyStorageKey(PROF_A))).toBeNull();
  expect(getHistoryState(PROF_A, NOW + 5).enabled).toBe(false);

  // Tampered disabled payload never exposes saved entries.
  localStorage.setItem(
    historyStorageKey(PROF_A),
    JSON.stringify({ v: 1, enabled: false, entries: [{ q: "secret", at: NOW }] }),
  );
  expect(getHistoryState(PROF_A, NOW)).toEqual({
    enabled: false,
    entries: [],
    storageError: false,
  });

  // Corrupted JSON is ignored purely during getHistoryState and removed during pruning.
  localStorage.setItem(historyStorageKey(PROF_A), "{broken");
  expect(getHistoryState(PROF_A, NOW)).toEqual({
    enabled: false,
    entries: [],
    storageError: false,
  });
  expect(localStorage.getItem(historyStorageKey(PROF_A))).toBe("{broken");
  expect(pruneStoredHistory(PROF_A, NOW)).toBe(true);
  expect(localStorage.getItem(historyStorageKey(PROF_A))).toBeNull();
});

test("pruneAllStoredSearchHistory purges expired and disabled raw entries while preserving fresh entries and opt-in", () => {
  const keyA = historyStorageKey(PROF_A);
  const keyNone = historyStorageKey(LEGACY_HISTORY_OWNER);
  const expiredAt = NOW - HISTORY_RETENTION_MS - 1_000;
  const freshAt = NOW - 5 * 24 * 60 * 60 * 1000;

  localStorage.setItem(
    keyA,
    JSON.stringify({
      v: 1,
      enabled: true,
      entries: [
        { q: "fresh query", at: freshAt },
        { q: "expired secret", at: expiredAt },
        { q: "fresh query", at: freshAt - 1_000 },
        { q: "!w bang", at: freshAt },
      ],
    }),
  );
  localStorage.setItem(
    keyNone,
    JSON.stringify({
      v: 1,
      enabled: false,
      entries: [{ q: "leftover disabled", at: freshAt }],
    }),
  );

  // Pure read hides expired entries without mutating storage.
  expect(getHistoryState(PROF_A, NOW).entries).toEqual([{ q: "fresh query", at: freshAt }]);
  expect(localStorage.getItem(keyA)).toContain("expired secret");

  // Startup / explicit prune rewrites raw localStorage, preserving fresh + enabled.
  pruneAllStoredSearchHistory(NOW);
  const rawA = localStorage.getItem(keyA)!;
  expect(rawA).not.toContain("expired secret");
  expect(rawA).not.toContain("!w bang");
  expect(JSON.parse(rawA)).toEqual({
    v: 1,
    enabled: true,
    entries: [{ q: "fresh query", at: freshAt }],
  });
  expect(localStorage.getItem(keyNone)).toBeNull();
});

test("pruneStoredHistory preserves fresh entries and opt-in when storage write fails transiently", () => {
  const key = historyStorageKey(PROF_A);
  const raw = JSON.stringify({
    v: 1,
    enabled: true,
    entries: [
      { q: "fresh", at: NOW - 1_000 },
      { q: "expired", at: NOW - HISTORY_RETENTION_MS - 1_000 },
    ],
  });
  localStorage.setItem(key, raw);
  const setSpy = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new Error("quota");
  });
  expect(pruneStoredHistory(PROF_A, NOW)).toBe(false);
  setSpy.mockRestore();
  expect(localStorage.getItem(key)).toBe(raw);
  expect(getHistoryState(PROF_A, NOW)).toEqual({
    enabled: true,
    entries: [{ q: "fresh", at: NOW - 1_000 }],
    storageError: false,
  });
});

test("useSearchHistory prunes expired raw storage on mount and across 30-day timer boundary", async () => {
  vi.useFakeTimers();
  vi.setSystemTime(NOW);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);

  const DAY = 24 * 60 * 60 * 1000;
  setSearchHistoryEnabled(PROF_A, true);
  recordSearchHistory(PROF_A, "expires first", NOW);
  vi.setSystemTime(NOW + DAY);
  recordSearchHistory(PROF_A, "stays fresh", NOW + DAY);

  function Probe() {
    useSearchHistory(PROF_A);
    return null;
  }
  const container = document.createElement("div");
  document.body.append(container);
  const root = createRoot(container);
  try {
    await act(async () => root.render(createElement(Probe)));
    const key = historyStorageKey(PROF_A);
    expect(localStorage.getItem(key)).toContain("expires first");

    // Advance 29 days + 1s (longer than 32-bit setTimeout clamp of ~24.85 days).
    await act(async () => {
      await vi.advanceTimersByTimeAsync(29 * DAY + 1_000);
    });
    const raw = localStorage.getItem(key)!;
    expect(raw).not.toContain("expires first");
    expect(raw).toContain("stays fresh");
    expect(JSON.parse(raw).enabled).toBe(true);
  } finally {
    await act(async () => root.unmount());
    container.remove();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  }
});

test("unavailable storage fails safely and reports failed remove, clear, and disable honestly", () => {
  const getSpy = vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
    throw new Error("blocked");
  });
  expect(getHistoryState(PROF_A, NOW)).toEqual({
    enabled: false,
    entries: [],
    storageError: true,
  });
  getSpy.mockRestore();

  const setSpy = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new Error("quota");
  });
  const enable = setSearchHistoryEnabled(PROF_A, true);
  expect(enable.ok).toBe(false);
  expect(enable.error).toContain("Browser storage is unavailable");
  expect(getHistoryState(PROF_A, NOW).enabled).toBe(false);
  setSpy.mockRestore();

  // Already enabled with two entries, then writes fail.
  expect(setSearchHistoryEnabled(PROF_A, true).ok).toBe(true);
  recordSearchHistory(PROF_A, "kept", NOW);
  recordSearchHistory(PROF_A, "also kept", NOW + 1);
  const key = historyStorageKey(PROF_A);

  const setFail = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new Error("quota");
  });
  const removeFail = vi.spyOn(Storage.prototype, "removeItem").mockImplementation(() => {
    throw new Error("blocked");
  });
  expect(recordSearchHistory(PROF_A, "dropped", NOW + 2)).toBe(false);

  // Failed single-entry remove reports error, preserves key, and does NOT hide readable entry.
  const rmRes = removeSearchHistoryEntry(PROF_A, "kept", NOW + 3);
  expect(rmRes.ok).toBe(false);
  expect(getHistoryState(PROF_A, NOW + 3).enabled).toBe(true);
  expect(getHistoryState(PROF_A, NOW + 3).entries.map((e) => e.q)).toEqual(["also kept", "kept"]);

  // Failed clear-all when both setItem and removeItem throw reports error and keeps honest state.
  const clrRes = clearSearchHistory(PROF_A, NOW + 4);
  expect(clrRes.ok).toBe(false);
  expect(getHistoryState(PROF_A, NOW + 4).entries.map((e) => e.q)).toEqual(["also kept", "kept"]);

  // Failed disable reports error and keeps honest state.
  const disRes = setSearchHistoryEnabled(PROF_A, false);
  expect(disRes.ok).toBe(false);
  expect(getHistoryState(PROF_A, NOW + 5).enabled).toBe(true);
  expect(purgeSearchHistory(PROF_A)).toBe(false);
  expect(localStorage.getItem(key)).toContain("kept");

  // Silent no-op removeItem is also caught as failure.
  removeFail.mockImplementation(() => {});
  expect(setSearchHistoryEnabled(PROF_A, false).ok).toBe(false);
  expect(purgeSearchHistory(PROF_A)).toBe(false);
  expect(getHistoryState(PROF_A, NOW + 6).entries.map((e) => e.q)).toEqual(["also kept", "kept"]);

  // Silent no-op setItem on remove is caught as failure.
  setFail.mockImplementation(() => {});
  expect(removeSearchHistoryEntry(PROF_A, "kept", NOW + 7).ok).toBe(false);
  expect(getHistoryState(PROF_A, NOW + 7).entries.map((e) => e.q)).toEqual(["also kept", "kept"]);

  // When setItem fails on clear-all but removeItem actually works, clear succeeds honestly.
  setFail.mockImplementation(() => {
    throw new Error("quota");
  });
  removeFail.mockRestore();
  const clrFallback = clearSearchHistory(PROF_A, NOW + 8);
  expect(clrFallback).toEqual({ ok: true, turnedOff: true });
  expect(localStorage.getItem(key)).toBeNull();
  expect(getHistoryState(PROF_A, NOW + 8).enabled).toBe(false);
  setFail.mockRestore();
});

test("removeSearchHistoryEntry refuses to wipe the bucket when getItem fails while removeItem works", () => {
  setSearchHistoryEnabled(PROF_A, true);
  recordSearchHistory(PROF_A, "keep me", NOW);
  const key = historyStorageKey(PROF_A);
  const getSpy = vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
    throw new Error("unreadable");
  });
  const removeSpy = vi.spyOn(Storage.prototype, "removeItem");

  const res = removeSearchHistoryEntry(PROF_A, "keep me", NOW + 1);
  expect(res.ok).toBe(false);
  expect(removeSpy).not.toHaveBeenCalled();

  getSpy.mockRestore();
  removeSpy.mockRestore();
  expect(localStorage.getItem(key)).toContain("keep me");
});

test("mutations read fresh storage to avoid undoing another tab's purge, and re-enabling keeps entries", () => {
  setSearchHistoryEnabled(PROF_A, true);
  recordSearchHistory(PROF_A, "first", NOW);
  expect(getHistoryState(PROF_A, NOW).entries.map((e) => e.q)).toEqual(["first"]);

  // Calling setSearchHistoryEnabled(owner, true) when already enabled preserves existing entries.
  expect(setSearchHistoryEnabled(PROF_A, true, NOW + 10).ok).toBe(true);
  expect(getHistoryState(PROF_A, NOW + 10).entries.map((e) => e.q)).toEqual(["first"]);

  // Simulate another tab purging storage without delivering a storage event yet.
  const key = historyStorageKey(PROF_A);
  localStorage.removeItem(key);
  expect(recordSearchHistory(PROF_A, "stale write", NOW + 20)).toBe(false);
  expect(localStorage.getItem(key)).toBeNull();
});

test("cross-tab storage events notify subscribers and refresh cached snapshots immediately", () => {
  setSearchHistoryEnabled(PROF_A, true);
  recordSearchHistory(PROF_A, "first", NOW);
  expect(getHistoryState(PROF_A, NOW).entries.map((e) => e.q)).toEqual(["first"]);

  const onChange = vi.fn();
  const unsub = subscribeHistory(onChange);
  try {
    const key = historyStorageKey(PROF_A);
    localStorage.setItem(
      key,
      JSON.stringify({ v: 1, enabled: true, entries: [{ q: "from other tab", at: NOW + 100 }] }),
    );
    window.dispatchEvent(new StorageEvent("storage", { key }));
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(getHistoryState(PROF_A, NOW + 100).entries.map((e) => e.q)).toEqual(["from other tab"]);

    localStorage.removeItem(key);
    window.dispatchEvent(new StorageEvent("storage", { key }));
    expect(onChange).toHaveBeenCalledTimes(2);
    expect(getHistoryState(PROF_A, NOW + 100).enabled).toBe(false);

    // Full storage.clear() event.
    setSearchHistoryEnabled(PROF_A, true);
    recordSearchHistory(PROF_A, "again", NOW + 200);
    onChange.mockClear();
    localStorage.clear();
    window.dispatchEvent(new StorageEvent("storage", { key: null }));
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(getHistoryState(PROF_A, NOW + 200).enabled).toBe(false);
  } finally {
    unsub();
  }
});

test("matching and remote deduplication normalize case and whitespace", () => {
  const entries = [
    { q: "Rust Axum", at: NOW + 2 },
    { q: "rust tutorial", at: NOW + 1 },
    { q: "sqlite wal", at: NOW },
  ];
  expect(matchHistoryEntries(entries, "", 2).map((e) => e.q)).toEqual([
    "Rust Axum",
    "rust tutorial",
  ]);
  expect(matchHistoryEntries(entries, "  RUST ", 5).map((e) => e.q)).toEqual([
    "Rust Axum",
    "rust tutorial",
  ]);
  expect(
    dedupeRemoteSuggestions(
      ["rust axum", "rust examples", "RUST   TUTORIAL", "rust examples"],
      entries.slice(0, 2),
    ),
  ).toEqual(["rust examples"]);
});

test("markInternalSearchNavigation scopes the query-less flag to the active owner and ignores corrupt siblings", () => {
  sessionStorage.clear();
  localStorage.setItem(historyStorageKey(PROF_B), "{corrupt");
  markInternalSearchNavigation(LEGACY_HISTORY_OWNER);
  expect(sessionStorage.getItem("ze.history.skip_once")).toBeNull();

  // Enabling legacy none bucket must not write a flag for a disabled key-mode profile.
  setSearchHistoryEnabled(LEGACY_HISTORY_OWNER, true);
  markInternalSearchNavigation(PROF_A);
  expect(sessionStorage.getItem("ze.history.skip_once")).toBeNull();

  // Corrupt sibling bucket must not prevent the enabled owner from writing the flag.
  markInternalSearchNavigation(LEGACY_HISTORY_OWNER);
  expect(sessionStorage.getItem("ze.history.skip_once")).toBe("1");

  clearInMemorySearchHistory();
  expect(sessionStorage.getItem("ze.history.skip_once")).toBeNull();
});

test("extractAddressBarQuery keeps only direct clean search navigations", () => {
  const base = {
    pathname: "/search",
    search: "?q=rust+axum",
    origin: "http://127.0.0.1:4173",
    navType: "navigate",
    navName: "http://127.0.0.1:4173/search?q=rust+axum",
  };
  expect(extractAddressBarQuery(base)).toBe("rust axum");

  // Reload, back/forward, SPA nav from home, restored entry, already handled.
  expect(extractAddressBarQuery({ ...base, navType: "reload" })).toBeNull();
  expect(extractAddressBarQuery({ ...base, navType: "back_forward" })).toBeNull();
  expect(extractAddressBarQuery({ ...base, navName: "http://127.0.0.1:4173/" })).toBeNull();
  expect(extractAddressBarQuery({ ...base, hadZeProfile: true })).toBeNull();
  expect(extractAddressBarQuery({ ...base, handled: true })).toBeNull();

  // Filter, pagination, and auth params.
  for (const extra of [
    "_p=prf_1",
    "page=2",
    "time=week",
    "type=images",
    "lens=3",
    "lang=nl",
    "omit=example.com",
    "ai=1",
    "compare=1",
    "img=1",
    "ip=1",
    "openAt=2026-01-15T12:00",
    "k=" + "A".repeat(43),
    "t=" + "B".repeat(43),
  ]) {
    expect(extractAddressBarQuery({ ...base, search: `?q=rust+axum&${extra}` }), extra).toBeNull();
  }

  // Any non-empty referrer (cross-origin or same-origin) indicates a link/redirect visit.
  expect(extractAddressBarQuery({ ...base, referrer: "https://other.example/post" })).toBeNull();
  for (const path of ["/access", "/invite", "/claim", "/recover", "/setup", "/manage"]) {
    expect(
      extractAddressBarQuery({ ...base, referrer: `http://127.0.0.1:4173${path}` }),
      path,
    ).toBeNull();
  }

  // Bangs and credentials.
  expect(extractAddressBarQuery({ ...base, search: "?q=!gh+rust" })).toBeNull();
  expect(extractAddressBarQuery({ ...base, search: `?q=${"A".repeat(43)}` })).toBeNull();
});
