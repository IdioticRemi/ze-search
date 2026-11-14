import { invalidateResults } from "./ai";
import { queryOptions, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { Prefs } from "../gen/api";
import { ApiError, fetchSearch, getPrefs, putPrefs, type SearchParams } from "./api";

export const DEFAULT_PREFS: Prefs = {
  safeSearch: 0,
  language: "auto",
  openInNewTab: false,
  favicons: true,
  suggestions: true,
  aiOnQuestion: true,
};

export const searchQuery = (p: SearchParams) =>
  queryOptions({
    queryKey: ["search", p.q, p.page ?? "", p.time ?? ""],
    queryFn: ({ signal }) => fetchSearch(p, signal),
    staleTime: 5 * 60_000,
    gcTime: 30 * 60_000,
    // Be gentle with upstream: only retry pure network blips, never upstream errors.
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
