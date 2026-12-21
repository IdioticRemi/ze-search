import {
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query";
import { useEffect, useSyncExternalStore } from "react";
import type { AuthSession, IssuedKeyResponse } from "../gen/api";
import {
  ApiError,
  bumpAuthEpoch,
  getActiveProfileHeader,
  getAuthEpoch,
  getAuthSession,
  onAuthInvalidated,
  setActiveProfileHeader,
  withProfileHeader,
  type ClaimKind,
} from "./api";
import { clearInMemorySearchHistory, purgeSearchHistory } from "./history";

// Monotonic sequence guard so a canceled or superseded /api/auth/session lookup
// can never overwrite activeProfileHeader or wipe caches after a newer reset/login.
let sessionFetchSeq = 0;

const AUTH_SESSION_KEY = ["auth", "session"] as const;

export const authSessionQuery = queryOptions({
  queryKey: AUTH_SESSION_KEY,
  networkMode: "always",
  queryFn: async ({ client, signal }): Promise<AuthSession> => {
    const seq = ++sessionFetchSeq;
    const prevId = getActiveProfileHeader();
    const sess = await getAuthSession(signal);
    if (signal.aborted || seq !== sessionFetchSeq) {
      // Never overwrite a newer authoritative session (e.g. from applyAuthSession
      // or sign-out) with a superseded/stale lookup response.
      const current = client.getQueryData<AuthSession>(AUTH_SESSION_KEY);
      if (current !== undefined) return current;
      throw new DOMException("superseded", "AbortError");
    }
    if (!sess || (sess.authMode !== "none" && sess.authMode !== "key")) {
      throw new ApiError(502, "invalid_session", "Received an unexpected response from ze-search.");
    }
    const nextId = sess.authMode === "key" && sess.authenticated ? (sess.profileId ?? null) : null;
    // Clear any retained rotated-key screen if a different profile signed in.
    if (nextId !== null && pendingRotatedKey && pendingRotatedKey.profileId !== nextId) {
      setPendingRotatedKey(null);
    }
    // Resolve any pending cross-tab history check against the authoritative session
    // so dual BroadcastChannel + storage events never cancel and drop the outgoing profile.
    const pendingCheck = pendingHistoryCheckProfile;
    pendingHistoryCheckProfile = null;
    if (pendingCheck && pendingCheck !== nextId) {
      purgeProfileHistoryOrWarn(pendingCheck);
    }
    // Only wipe caches when switching away from a real prior profile (never on
    // initial cold load null -> prf_X, which would discard window.__zeBoot).
    // Pass cancelAuth=false because this queryFn itself IS the active auth fetch.
    if (prevId !== null && prevId !== nextId) {
      clearProfileClientState(client, false, false);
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
  if (issued) rotatedKeyLost = null;
  for (const fn of rotatedKeyListeners) fn();
}

// Set when a key rotation succeeded but its key had to be hidden (the session
// could not be confirmed). Lives above the auth gate, like pendingRotatedKey,
// so the recovery notice survives Settings unmounting to the sign-in gate.
type RotatedKeyLost = { profileId: string; uncertain: boolean };
let rotatedKeyLost: RotatedKeyLost | null = null;

/**
 * Records the profile whose new key was hidden (non-secret ID), or clears it.
 * `uncertain` means the response was lost, so the rotation may not have happened.
 */
export function setRotatedKeyLost(profileId: string | null, uncertain = false) {
  rotatedKeyLost = profileId ? { profileId, uncertain } : null;
  for (const fn of rotatedKeyListeners) fn();
}

export function useRotatedKeyLost(): RotatedKeyLost | null {
  return useSyncExternalStore(
    (cb) => {
      rotatedKeyListeners.add(cb);
      return () => rotatedKeyListeners.delete(cb);
    },
    () => rotatedKeyLost,
  );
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

// Tracks an outgoing profile across overlapping cross-tab auth notifications
// (e.g. BroadcastChannel + storage ping) until an authoritative session resolves.
let pendingHistoryCheckProfile: string | null = null;

const PURGE_WARN_KEY = "ze.history.purge_warn";

function readInitialPurgeWarn(): Set<string> {
  try {
    if (typeof window !== "undefined" && sessionStorage.getItem(PURGE_WARN_KEY) === "1") {
      return new Set(["*"]);
    }
  } catch {
    /* Optional. */
  }
  return new Set();
}

let failedHistoryPurgeProfiles = readInitialPurgeWarn();
const historyPurgeListeners = new Set<() => void>();

function notifyHistoryPurge() {
  for (const fn of historyPurgeListeners) fn();
}

function syncPurgeWarnFlag() {
  try {
    if (failedHistoryPurgeProfiles.size > 0) sessionStorage.setItem(PURGE_WARN_KEY, "1");
    else sessionStorage.removeItem(PURGE_WARN_KEY);
  } catch {
    /* Optional. */
  }
}

export function dismissHistoryPurgeFailures() {
  if (failedHistoryPurgeProfiles.size === 0) return;
  failedHistoryPurgeProfiles = new Set();
  syncPurgeWarnFlag();
  notifyHistoryPurge();
}

export function useHistoryPurgeFailed(): boolean {
  return useSyncExternalStore(
    (cb) => {
      historyPurgeListeners.add(cb);
      return () => historyPurgeListeners.delete(cb);
    },
    () => failedHistoryPurgeProfiles.size > 0,
  );
}

/**
 * Purges a profile's local search history and records a sticky notice if storage
 * refused removal. A later purge of a different profile never clears an earlier failure.
 */
export function purgeProfileHistoryOrWarn(profileId: string | null | undefined): boolean {
  if (!profileId) return true;
  const ok = purgeSearchHistory(profileId);
  if (!ok) {
    if (!failedHistoryPurgeProfiles.has(profileId)) {
      failedHistoryPurgeProfiles = new Set(failedHistoryPurgeProfiles).add(profileId);
      syncPurgeWarnFlag();
      notifyHistoryPurge();
    }
  } else if (failedHistoryPurgeProfiles.has(profileId)) {
    failedHistoryPurgeProfiles = new Set(failedHistoryPurgeProfiles);
    failedHistoryPurgeProfiles.delete(profileId);
    syncPurgeWarnFlag();
    notifyHistoryPurge();
  }
  return ok;
}

/**
 * Drops all browser profile caches, cancels in-flight profile queries, closes
 * active AI streams and notifies other tabs without persisting any profile data
 * or credentials to browser storage.
 */
export function clearProfileClientState(
  qc: QueryClient,
  broadcast = true,
  cancelAuth = true,
  purgeHistory = true,
) {
  sessionFetchSeq++;
  bumpAuthEpoch();
  if (typeof window !== "undefined") {
    // Stop a boot prefetch still in flight for the previous profile.
    window.__zeBoot?.abort?.abort();
    window.__zeBoot = undefined;
  }
  const prevProfileId = getActiveProfileHeader();
  for (const fn of resetCallbacks) {
    try {
      fn();
    } catch {
      /* Ignore individual cleanup failures. */
    }
  }
  setActiveProfileHeader(null);
  if (purgeHistory && prevProfileId) {
    if (pendingHistoryCheckProfile === prevProfileId) pendingHistoryCheckProfile = null;
    purgeProfileHistoryOrWarn(prevProfileId);
  }
  clearInMemorySearchHistory();
  try {
    localStorage.removeItem("ze.verticals.available");
  } catch {
    /* Optional. */
  }
  void qc.cancelQueries({
    predicate: (q) => q.queryKey[0] !== "manage" && (cancelAuth || q.queryKey[0] !== "auth"),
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
  sessionFetchSeq++;
  void qc.cancelQueries({ queryKey: authSessionQuery.queryKey });
  const prevId = getActiveProfileHeader();
  const nextId = next.authMode === "key" && next.authenticated ? (next.profileId ?? null) : null;
  if (nextId !== null && pendingRotatedKey && pendingRotatedKey.profileId !== nextId) {
    setPendingRotatedKey(null);
  }
  const pendingCheck = pendingHistoryCheckProfile;
  pendingHistoryCheckProfile = null;
  if (pendingCheck && pendingCheck !== nextId) {
    purgeProfileHistoryOrWarn(pendingCheck);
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
    const resync = (wipeFirst: boolean, purgeHistory = true) => {
      if (wipeFirst) {
        clearProfileClientState(qc, false, true, purgeHistory);
        // resetQueries synchronously resets status to "pending" (data: undefined),
        // notifies active useAuthSession() observers so authenticated views unmount
        // immediately, and triggers a fresh /api/auth/session fetch.
        void qc.resetQueries({ queryKey: authSessionQuery.queryKey });
      } else {
        void qc.invalidateQueries({ queryKey: authSessionQuery.queryKey });
      }
    };
    const resyncCheckingProfile = () => {
      // Clear in-memory history immediately so a prior profile never flashes;
      // preserve the outgoing profile ID across overlapping BroadcastChannel + storage
      // notifications so authSessionQuery.queryFn purges it if signed out or switched,
      // while keeping same-profile history intact.
      const prevProfile = getActiveProfileHeader();
      if (prevProfile) pendingHistoryCheckProfile = prevProfile;
      resync(true, false);
    };
    const unsubInvalid = onAuthInvalidated(() => resync(true));
    const ch = authChannel();
    const onMsg = () => resyncCheckingProfile();
    ch?.addEventListener("message", onMsg);
    const onStorage = (e: StorageEvent) => {
      if (e.key === AUTH_PING_KEY) resyncCheckingProfile();
    };
    const onPageShow = (e: PageTransitionEvent) => {
      if (e.persisted) resyncCheckingProfile();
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
  const modeKnown = data?.authMode === "none" || data?.authMode === "key";
  const authenticated = data ? data.authenticated : false;
  // Keep the retry screen mounted across refetch() instead of flashing blank.
  const waitingForSession = q.isPending && !data && q.errorUpdateCount === 0;
  return {
    ...q,
    session: data,
    keyMode,
    modeKnown,
    authenticated,
    waitingForSession,
  };
}

type BoundProfileMutationVars<TArgs> = {
  args: TArgs;
  epoch: number;
  profileId: string | null;
};

/**
 * Profile-scoped mutation hook that binds authEpoch and activeProfileHeader
 * synchronously at mutate() call time, runs with networkMode:"always" (never
 * pausing offline to resume later under a different profile), pins X-Ze-Profile
 * for the exact originating profile, and ignores stale callbacks after a switch.
 */
export function useProfileMutation<TData = unknown, TArgs = void, TContext = unknown>(options: {
  mutationFn: (args: TArgs) => Promise<TData>;
  onMutate?: (args: TArgs) => Promise<TContext> | TContext;
  onSuccess?: (data: TData, args: TArgs, ctx: TContext | undefined) => unknown;
  onError?: (err: unknown, args: TArgs, ctx: TContext | undefined) => unknown;
  onSettled?: (
    data: TData | undefined,
    err: unknown,
    args: TArgs,
    ctx: TContext | undefined,
  ) => unknown;
  /**
   * Optional handler called ONLY when the mutation succeeded on the server after
   * the auth epoch changed mid-flight (e.g. key rotation racing with a session
   * refresh). Callers must verify live server session state before displaying
   * any one-time credential so a cross-tab switch cannot expose it.
   */
  onSuccessAfterEpochChange?: (data: TData, args: TArgs) => unknown;
  scope?: { id: string };
}) {
  const mutation = useMutation({
    networkMode: "always",
    scope: options.scope,
    mutationFn: ({ args, epoch, profileId }: BoundProfileMutationVars<TArgs>, meta) => {
      if (epoch !== getAuthEpoch()) {
        return Promise.reject(
          new ApiError(409, "profile_mismatch", "profile changed before action could run"),
        );
      }
      return withProfileHeader(profileId, () =>
        (options.mutationFn as (a: TArgs, m: unknown) => Promise<TData>)(args, meta),
      );
    },
    onMutate: async ({ args, epoch }: BoundProfileMutationVars<TArgs>) => {
      if (epoch !== getAuthEpoch()) {
        return { epoch, userCtx: undefined as TContext | undefined };
      }
      const userCtx = options.onMutate ? await options.onMutate(args) : undefined;
      return { epoch, userCtx };
    },
    onSuccess: (data, { args, epoch }, ctx) => {
      if (epoch !== getAuthEpoch()) {
        return options.onSuccessAfterEpochChange?.(data, args);
      }
      return options.onSuccess?.(data, args, ctx?.userCtx);
    },
    onError: (err, { args, epoch }, ctx) => {
      if (epoch !== getAuthEpoch()) return;
      return options.onError?.(err, args, ctx?.userCtx);
    },
    onSettled: (data, err, { args, epoch }, ctx) => {
      if (epoch !== getAuthEpoch()) return;
      return options.onSettled?.(data, err, args, ctx?.userCtx);
    },
  });

  return {
    ...mutation,
    variables: mutation.variables?.args,
    mutate: ((args: TArgs, mutateOptions?: Parameters<typeof mutation.mutate>[1]) =>
      mutation.mutate(
        { args, epoch: getAuthEpoch(), profileId: getActiveProfileHeader() },
        mutateOptions,
      )) as TArgs extends void
      ? (args?: void, mutateOptions?: Parameters<typeof mutation.mutate>[1]) => void
      : (args: TArgs, mutateOptions?: Parameters<typeof mutation.mutate>[1]) => void,
    mutateAsync: ((args: TArgs, mutateOptions?: Parameters<typeof mutation.mutateAsync>[1]) =>
      mutation.mutateAsync(
        { args, epoch: getAuthEpoch(), profileId: getActiveProfileHeader() },
        mutateOptions,
      )) as TArgs extends void
      ? (args?: void, mutateOptions?: Parameters<typeof mutation.mutateAsync>[1]) => Promise<TData>
      : (args: TArgs, mutateOptions?: Parameters<typeof mutation.mutateAsync>[1]) => Promise<TData>,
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
  if (
    pathOnly === "/search" ||
    pathOnly === "/settings" ||
    pathOnly === "/saved" ||
    pathOnly === "/alerts"
  ) {
    return s.split("#")[0] ?? pathOnly;
  }
  return null;
}

/**
 * Where to go after signing in. A resumed search is bound to the profile that
 * just signed in with `_p`, so the server refuses it if another tab switches the
 * cookie first; a page owned by a different profile is never resumed.
 */
export function resumeTarget(
  safeReturn: string | null,
  profileId: string | undefined,
  expectedProfile: string | undefined,
): string | null {
  if (!safeReturn) return null;
  if (expectedProfile && profileId !== expectedProfile) return null;
  const url = new URL(safeReturn, window.location.origin);
  if (url.pathname === "/search" && profileId) url.searchParams.set("_p", profileId);
  return url.pathname + url.search;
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
