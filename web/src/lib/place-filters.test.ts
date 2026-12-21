import { expect, test } from "vite-plus/test";
import type { Result } from "../gen/api";
import { groupOpenAt, parseOpenAt } from "./opening-hours";
import {
  RADIUS_KM_OPTIONS,
  filterPlaces,
  hasDistanceM,
  normalizePlaceCategory,
  parsePlaceCategory,
  parseRadiusKm,
  placeCategoryOptions,
} from "./place-filters";

function place(
  id: string,
  opts: { category?: string; distanceM?: number; openingHours?: string } = {},
): Result {
  return {
    id,
    kind: "place",
    title: id,
    url: `https://openstreetmap.org/node/${id}`,
    host: "openstreetmap.org",
    displayUrl: "",
    snippet: "",
    sources: [],
    place: {
      lat: 51.05,
      lon: 3.72,
      category: opts.category,
      distanceM: opts.distanceM,
      openingHours: opts.openingHours,
    },
  };
}

test("category normalization collapses case, spaces and underscores", () => {
  expect(normalizePlaceCategory("bakery")).toBe("bakery");
  expect(normalizePlaceCategory("  Bakery  ")).toBe("bakery");
  expect(normalizePlaceCategory("Fast Food")).toBe("fast_food");
  expect(normalizePlaceCategory("fast_food")).toBe("fast_food");
  expect(normalizePlaceCategory("FAST   FOOD")).toBe("fast_food");
  expect(normalizePlaceCategory("administrative territorial entity")).toBe(
    "administrative_territorial_entity",
  );
  expect(normalizePlaceCategory("_bakery_")).toBe("bakery");
  expect(normalizePlaceCategory("___")).toBeUndefined();
  expect(normalizePlaceCategory(" _ ")).toBeUndefined();
  expect(normalizePlaceCategory("")).toBeUndefined();
  expect(normalizePlaceCategory("   ")).toBeUndefined();
  expect(normalizePlaceCategory(undefined)).toBeUndefined();
});

test("URL param validation strictly validates category and radiusKm", () => {
  expect(parsePlaceCategory("Fast Food")).toBe("fast_food");
  expect(parsePlaceCategory("___")).toBeUndefined();
  expect(parsePlaceCategory("")).toBeUndefined();
  expect(parsePlaceCategory("   ")).toBeUndefined();
  expect(parsePlaceCategory("bad\ncat")).toBeUndefined();
  expect(parsePlaceCategory("a".repeat(101))).toBeUndefined();
  expect(parsePlaceCategory(123)).toBeUndefined();

  expect(RADIUS_KM_OPTIONS).toEqual([1, 5, 10, 25]);
  for (const km of RADIUS_KM_OPTIONS) {
    expect(parseRadiusKm(String(km))).toBe(km);
    expect(parseRadiusKm(km)).toBe(km);
  }
  for (const bad of ["", "0", "-1", "2", "1.5", "01", "50", "5km", "abc", null, undefined, 0, -5]) {
    expect(parseRadiusKm(bad)).toBeUndefined();
  }
});

test("hasDistanceM preserves zero meters and rejects invalid values", () => {
  expect(hasDistanceM(0)).toBe(true);
  expect(hasDistanceM(1000)).toBe(true);
  expect(hasDistanceM(undefined)).toBe(false);
  expect(hasDistanceM(-1)).toBe(false);
  expect(hasDistanceM(Number.NaN)).toBe(false);
  expect(hasDistanceM(Number.POSITIVE_INFINITY)).toBe(false);
});

test("placeCategoryOptions derives normalized counts sorted by frequency then label", () => {
  const results = [
    place("1", { category: "Bakery" }),
    place("2", { category: "fast_food" }),
    place("3", { category: "bakery" }),
    place("4", { category: "Fast  Food" }),
    place("5", { category: "cafe" }),
    place("6", { category: "bakery" }),
    place("7", { category: "   " }),
    place("8"),
  ];
  expect(placeCategoryOptions(results)).toEqual([
    { value: "bakery", label: "Bakery", count: 3 },
    { value: "fast_food", label: "Fast food", count: 2 },
    { value: "cafe", label: "Cafe", count: 1 },
  ]);
});

test("unknown categories and missing distances remain visible until filtered", () => {
  const results = [
    place("zero", { category: "bakery", distanceM: 0 }),
    place("unknown-cat", { distanceM: 500 }),
    place("missing-dist", { category: "bakery" }),
    place("both-unknown"),
  ];
  const unfiltered = filterPlaces(results, {});
  expect(unfiltered.active).toBe(false);
  expect(unfiltered.noMatches).toBe(false);
  expect(unfiltered.visible.map((r) => r.id)).toEqual([
    "zero",
    "unknown-cat",
    "missing-dist",
    "both-unknown",
  ]);
  expect(unfiltered.withDistance).toBe(2);
  expect(unfiltered.missingDistance).toBe(2);

  const byCat = filterPlaces(results, { category: "Bakery" });
  expect(byCat.active).toBe(true);
  expect(byCat.visible.map((r) => r.id)).toEqual(["zero", "missing-dist"]);

  const byRadius = filterPlaces(results, { radiusKm: 1 });
  expect(byRadius.active).toBe(true);
  expect(byRadius.visible.map((r) => r.id)).toEqual(["zero", "unknown-cat"]);
  expect(byRadius.missingDistanceExcluded).toBe(2);
});

test("boundary distance is inclusive and preserves zero meters", () => {
  const results = [
    place("origin", { category: "cafe", distanceM: 0 }),
    place("exact-1km", { category: "cafe", distanceM: 1000 }),
    place("over-1km", { category: "cafe", distanceM: 1001 }),
    place("exact-5km", { category: "cafe", distanceM: 5000 }),
    place("over-5km", { category: "cafe", distanceM: 5001 }),
    place("missing", { category: "cafe" }),
  ];
  const within1 = filterPlaces(results, { radiusKm: 1 });
  expect(within1.visible.map((r) => r.id)).toEqual(["origin", "exact-1km"]);
  expect(within1.missingDistanceExcluded).toBe(1);

  const within5 = filterPlaces(results, { radiusKm: 5 });
  expect(within5.visible.map((r) => r.id)).toEqual([
    "origin",
    "exact-1km",
    "over-1km",
    "exact-5km",
  ]);
});

test("combined filters, no matches, and input immutability", () => {
  const results = [
    place("a", { category: "Bakery", distanceM: 400 }),
    place("b", { category: "bakery", distanceM: 1500 }),
    place("c", { category: "cafe", distanceM: 300 }),
    place("d", { category: "bakery" }),
  ];
  const snapshot = structuredClone(results);

  const combined = filterPlaces(results, { category: "bakery", radiusKm: 1 });
  expect(combined.visible.map((r) => r.id)).toEqual(["a"]);
  expect(combined.missingDistanceExcluded).toBe(1);
  expect(combined.noMatches).toBe(false);

  const none = filterPlaces(results, { category: "pharmacy", radiusKm: 1 });
  expect(none.visible).toEqual([]);
  expect(none.noMatches).toBe(true);
  expect(none.missingDistanceExcluded).toBe(0);

  expect(results).toEqual(snapshot);
});

test("composes with groupOpenAt before grouping", () => {
  const results = [
    place("bakery-open", {
      category: "bakery",
      distanceM: 500,
      openingHours: "Mo-Fr 08:00-20:00",
    }),
    place("bakery-closed", {
      category: "bakery",
      distanceM: 600,
      openingHours: "Mo-Fr 08:00-12:00",
    }),
    place("bakery-far-open", {
      category: "bakery",
      distanceM: 4000,
      openingHours: "Mo-Fr 08:00-20:00",
    }),
    place("cafe-open", {
      category: "cafe",
      distanceM: 200,
      openingHours: "Mo-Fr 08:00-20:00",
    }),
  ];
  const filtered = filterPlaces(results, { category: "bakery", radiusKm: 1 });
  const at = parseOpenAt("2026-11-16T15:00")!;
  const groups = groupOpenAt(filtered.visible, at);
  expect(groups.open.map((r) => r.id)).toEqual(["bakery-open"]);
  expect(groups.unknown).toEqual([]);
  expect(groups.closed).toBe(1);
});
