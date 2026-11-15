import type { Result } from "../gen/api";

/** An image result and the cursor of the page it came from (for deep links). */
export type ImageItem = { result: Result; cursor: string };

/** Flattens pages in order, dropping images already seen on earlier pages. */
export function flattenImages(
  pages: { results: Result[] }[],
  cursors: readonly unknown[],
): ImageItem[] {
  const seen = new Set<string>();
  const out: ImageItem[] = [];
  pages.forEach((p, i) => {
    const cursor = typeof cursors[i] === "string" ? cursors[i] : "";
    for (const r of p.results) {
      if (!r.image || seen.has(r.id)) continue;
      seen.add(r.id);
      out.push({ result: r, cursor });
    }
  });
  return out;
}

/**
 * Tile width/height ratio from the original's size, clamped so panoramas and
 * tall strips don't dominate a row. Unknown sizes render square (cropped).
 */
export function tileRatio(r: Result): number {
  const w = r.image?.width ?? 0;
  const h = r.image?.height ?? 0;
  if (!w || !h) return 1;
  return Math.min(2.5, Math.max(0.5, w / h));
}
