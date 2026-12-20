import { expect, test } from "vite-plus/test";
import {
  boundsRoughlyEqual,
  formatMapBounds,
  normalizeViewportBounds,
  parseMapBounds,
} from "./map-bounds";

test("parseMapBounds validates ranges, degeneracy, and dateline crossing", () => {
  expect(parseMapBounds("3.711234,51.041234,3.751234,51.061234")).toEqual({
    west: 3.71123,
    south: 51.04123,
    east: 3.75124,
    north: 51.06124,
  });
  expect(formatMapBounds({ west: -0, south: 51, east: 3.75, north: 51.1 })).toBe("0,51,3.75,51.1");

  // IEEE-754 edge cases must stay idempotent across repeated passes.
  for (const raw of [
    "0.00014,51.04,0.00028,51.06",
    "0.00015,51.04,0.00029,51.06",
    "-73.99997,40.7,-73.95,40.75",
    "-80.65032,28.5,-80.6,28.6",
  ]) {
    const first = parseMapBounds(raw);
    expect(first, raw).not.toBeNull();
    const formatted = formatMapBounds(first!);
    expect(formatted, raw).toBe(raw);
    expect(parseMapBounds(formatted), raw).toEqual(first);
  }

  for (const bad of [
    "",
    "1,2,3",
    "1,2,3,4,5",
    "1e1,2,3,4",
    "NaN,0,1,1",
    "-181,0,0,1",
    "0,0,181,1",
    "0,-91,1,0",
    "0,0,1,91",
    "5,0,5,1",
    "0,5,1,5",
    "0,10,1,5",
    "170,10,-170,20",
  ]) {
    expect(parseMapBounds(bad), bad).toBeNull();
  }
});

test("normalizeViewportBounds wraps whole-world copies and rejects antimeridian crossings", () => {
  expect(normalizeViewportBounds({ west: 365, south: 51, east: 366, north: 52 })).toEqual({
    ok: true,
    bounds: { west: 5, south: 51, east: 6, north: 52 },
  });
  expect(normalizeViewportBounds({ west: 170, south: 10, east: 190, north: 20 })).toEqual({
    ok: false,
    reason: "dateline",
  });
  expect(normalizeViewportBounds({ west: -190, south: 10, east: 190, north: 20 })).toEqual({
    ok: false,
    reason: "dateline",
  });
  expect(normalizeViewportBounds({ west: 3, south: 51, east: 3, north: 52 })).toEqual({
    ok: false,
    reason: "degenerate",
  });
  expect(normalizeViewportBounds({ west: 3, south: -95, east: 4, north: 95 })).toEqual({
    ok: true,
    bounds: { west: 3, south: -90, east: 4, north: 90 },
  });
});

test("boundsRoughlyEqual tolerates rounding jitter but catches meaningful moves", () => {
  const a = { west: 3.71, south: 51.04, east: 3.75, north: 51.06 };
  expect(
    boundsRoughlyEqual(a, { west: 3.7105, south: 51.0402, east: 3.7505, north: 51.0602 }),
  ).toBe(true);
  expect(boundsRoughlyEqual(a, { west: 3.74, south: 51.04, east: 3.78, north: 51.06 })).toBe(false);
});
