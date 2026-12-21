import { queryOptions } from "@tanstack/react-query";
import {
  CompareOverlapShared,
  CompareOverlapUnique,
  CompareSourceEmpty,
  CompareSourceError,
  CompareSourceOK,
  CompareSourceRateLimited,
  type CompareResponse,
  type CompareSource,
  type CompareSourceResult,
  type CompareSummary,
} from "../gen/api";
import { getCompareSources } from "./api";

export const compareSourcesQuery = queryOptions({
  queryKey: ["compare-sources"],
  queryFn: ({ signal }) => getCompareSources(signal),
  staleTime: 60_000,
  refetchOnWindowFocus: false,
  retry: false,
});

export function defaultSelectedSourceIds(sources: readonly CompareSource[]): string[] {
  return sources.filter((s) => s.defaultSelected).map((s) => s.id);
}

export function selectionCostSummary(
  sources: readonly CompareSource[],
  selectedIds: ReadonlySet<string>,
): { fallback: CompareSource[]; metered: CompareSource[]; uncacheable: CompareSource[] } {
  const chosen = sources.filter((s) => selectedIds.has(s.id));
  return {
    fallback: chosen.filter((s) => s.useMode === "fallback"),
    metered: chosen.filter((s) => s.metered),
    uncacheable: chosen.filter((s) => !s.cacheable),
  };
}

/**
 * Replaces a single retried source column and recomputes overlap annotations
 * and summary counts purely in memory so retrying one failed source never
 * re-queries healthy (or metered) siblings.
 */
export function mergeCompareSourceUpdate(
  prev: CompareResponse,
  updated: CompareSourceResult,
  extraTookMs: number,
): CompareResponse {
  const sourceOrder = prev.sources.map((s) => s.sourceId);
  const sources: CompareSourceResult[] = prev.sources.map((s) =>
    s.sourceId === updated.sourceId
      ? { ...updated, results: updated.results.map((r) => ({ ...r })) }
      : { ...s, results: s.results.map((r) => ({ ...r })) },
  );

  const keyRanks = new Map<string, Map<string, number>>();
  for (const sr of sources) {
    for (const row of sr.results) {
      let ranks = keyRanks.get(row.overlapKey);
      if (!ranks) {
        ranks = new Map<string, number>();
        keyRanks.set(row.overlapKey, ranks);
      }
      if (!ranks.has(sr.sourceId)) {
        ranks.set(sr.sourceId, row.rank);
      }
    }
  }

  let sharedUrls = 0;
  let allSourcesShared = 0;
  for (const ranks of keyRanks.values()) {
    if (ranks.size >= 2) sharedUrls++;
    if (sources.length >= 2 && ranks.size === sources.length) allSourcesShared++;
  }

  let succeeded = 0;
  let failed = 0;
  let empty = 0;

  for (const sr of sources) {
    if (sr.state === CompareSourceOK) {
      succeeded++;
    } else if (sr.state === CompareSourceEmpty) {
      succeeded++;
      empty++;
    } else if (sr.state === CompareSourceError || sr.state === CompareSourceRateLimited) {
      failed++;
    }

    const seenShared = new Set<string>();
    const seenUnique = new Set<string>();
    for (const row of sr.results) {
      const ranks = keyRanks.get(row.overlapKey)!;
      const matchedSourceIds: string[] = [];
      const otherRanks: Record<string, number> = {};
      let hasOther = false;
      for (const sid of sourceOrder) {
        const rank = ranks.get(sid);
        if (rank === undefined) continue;
        matchedSourceIds.push(sid);
        if (sid !== sr.sourceId) {
          otherRanks[sid] = rank;
          hasOther = true;
        }
      }
      row.matchedSourceIds = matchedSourceIds;
      row.otherRanks = hasOther ? otherRanks : undefined;
      if (matchedSourceIds.length >= 2) {
        row.overlap = CompareOverlapShared;
        seenShared.add(row.overlapKey);
      } else {
        row.overlap = CompareOverlapUnique;
        seenUnique.add(row.overlapKey);
      }
    }
    sr.overlapCount = seenShared.size;
    sr.uniqueCount = seenUnique.size;
  }

  const summary: CompareSummary = {
    totalUniqueUrls: keyRanks.size,
    sharedUrls,
    allSourcesShared,
    succeeded,
    failed,
    empty,
    queriedCount: sources.length,
  };

  return {
    ...prev,
    tookMs: prev.tookMs + extraTookMs,
    sources,
    summary,
  };
}
