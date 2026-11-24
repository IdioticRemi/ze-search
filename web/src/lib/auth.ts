import { queryOptions, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useEffect, useSyncExternalStore } from "react";
import type { AuthSession, IssuedKeyResponse } from "../gen/api";
import {
  bumpAuthEpoch,
  getActiveProfileHeader,
  getAuthSession,
  onAuthInvalidated,
  setActiveProfileHeader,
  type ClaimKind,
} from "./api";

export const authSessionQuery = queryOptions({
  queryKey: ["auth", "session"],
  queryFn: async ({ client }) => {
    const prevId = getActiveProfileHeader();
    const sess = await getAuthSession();
    const nextId = sess.authMode === "key" && sess.authenticated ? (sess.profileId ?? null) : null;
    // Clear any retained rotated-key screen if a different profile signed in.
    if (nextId !== null && pendingRotatedKey && pendingRotatedKey.profileId !== nextId) {
      setPendingRotatedKey(null);
    }
    // Only wipe caches when switching away from a real prior profile (never on
    // initial cold load null -> prf_X, which would discard window.__zeBoot).
    if (prevId !== null && prevId !== nextId) {
      clearProfileClientState(client, false);
    }
    setActiveProfileHeader(nextId);
    return sess;
  },
  staleTime: 30_000,
  retry: false,
});

// Holds a newly rotated permanent key above the auth gate so switching away to
// a password manager (which triggers visibilitychange -> unauthenticated) never
// unmounts and destroys the one-time key display before the user saves it.
let pendingRotatedKey: IssuedKeyResponse | null = null;
const rotatedKeyListeners = new Set<() => void>();

export function setPendingRotatedKey(issued: IssuedKeyResponse | null) {
  pendingRotatedKey = issued;
  for (const fn of rotatedKeyListeners) fn();
}

export function usePendingRotatedKey(): IssuedKeyResponse | null {
  return useSyncExternalStore(
    (cb) => {
      rotatedKeyListeners.add(cb);
      return () => rotatedKeyListeners.delete(cb);
    },
    () => pendingRotatedKey,
  );
}

const resetCallbacks = new Set<() => void>();

/** Registers a cleanup hook (e.g. close active SSE streams) invoked on logout, rotation or switch. */
export function onAuthReset(fn: () => void): () => void {
  resetCallbacks.add(fn);
  return () => resetCallbacks.delete(fn);
}

let channel: BroadcastChannel | null = null;
function authChannel(): BroadcastChannel | null {
  if (typeof BroadcastChannel === "undefined") return null;
  if (!channel) {
    try {
      channel = new BroadcastChannel("ze-auth");
    } catch {
      channel = null;
    }
  }
  return channel;
}

const AUTH_PING_KEY = "ze.auth.ping";

/**
 * Drops all browser profile caches, cancels in-flight profile queries, closes
 * active AI streams and notifies other tabs without persisting any profile data
 * or credentials to browser storage.
 */
export function clearProfileClientState(qc: QueryClient, broadcast = true) {
  bumpAuthEpoch();
  if (typeof window !== "undefined") {
    window.__zeBoot = undefined;
  }
  for (const fn of resetCallbacks) {
    try {
      fn();
    } catch {
      /* Ignore individual cleanup failures. */
    }
  }
  setActiveProfileHeader(null);
  try {
    localStorage.removeItem("ze.verticals.available");
  } catch {
    /* Optional. */
  }
  void qc.cancelQueries({
    predicate: (q) => q.queryKey[0] !== "auth" && q.queryKey[0] !== "manage",
  });
  qc.removeQueries({
    predicate: (q) => q.queryKey[0] !== "auth" && q.queryKey[0] !== "manage",
  });
  if (broadcast) {
    try {
      authChannel()?.postMessage("changed");
    } catch {
      /* Optional. */
    }
    try {
      // Timestamp-only ping for browsers without BroadcastChannel; contains no user data.
      localStorage.setItem(AUTH_PING_KEY, String(Date.now()));
    } catch {
      /* Optional. */
    }
  }
}

/** Updates session query cache and wipes stale profile state if the signed-in profile changed. */
export function applyAuthSession(qc: QueryClient, next: AuthSession, broadcast = true) {
  const prevId = getActiveProfileHeader();
  const nextId = next.authMode === "key" && next.authenticated ? (next.profileId ?? null) : null;
  if (nextId !== null && pendingRotatedKey && pendingRotatedKey.profileId !== nextId) {
    setPendingRotatedKey(null);
  }
  if (prevId !== nextId) {
    clearProfileClientState(qc, broadcast);
  }
  setActiveProfileHeader(nextId);
  qc.setQueryData(authSessionQuery.queryKey, next);
}

/**
 * Coordinates profile session invalidation across multiple tabs, bfcache
 * Back/Forward navigation, and 401/409 stale-tab responses.
 */
export function useAuthCoordinator(enabled: boolean) {
  const qc = useQueryClient();
  useEffect(() => {
    if (!enabled) return;
    const resync = (wipeFirst: boolean) => {
      if (wipeFirst) {
        clearProfileClientState(qc, false);
        // resetQueries synchronously resets status to "pending" (data: undefined),
        // notifies active useAuthSession() observers so authenticated views unmount
        // immediately, and triggers a fresh /api/auth/session fetch.
        void qc.resetQueries({ queryKey: authSessionQuery.queryKey });
      } else {
        void qc.invalidateQueries({ queryKey: authSessionQuery.queryKey });
      }
    };
    const unsubInvalid = onAuthInvalidated(() => resync(true));
    const ch = authChannel();
    const onMsg = () => resync(true);
    ch?.addEventListener("message", onMsg);
    const onStorage = (e: StorageEvent) => {
      if (e.key === AUTH_PING_KEY) resync(true);
    };
    const onPageShow = (e: PageTransitionEvent) => {
      if (e.persisted) resync(true);
    };
    const onVisibility = () => {
      if (document.visibilityState === "visible") resync(false);
    };
    window.addEventListener("storage", onStorage);
    window.addEventListener("pageshow", onPageShow);
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      unsubInvalid();
      ch?.removeEventListener("message", onMsg);
      window.removeEventListener("storage", onStorage);
      window.removeEventListener("pageshow", onPageShow);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [enabled, qc]);
}

export function useAuthSession() {
  const q = useQuery(authSessionQuery);
  const data = q.data;
  const keyMode = data?.authMode === "key";
  const authenticated = data ? data.authenticated : false;
  return {
    ...q,
    session: data,
    keyMode,
    authenticated,
  };
}

/** Validates an intended post-sign-in same-origin path. Never accepts external URLs. */
export function safeReturnPath(raw: string | undefined | null): string | null {
  if (!raw) return null;
  const s = raw.trim();
  if (!s.startsWith("/") || s.startsWith("//") || s.includes("://") || s.includes("\\")) {
    return null;
  }
  const pathOnly = s.split("?")[0]?.split("#")[0] ?? "";
  if (pathOnly === "/search" || pathOnly === "/settings") {
    return s.split("#")[0] ?? pathOnly;
  }
  return null;
}

/**
 * Parses `/access#k=<account-key>[&q=<query>]` preserving Unicode, literal `+`
 * (`%2B`), `&` (`%26`) and bangs (`!`).
 */
export function parseAccessFragment(hash: string): { key: string; q: string } {
  const clean = hash.startsWith("#") ? hash.slice(1) : hash;
  if (!clean) return { key: "", q: "" };
  const params = new URLSearchParams(clean);
  return {
    key: (params.get("k") ?? "").trim(),
    q: params.get("q") ?? "",
  };
}

/** Extracts `#t=<token>` from a URL fragment. */
export function parseTokenFragment(hash: string): string {
  const clean = hash.startsWith("#") ? hash.slice(1) : hash;
  if (!clean) return "";
  const params = new URLSearchParams(clean);
  return (params.get("t") ?? "").trim();
}

/** Parses a pasted invitation/claim/recovery link or raw token. */
export function parsePastedClaimInput(raw: string): { kind: ClaimKind; token: string } | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  if (trimmed.includes("#")) {
    try {
      const u = new URL(trimmed, window.location.origin);
      const token = parseTokenFragment(u.hash);
      if (!token) return null;
      if (u.pathname === "/claim") return { kind: "owner_claim", token };
      if (u.pathname === "/recover") return { kind: "recovery", token };
      if (u.pathname === "/invite") return { kind: "invite", token };
      return null;
    } catch {
      return null;
    }
  }
  return { kind: "invite", token: trimmed };
}

// Idempotent StrictMode-safe fragment & handoff captures: React StrictMode
// invokes useState initializers twice in development, so stripping the URL
// fragment inside an initializer must preserve the captured value across the
// second pass while still removing it from history immediately.
let capturedAccess: { key: string; q: string } | null = null;
let capturedClaim: { kind: ClaimKind; token: string } | null = null;

export function captureAccessFragment(): { key: string; q: string } {
  const hash = window.location.hash;
  if (hash) {
    capturedAccess = parseAccessFragment(hash);
    try {
      window.history.replaceState(null, "", "/access");
    } catch {
      /* Best effort in non-standard environments. */
    }
    return capturedAccess;
  }
  return capturedAccess ?? { key: "", q: "" };
}

export function clearCapturedAccess() {
  capturedAccess = null;
}

export function captureClaimToken(kind: ClaimKind): string {
  const hash = window.location.hash;
  if (hash) {
    const token = parseTokenFragment(hash);
    try {
      window.history.replaceState(null, "", window.location.pathname);
    } catch {
      /* Best effort. */
    }
    capturedClaim = token ? { kind, token } : null;
    return token;
  }
  const fromHandoff = takePendingClaimHandoff(kind);
  if (fromHandoff) {
    capturedClaim = { kind, token: fromHandoff };
    return fromHandoff;
  }
  if (capturedClaim && capturedClaim.kind === kind) {
    return capturedClaim.token;
  }
  return "";
}

export function clearCapturedClaim() {
  capturedClaim = null;
  pendingClaimHandoff = null;
}

// One-time in-memory handoff for pasted claim tokens so they never enter URLs or storage.
let pendingClaimHandoff: { kind: ClaimKind; token: string } | null = null;

export function setPendingClaimHandoff(v: { kind: ClaimKind; token: string } | null) {
  pendingClaimHandoff = v;
}

export function takePendingClaimHandoff(kind: ClaimKind): string {
  if (pendingClaimHandoff && pendingClaimHandoff.kind === kind) {
    const tok = pendingClaimHandoff.token;
    pendingClaimHandoff = null;
    return tok;
  }
  return "";
}
