import type { Result } from "../gen/api";
import { categoryLabel } from "./map-links";

export const RADIUS_KM_OPTIONS = [1, 5, 10, 25] as const;
export type RadiusKm = (typeof RADIUS_KM_OPTIONS)[number];

const RADIUS_KM_SET = new Set<number>(RADIUS_KM_OPTIONS);
const MAX_CATEGORY_LENGTH = 100;

/**
 * Normalizes a place category so formatting differences (case, spaces,
 * underscores) collapse into one filter key. Blank values become undefined.
 */
export function normalizePlaceCategory(raw: string | undefined): string | undefined {
  if (!raw) return undefined;
  const trimmed = raw.replaceAll("_", " ").trim().toLowerCase().replace(/\s+/g, "_");
  if (!trimmed || trimmed.length > MAX_CATEGORY_LENGTH) return undefined;
  return trimmed;
}

function hasControlChar(value: string): boolean {
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i);
    if (code < 0x20 || code === 0x7f) return true;
  }
  return false;
}

/** Parses and validates the Maps-only `category` URL param. */
export function parsePlaceCategory(raw: unknown): string | undefined {
  if (typeof raw !== "string" || hasControlChar(raw)) return undefined;
  return normalizePlaceCategory(raw);
}

/** Parses and validates the Maps-only `radiusKm` URL param against allowed radii. */
export function parseRadiusKm(raw: unknown): RadiusKm | undefined {
  let value: number;
  if (typeof raw === "number") {
    value = raw;
  } else if (typeof raw === "string") {
    if (!/^(?:1|5|10|25)$/.test(raw)) return undefined;
    value = Number(raw);
  } else {
    return undefined;
  }
  return RADIUS_KM_SET.has(value) ? (value as RadiusKm) : undefined;
}

/** Zero meters is a valid distance; only missing, negative, or non-finite values are unavailable. */
export function hasDistanceM(distanceM: number | undefined): distanceM is number {
  return typeof distanceM === "number" && Number.isFinite(distanceM) && distanceM >= 0;
}

export type PlaceCategoryOption = {
  value: string;
  label: string;
  count: number;
};

/** Derives sorted category filter choices from the currently returned place results. */
export function placeCategoryOptions(results: readonly Result[]): PlaceCategoryOption[] {
  const counts = new Map<string, number>();
  for (const r of results) {
    if (!r.place) continue;
    const key = normalizePlaceCategory(r.place.category);
    if (!key) continue;
    counts.set(key, (counts.get(key) ?? 0) + 1);
  }
  return [...counts.entries()]
    .map(([value, count]) => ({ value, label: categoryLabel(value), count }))
    .sort((a, b) => b.count - a.count || a.label.localeCompare(b.label));
}

export type PlaceFilterState = {
  category?: string;
  radiusKm?: RadiusKm;
};

export type PlaceFilterResult = {
  /** Ordered subset of input results matching active filters; input is never mutated. */
  visible: Result[];
  /** Number of place entries in the original input list. */
  total: number;
  /** Number of place entries in the original list with a valid distanceM (including 0 m). */
  withDistance: number;
  /** Number of place entries in the original list missing a valid distanceM. */
  missingDistance: number;
  /** Number of category-eligible entries excluded specifically because distanceM was unavailable. */
  missingDistanceExcluded: number;
  /** True when at least one category or radius filter is active. */
  active: boolean;
  /** True when active filters matched zero entries from a non-empty list. */
  noMatches: boolean;
};

/**
 * Pure filter over `api.Result.place`. Preserves result order and leaves the
 * input array and result objects untouched. Unknown categories and missing
 * distances remain visible until their corresponding filter is applied.
 */
export function filterPlaces(
  results: readonly Result[],
  filters: PlaceFilterState,
): PlaceFilterResult {
  const category = normalizePlaceCategory(filters.category);
  const radiusKm =
    filters.radiusKm !== undefined && RADIUS_KM_SET.has(filters.radiusKm)
      ? filters.radiusKm
      : undefined;
  const maxDistanceM = radiusKm !== undefined ? radiusKm * 1000 : undefined;
  const active = category !== undefined || maxDistanceM !== undefined;

  const visible: Result[] = [];
  let total = 0;
  let withDistance = 0;
  let missingDistance = 0;
  let missingDistanceExcluded = 0;

  for (const r of results) {
    if (!r.place) continue;
    total++;
    const hasDist = hasDistanceM(r.place.distanceM);
    if (hasDist) withDistance++;
    else missingDistance++;

    if (category !== undefined && normalizePlaceCategory(r.place.category) !== category) {
      continue;
    }
    if (maxDistanceM !== undefined) {
      if (!hasDist) {
        missingDistanceExcluded++;
        continue;
      }
      if (r.place.distanceM! > maxDistanceM) {
        continue;
      }
    }
    visible.push(r);
  }

  return {
    visible,
    total,
    withDistance,
    missingDistance,
    missingDistanceExcluded,
    active,
    noMatches: active && total > 0 && visible.length === 0,
  };
}
