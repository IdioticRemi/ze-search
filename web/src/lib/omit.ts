import type { Result } from "../gen/api";
import type { SearchParams } from "./api";
import type { SearchLanguage } from "./languages";

export const MAX_OMIT_DOMAINS = 8;
const MAX_OMIT_RAW_LEN = 2048;
const MAX_QUERY_BYTES = 512;

// Matches internal/favicon.NormalizeHost: lowercase DNS names with >=1 dot and no port.
const HOST_RE = /^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,62}$/;
const INVALID_HOST_CHARS = /[\s:/?#@\\%]/;

/**
 * Validates and normalizes a single canonical omit hostname using the same
 * rules as the server (IDNA to ASCII, strip single trailing dot, preserve any
 * remaining labels just like canonicalHost / HostPolicy).
 */
export function normalizeOmitHost(raw: string): string {
  if (!raw || raw !== raw.trim() || INVALID_HOST_CHARS.test(raw) || raw.endsWith("..")) return "";
  let host: string;
  try {
    host = new URL(`https://${raw}`).hostname.toLowerCase();
  } catch {
    return "";
  }
  host = host.replace(/\.$/, "");
  if (host.length > 253 || !HOST_RE.test(host)) return "";
  return host;
}

/**
 * Parses a comma-separated `omit` URL parameter into its canonical sorted,
 * deduplicated representation, or undefined if malformed or over the cap.
 */
export function parseOmitParam(raw: unknown): string | undefined {
  if (typeof raw !== "string" || !raw || raw.length > MAX_OMIT_RAW_LEN) return undefined;
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(",")) {
    const host = normalizeOmitHost(part);
    if (!host) return undefined;
    if (seen.has(host)) continue;
    if (out.length >= MAX_OMIT_DOMAINS) return undefined;
    seen.add(host);
    out.push(host);
  }
  out.sort();
  return out.length ? out.join(",") : undefined;
}

export function splitOmitParam(omit?: string): string[] {
  return omit ? omit.split(",").filter(Boolean) : [];
}

export function removeOmitHost(omit: string | undefined, host: string): string | undefined {
  const rest = splitOmitParam(omit).filter((h) => h !== host);
  return rest.length ? rest.join(",") : undefined;
}

const utf8Encoder = new TextEncoder();

/**
 * Normalizes a displayed result title for "Find other coverage": collapses
 * whitespace, trims, preserves punctuation/accents/numbers, and bounds to the
 * 512-byte query limit without splitting multi-byte characters or surrogate pairs.
 */
export function normalizeCoverageQuery(title: string): string {
  const collapsed = title.replace(/\s+/g, " ").trim();
  if (!collapsed) return "";
  if (utf8Encoder.encode(collapsed).length <= MAX_QUERY_BYTES) return collapsed;
  let out = "";
  let bytes = 0;
  for (const ch of collapsed) {
    const n = utf8Encoder.encode(ch).length;
    if (bytes + n > MAX_QUERY_BYTES) break;
    out += ch;
    bytes += n;
  }
  return out.trim();
}

/**
 * Builds the News search parameters for "Find other coverage" on an ordinary
 * Web or News result, or null when the row is ineligible.
 */
export function coverageSearchParams({
  result,
  time,
  lang,
}: {
  result: Pick<Result, "kind" | "title" | "host">;
  time?: string;
  lang?: SearchLanguage;
}): SearchParams | null {
  if (result.kind === "place" || result.kind === "video" || result.kind === "image") return null;
  const q = normalizeCoverageQuery(result.title);
  if (!q) return null;
  const omit = normalizeOmitHost(result.host);
  if (!omit) return null;
  return {
    q,
    type: "news",
    omit,
    ...(time ? { time } : {}),
    ...(lang ? { lang } : {}),
  };
}
