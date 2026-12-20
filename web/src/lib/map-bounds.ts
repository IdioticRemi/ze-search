import type { MapBounds } from "../gen/api";

const BOUNDS_PRECISION = 1e5;
// Guards exact 5-decimal values whose IEEE-754 product is 1 ULP off an integer
// (e.g. 0.00015*1e5, -73.99997*1e5) so snapping is strictly idempotent.
const BOUNDS_GRID_EPS = 1e-9;
const DECIMAL_RE = /^-?\d+(?:\.\d+)?$/;

export type BoundsResult =
  | { ok: true; bounds: MapBounds }
  | { ok: false; reason: "invalid" | "dateline" | "degenerate" };

function cleanZero(v: number): number {
  return v === 0 ? 0 : v;
}

/**
 * Formats bounds canonically as "west,south,east,north" (RFC 7946 GeoJSON bbox
 * / Leaflet toBBoxString order), matching the server contract.
 */
export function formatMapBounds(b: MapBounds): string {
  return [b.west, b.south, b.east, b.north].map((v) => String(cleanZero(v))).join(",");
}

/**
 * Strictly parses a "west,south,east,north" bbox string from a URL or API.
 * Mirrors internal/provider/bounds.go: rejects malformed strings, non-finite
 * numbers, out-of-range coordinates, degenerate boxes, and dateline crossing.
 */
export function parseMapBounds(raw: string | undefined | null): MapBounds | null {
  if (!raw) return null;
  const parts = raw.split(",");
  if (parts.length !== 4) return null;
  const vals: number[] = [];
  for (const part of parts) {
    if (!DECIMAL_RE.test(part)) return null;
    const v = Number(part);
    if (!Number.isFinite(v)) return null;
    vals.push(v);
  }
  const [west, south, east, north] = vals;
  if (west < -180 || west > 180 || east < -180 || east > 180) return null;
  if (south < -90 || south > 90 || north < -90 || north > 90) return null;
  if (west >= east || south >= north) return null;
  const norm: MapBounds = {
    west: cleanZero(Math.floor(west * BOUNDS_PRECISION + BOUNDS_GRID_EPS) / BOUNDS_PRECISION),
    south: cleanZero(Math.floor(south * BOUNDS_PRECISION + BOUNDS_GRID_EPS) / BOUNDS_PRECISION),
    east: cleanZero(Math.ceil(east * BOUNDS_PRECISION - BOUNDS_GRID_EPS) / BOUNDS_PRECISION),
    north: cleanZero(Math.ceil(north * BOUNDS_PRECISION - BOUNDS_GRID_EPS) / BOUNDS_PRECISION),
  };
  if (norm.west < -180 || norm.east > 180 || norm.south < -90 || norm.north > 90) return null;
  if (norm.west >= norm.east || norm.south >= norm.north) return null;
  return norm;
}

/**
 * Normalizes raw viewport bounds reported by Leaflet.
 * Shifts world-wrapped longitude pairs (e.g. 365..375 -> 5..15) when the span
 * fits within one world without crossing the antimeridian; rejects boxes that
 * span the globe or cross +/-180 deg.
 */
export function normalizeViewportBounds(raw: MapBounds): BoundsResult {
  if (
    !Number.isFinite(raw.west) ||
    !Number.isFinite(raw.south) ||
    !Number.isFinite(raw.east) ||
    !Number.isFinite(raw.north)
  ) {
    return { ok: false, reason: "invalid" };
  }
  const span = raw.east - raw.west;
  if (span < 0) return { ok: false, reason: "dateline" };
  if (span === 0) return { ok: false, reason: "degenerate" };
  if (span >= 360) return { ok: false, reason: "dateline" };

  let west = raw.west;
  let east = raw.east;
  // Wrap the pair together so west lands in [-180, 180).
  const shift = Math.floor((west + 180) / 360) * 360;
  west -= shift;
  east -= shift;
  if (east > 180) {
    return { ok: false, reason: "dateline" };
  }
  // Mercator projections can report latitudes slightly past +/-90 at low zoom.
  const south = Math.max(-90, Math.min(90, raw.south));
  const north = Math.max(-90, Math.min(90, raw.north));
  if (south >= north || west >= east) {
    return { ok: false, reason: "degenerate" };
  }
  const norm: MapBounds = {
    west: cleanZero(Math.floor(west * BOUNDS_PRECISION + BOUNDS_GRID_EPS) / BOUNDS_PRECISION),
    south: cleanZero(Math.floor(south * BOUNDS_PRECISION + BOUNDS_GRID_EPS) / BOUNDS_PRECISION),
    east: cleanZero(Math.ceil(east * BOUNDS_PRECISION - BOUNDS_GRID_EPS) / BOUNDS_PRECISION),
    north: cleanZero(Math.ceil(north * BOUNDS_PRECISION - BOUNDS_GRID_EPS) / BOUNDS_PRECISION),
  };
  if (norm.west < -180 || norm.east > 180 || norm.south < -90 || norm.north > 90) {
    return { ok: false, reason: "invalid" };
  }
  if (norm.west >= norm.east || norm.south >= norm.north) {
    return { ok: false, reason: "degenerate" };
  }
  return { ok: true, bounds: norm };
}

/**
 * Returns true when two bounding boxes match closely enough that re-fitting the
 * viewport would only cause an unnecessary jump after clicking "Search this area".
 */
export function boundsRoughlyEqual(a: MapBounds, b: MapBounds): boolean {
  const lonTol = Math.max(1e-4, Math.min(a.east - a.west, b.east - b.west) * 0.03);
  const latTol = Math.max(1e-4, Math.min(a.north - a.south, b.north - b.south) * 0.03);
  return (
    Math.abs(a.west - b.west) <= lonTol &&
    Math.abs(a.east - b.east) <= lonTol &&
    Math.abs(a.south - b.south) <= latTol &&
    Math.abs(a.north - b.north) <= latTol
  );
}
