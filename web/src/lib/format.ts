const rtf = new Intl.RelativeTimeFormat(undefined, { numeric: "auto", style: "short" });
const dtf = new Intl.DateTimeFormat(undefined, { year: "numeric", month: "short", day: "numeric" });

/** "3 days ago" for recent dates, otherwise "Mar 4, 2021". */
export function formatPublished(iso: string, now = Date.now()): string {
  const t = Date.parse(iso);
  if (Number.isNaN(t)) return "";
  if (Math.abs(t - now) < 60_000) return "just now";
  const delta = t - now;
  if (Math.abs(delta) < 3_600_000) return rtf.format(Math.round(delta / 60_000), "minute");
  if (Math.abs(delta) < 86_400_000) return rtf.format(Math.round(delta / 3_600_000), "hour");
  const days = Math.round(delta / 86_400_000);
  if (days > -30) return rtf.format(days, "day");
  return dtf.format(t);
}

/** Splits text into plain and highlighted segments for the query's terms. */
export function highlight(text: string, query: string): { text: string; hit: boolean }[] {
  const terms = [
    ...new Set(
      query
        .toLowerCase()
        .split(/\s+/)
        .map((t) => t.replace(/^[!"'(]+|[)"'.,;:?]+$/g, ""))
        .filter((t) => t.length >= 2),
    ),
  ];
  if (terms.length === 0) return [{ text, hit: false }];
  const re = new RegExp(
    `(${terms.map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("|")})`,
    "gi",
  );
  return text
    .split(re)
    .filter(Boolean)
    .map((part) => ({ text: part, hit: terms.includes(part.toLowerCase()) }));
}

export const hasBang = (q: string) => /(^|\s)![^\s!]+/.test(q.trim());
