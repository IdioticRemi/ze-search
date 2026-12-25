import { invalidateResults } from "./ai";
import { DEFAULT_TAG_EFFECTS } from "./site-tags";
import {
  infiniteQueryOptions,
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query";
import type { ArticlePaywallCheck, Prefs, SearchResponse } from "../gen/api";
import type { SearchLanguage } from "./languages";
import type { VerticalId } from "./verticals";
import {
  ApiError,
  checkPaywalls,
  fetchSearch,
  getActiveProfileHeader,
  getAuthEpoch,
  getPrefs,
  getDefinition,
  getRates,
  getWeather,
  listLenses,
  putPrefs,
  type PrefsUpdate,
  type SearchParams,
} from "./api";

export const lensesQuery = queryOptions({
  queryKey: ["lenses"],
  queryFn: listLenses,
  staleTime: 5 * 60_000,
});

export const DEFAULT_PREFS: Prefs = {
  safeSearch: 0,
  language: "auto",
  openInNewTab: false,
  favicons: true,
  suggestions: true,
  aiOnQuestion: true,
  tagEffects: DEFAULT_TAG_EFFECTS,
  tagLists: [],
  articlePaywallCheck: "off",
  peek: true,
  weather: false,
  shortcuts: [
    { kind: "bang", label: "Wikipedia", trigger: "w" },
    { kind: "bang", label: "YouTube", trigger: "yt" },
    { kind: "bang", label: "GitHub", trigger: "gh" },
    { kind: "bang", label: "Reddit", trigger: "r" },
  ],
  frontends: [],
  currencyRates: true,
  placesInWeb: true,
  translateTo: "",
};

export function sameResultScope(
  previousKey: readonly unknown[] | undefined,
  lens?: string,
  lang?: SearchLanguage,
  omit?: string,
): boolean {
  if (!previousKey) return false;
  if (previousKey[1] === "@images" && previousKey.length === 6) {
    return previousKey.at(-2) === (lens ?? "") && previousKey.at(-1) === (lang ?? "");
  }
  if (previousKey.length === 9) {
    return (
      previousKey.at(-4) === (lens ?? "") &&
      previousKey.at(-3) === (lang ?? "") &&
      previousKey.at(-2) === (omit ?? "")
    );
  }
  return (
    previousKey.at(-3) === (lens ?? "") &&
    previousKey.at(-2) === (lang ?? "") &&
    previousKey.at(-1) === (omit ?? "")
  );
}

/** A held translation request and "Search the web" for the same text differ. */
const searchText = (p: { q: string; web?: "1" }) => (p.web ? { q: p.q, web: true } : p.q);

export const searchQuery = (p: SearchParams) =>
  queryOptions({
    queryKey: [
      "search",
      searchText(p),
      p.page ?? "",
      p.time ?? "",
      p.type ?? "",
      p.lens ?? "",
      p.lang ?? "",
      p.omit ?? "",
      ...(p.bbox ? [p.bbox] : []),
    ],
    queryFn: ({ signal }) => fetchSearch(p, signal),
    staleTime: 5 * 60_000,
    gcTime: 30 * 60_000,
    refetchOnWindowFocus: p.type === "maps" ? false : undefined,
    refetchOnReconnect: p.type === "maps" ? false : undefined,
    // Be gentle with upstream: only retry pure network blips, never upstream errors.
    retry: (count, err) =>
      p.type !== "maps" && err instanceof ApiError && err.status === 0 && count < 1,
  });

/** Image results accumulate pages ("Show more") instead of paginating. */
export const imageSearchQuery = (p: {
  q: string;
  time?: string;
  lens?: string;
  lang?: SearchLanguage;
  web?: "1";
}) =>
  infiniteQueryOptions({
    // Under "search" so invalidateResults drops it with web results.
    queryKey: ["search", "@images", searchText(p), p.time ?? "", p.lens ?? "", p.lang ?? ""],
    queryFn: ({ pageParam, signal }) =>
      fetchSearch(
        {
          q: p.q,
          time: p.time,
          lens: p.lens,
          lang: p.lang,
          web: p.web,
          type: "images",
          page: pageParam || undefined,
        },
        signal,
      ),
    initialPageParam: "",
    getNextPageParam: (last, pages, lastParam, params) =>
      p.lens && last.next && !params.includes(last.next)
        ? last.next
        : nextImagePage(last, pages, lastParam, params),
    staleTime: 5 * 60_000,
    // A refetch replays every loaded page upstream; only do that on an
    // explicit new search, never on tab focus or reconnect.
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    gcTime: 30 * 60_000,
    retry: (count, err) => err instanceof ApiError && err.status === 0 && count < 1,
  });

/**
 * Stops paging when the provider has no next page, repeats a cursor, or a
 * page adds nothing new. Hidden results still count as progress, so filtering
 * a whole page does not prevent an explicit request for the next one.
 */
export function nextImagePage(
  last: SearchResponse,
  pages: SearchResponse[],
  _lastParam: string,
  params: string[],
): string | undefined {
  if (!last.next || params.includes(last.next)) return undefined;
  const seen = new Set(pages.slice(0, -1).flatMap((p) => p.results.map((r) => r.id)));
  return last.hidden > 0 || last.results.some((r) => !seen.has(r.id)) ? last.next : undefined;
}

/** Video pages share the image cursor guards; rows are revealed in local batches. */
export const videoSearchQuery = (p: {
  q: string;
  time?: string;
  lang?: SearchLanguage;
  web?: "1";
}) =>
  infiniteQueryOptions({
    queryKey: ["search", "@videos", searchText(p), p.time ?? "", p.lang ?? ""],
    queryFn: async ({ pageParam, signal }) => {
      const page = await fetchSearch(
        { ...p, type: "videos", page: pageParam || undefined },
        signal,
      );
      // A failed later page must leave the previous cursor available for an
      // explicit retry, rather than becoming a successful end of the list.
      if (pageParam && !page.results.length && !page.hidden && page.degraded.length) {
        throw new ApiError(502, "upstream_unavailable", "Sources didn't respond. Try again.");
      }
      return page;
    },
    initialPageParam: "",
    getNextPageParam: nextImagePage,
    staleTime: 5 * 60_000,
    gcTime: 30 * 60_000,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    retry: (count, err) => err instanceof ApiError && err.status === 0 && count < 1,
  });

export const prefsQuery = queryOptions({
  queryKey: ["prefs"],
  queryFn: getPrefs,
  staleTime: Infinity,
});

export function usePrefs(): Prefs {
  return useQuery(prefsQuery).data ?? DEFAULT_PREFS;
}

export type PrefsPatch = Partial<Prefs>;

function applyPrefsPatch(base: Prefs, patch: PrefsPatch): Prefs {
  return {
    ...base,
    ...patch,
    tagEffects: patch.tagEffects ? { ...base.tagEffects, ...patch.tagEffects } : base.tagEffects,
  };
}

/** The only preferences that can't change results. */
const RESULT_NEUTRAL = new Set(["shortcuts", "peek", "frontends", "weather"]);

type BoundPrefsPatch = {
  patch: PrefsPatch;
  epoch: number;
  profileId: string | null;
  key: symbol;
};

type PrefsWriteState = {
  epoch: number;
  confirmed: Prefs;
  pending: Map<symbol, PrefsPatch>;
};

const prefsWrites = new WeakMap<QueryClient, PrefsWriteState>();

function getPrefsWriteState(qc: QueryClient, epoch: number): PrefsWriteState {
  let st = prefsWrites.get(qc);
  if (!st || st.epoch !== epoch) {
    st = { epoch, confirmed: DEFAULT_PREFS, pending: new Map() };
    prefsWrites.set(qc, st);
  }
  return st;
}

function showPendingPrefs(qc: QueryClient, st: PrefsWriteState) {
  if (st.epoch !== getAuthEpoch()) return;
  let visible = st.confirmed;
  for (const patch of st.pending.values()) visible = applyPrefsPatch(visible, patch);
  qc.setQueryData(prefsQuery.queryKey, visible);
}

/**
 * Serialized optimistic preference update with server-confirmed rollback and
 * cross-device opt-out preservation (articlePaywallCheck, peek, shortcuts,
 * frontends, weather and translateTo are only included when explicitly patched, so unrelated saves on another device
 * cannot re-enable them or bring back an old list).
 * Each mutation binds its own auth epoch and profile ID synchronously at call time
 * so queued saves from a prior profile can never adopt a new profile's header.
 */
export function useUpdatePrefs() {
  const qc = useQueryClient();
  const mutation = useMutation({
    networkMode: "always",
    scope: { id: "prefs" },
    mutationFn: ({ patch, epoch, profileId }: BoundPrefsPatch) => {
      if (epoch !== getAuthEpoch()) {
        return Promise.reject(
          new ApiError(409, "profile_mismatch", "profile changed before save could run"),
        );
      }
      const st = getPrefsWriteState(qc, epoch);
      const payload: PrefsUpdate = applyPrefsPatch(st.confirmed, patch);
      if (patch.articlePaywallCheck === undefined) delete payload.articlePaywallCheck;
      if (patch.peek === undefined) delete payload.peek;
      if (patch.weather === undefined) delete payload.weather;
      if (patch.translateTo === undefined) delete payload.translateTo;
      if (patch.shortcuts === undefined) delete payload.shortcuts;
      if (patch.frontends === undefined) delete payload.frontends;
      return profileId ? putPrefs(payload, profileId) : putPrefs(payload);
    },
    onMutate: async ({ patch, epoch, key }: BoundPrefsPatch) => {
      if (epoch !== getAuthEpoch()) {
        return { key, epoch, aborted: true as const };
      }
      const st = getPrefsWriteState(qc, epoch);
      const cancelPrefs = qc.cancelQueries({ queryKey: prefsQuery.queryKey });
      if (st.pending.size === 0) {
        st.confirmed = qc.getQueryData(prefsQuery.queryKey) ?? DEFAULT_PREFS;
      }
      st.pending.set(key, patch);
      showPendingPrefs(qc, st);
      if (patch.articlePaywallCheck !== undefined) {
        await qc.cancelQueries({ queryKey: ["paywall-checks"] });
      }
      await cancelPrefs;
      return { key, epoch, aborted: false as const };
    },
    onSettled: (saved, _err, { patch }, ctx) => {
      if (!ctx || ctx.aborted || ctx.epoch !== getAuthEpoch()) return;
      const st = getPrefsWriteState(qc, ctx.epoch);
      st.pending.delete(ctx.key);
      if (saved) {
        st.confirmed = {
          ...saved,
          articlePaywallCheck:
            saved.articlePaywallCheck ??
            patch.articlePaywallCheck ??
            st.confirmed.articlePaywallCheck,
          shortcuts: saved.shortcuts ?? patch.shortcuts ?? st.confirmed.shortcuts,
        };
      }
      showPendingPrefs(qc, st);
      // A forecast for the previous home area must not outlive it.
      if ("homeArea" in patch || "weather" in patch) {
        void qc.resetQueries({ queryKey: ["weather"] });
      }
      if (saved && Object.keys(patch).some((k) => !RESULT_NEUTRAL.has(k))) {
        invalidateResults(qc);
      }
    },
  });
  return {
    ...mutation,
    mutate: (patch: PrefsPatch, options?: Parameters<typeof mutation.mutate>[1]) =>
      mutation.mutate(
        { patch, epoch: getAuthEpoch(), profileId: getActiveProfileHeader(), key: Symbol() },
        options,
      ),
    mutateAsync: (patch: PrefsPatch, options?: Parameters<typeof mutation.mutateAsync>[1]) =>
      mutation.mutateAsync(
        { patch, epoch: getAuthEpoch(), profileId: getActiveProfileHeader(), key: Symbol() },
        options,
      ),
  };
}

/** Only requested for a currency query with the setting on; never retried. */
export const ratesQuery = queryOptions({
  queryKey: ["rates"],
  queryFn: ({ signal }) => getRates(signal),
  staleTime: 60 * 60_000,
  retry: false,
});

/**
 * Only requested for a weather query with the setting on; never retried. The
 * server caches forecasts and knows the time, so each search asks it again. q is
 * only in the key for that: it isn't sent.
 */
export const weatherForecastQuery = (q: string) =>
  queryOptions({
    queryKey: ["weather", q],
    queryFn: ({ signal }) => getWeather(signal),
    staleTime: 0,
    retry: false,
    refetchOnReconnect: false,
  });

/** The bundled dictionary never changes while the server runs. Failures aren't kept. */
export const definitionQuery = (word: string) =>
  queryOptions({
    queryKey: ["define", word],
    queryFn: ({ signal }) => getDefinition(word, signal),
    staleTime: 60 * 60_000,
    retry: false,
  });

export function paywallCheckAllows(
  mode: ArticlePaywallCheck | undefined,
  vertical: VerticalId,
): boolean {
  if (mode === "news") return vertical === "news";
  if (mode === "web_and_news") return vertical === "web" || vertical === "news";
  return false;
}

/**
 * Post-render per-article paywall check. Cached in browser memory for Back
 * navigation (matching searchQuery's 30m gcTime), never auto-retried, and
 * never refetched on focus, reconnect, remount, or failed search refreshes.
 * Non-abort failures resolve cleanly to an empty verdict list so toggling
 * `enabled` during a failed background refresh cannot replay a failed POST.
 */
export const paywallChecksQuery = (handles: string[], scope = "") =>
  queryOptions({
    queryKey: scope ? ["paywall-checks", scope, ...handles] : ["paywall-checks", ...handles],
    queryFn: async ({ signal }) => {
      try {
        return await checkPaywalls(handles, signal);
      } catch (err) {
        if (signal.aborted || (err instanceof DOMException && err.name === "AbortError")) {
          throw err;
        }
        return { restricted: [] };
      }
    },
    staleTime: Infinity,
    gcTime: 30 * 60_000,
    retry: false,
    retryOnMount: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    refetchOnMount: false,
  });
