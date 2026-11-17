import { invalidateResults } from "./ai";
import { DEFAULT_TAG_EFFECTS } from "./site-tags";
import {
  infiniteQueryOptions,
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import type { Prefs, SearchResponse } from "../gen/api";
import {
  ApiError,
  fetchSearch,
  getPrefs,
  getRates,
  listLenses,
  putPrefs,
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
  currencyRates: true,
  placesInWeb: true,
};

export const searchQuery = (p: SearchParams) =>
  queryOptions({
    queryKey: ["search", p.q, p.page ?? "", p.time ?? "", p.type ?? "", p.lens ?? ""],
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
export const imageSearchQuery = (p: { q: string; time?: string; lens?: string }) =>
  infiniteQueryOptions({
    // Under "search" so invalidateResults drops it with web results.
    queryKey: ["search", "@images", p.q, p.time ?? "", p.lens ?? ""],
    queryFn: ({ pageParam, signal }) =>
      fetchSearch(
        { q: p.q, time: p.time, lens: p.lens, type: "images", page: pageParam || undefined },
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
export const videoSearchQuery = (p: { q: string; time?: string }) =>
  infiniteQueryOptions({
    queryKey: ["search", "@videos", p.q, p.time ?? ""],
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

/** Optimistic preference update with rollback on failure. */
export function useUpdatePrefs() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: putPrefs,
    onMutate: async (next) => {
      await qc.cancelQueries({ queryKey: prefsQuery.queryKey });
      const prev = qc.getQueryData(prefsQuery.queryKey);
      qc.setQueryData(prefsQuery.queryKey, next);
      return { prev };
    },
    onError: (_err, _next, ctx) => {
      if (ctx?.prev) qc.setQueryData(prefsQuery.queryKey, ctx.prev);
    },
    onSuccess: (saved) => {
      qc.setQueryData(prefsQuery.queryKey, saved);
      // Safe search / language change results.
      invalidateResults(qc);
    },
  });
}

/** Only requested for a currency query with the setting on; never retried. */
export const ratesQuery = queryOptions({
  queryKey: ["rates"],
  queryFn: ({ signal }) => getRates(signal),
  staleTime: 60 * 60_000,
  retry: false,
});
