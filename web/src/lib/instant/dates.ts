import type { InstantAnswer, InstantContext } from "./index";

/**
 * Date arithmetic, English phrasing only. All arithmetic is on calendar days
 * in ctx.timeZone (civil dates, never milliseconds), so daylight-saving
 * changes can never shift an answer by a day.
 */

export type Civil = { y: number; m: number; d: number };

export const WEEKDAYS = [
  "Sunday",
  "Monday",
  "Tuesday",
  "Wednesday",
  "Thursday",
  "Friday",
  "Saturday",
];
export const MONTHS = [
  "January",
  "February",
  "March",
  "April",
  "May",
  "June",
  "July",
  "August",
  "September",
  "October",
  "November",
  "December",
];

const DAY = 86_400_000;
const formatters = new Map<string, Intl.DateTimeFormat>();

/** Wall-clock fields of an instant in a time zone. */
export function zonedParts(t: number, timeZone: string) {
  let f = formatters.get(timeZone);
  if (!f) {
    f = new Intl.DateTimeFormat("en-US", {
      timeZone,
      hourCycle: "h23",
      year: "numeric",
      month: "numeric",
      day: "numeric",
      hour: "numeric",
      minute: "numeric",
      second: "numeric",
    });
    formatters.set(timeZone, f);
  }
  const p: Record<string, number> = {};
  for (const { type, value } of f.formatToParts(t)) p[type] = Number(value);
  return { y: p.year, m: p.month, d: p.day, h: p.hour % 24, min: p.minute, s: p.second };
}

/** Minutes east of UTC at instant t. */
export function offsetMinutes(t: number, timeZone: string): number {
  const p = zonedParts(t, timeZone);
  const wall = Date.UTC(p.y, p.m - 1, p.d, p.h, p.min, p.s);
  return Math.round((wall - Math.floor(t / 1000) * 1000) / 60_000);
}

/** The instant at which the wall clock in timeZone shows the given time. */
export function zonedTime(c: Civil, h: number, min: number, timeZone: string): number {
  const wall = Date.UTC(c.y, c.m - 1, c.d, h, min);
  const first = wall - offsetMinutes(wall, timeZone) * 60_000;
  return wall - offsetMinutes(first, timeZone) * 60_000;
}

export function today(ctx: InstantContext): Civil {
  const { y, m, d } = zonedParts(ctx.now.getTime(), ctx.timeZone);
  return { y, m, d };
}

/** Date.UTC maps years 0–99 to 1900–1999; setUTCFullYear does not. */
function utc(y: number, m: number, d: number): number {
  const t = new Date(0);
  t.setUTCFullYear(y, m - 1, d);
  return t.getTime();
}
const dayNumber = (c: Civil) => utc(c.y, c.m, c.d) / DAY;
function fromDayNumber(n: number): Civil {
  const d = new Date(n * DAY);
  return { y: d.getUTCFullYear(), m: d.getUTCMonth() + 1, d: d.getUTCDate() };
}
export const daysBetween = (a: Civil, b: Civil) => dayNumber(b) - dayNumber(a);
const addDays = (c: Civil, n: number) => fromDayNumber(dayNumber(c) + n);
const weekday = (c: Civil) => new Date(dayNumber(c) * DAY).getUTCDay();
const daysInMonth = (y: number, m: number) => new Date(utc(y, m + 1, 0)).getUTCDate();
const valid = (c: Civil) =>
  c.y >= 1 && c.y <= 9999 && c.m >= 1 && c.m <= 12 && c.d >= 1 && c.d <= daysInMonth(c.y, c.m);

/** Month arithmetic clamps to the end of the month: 31 January + 1 month = 28/29 February. */
function addMonths(c: Civil, n: number): Civil {
  const total = c.y * 12 + (c.m - 1) + n;
  const y = Math.floor(total / 12);
  const m = (total % 12) + 1;
  return { y, m, d: Math.min(c.d, daysInMonth(y, m)) };
}

export const formatDate = (c: Civil) => `${WEEKDAYS[weekday(c)]} ${c.d} ${MONTHS[c.m - 1]} ${c.y}`;
const iso = (c: Civil) =>
  `${String(c.y).padStart(4, "0")}-${String(c.m).padStart(2, "0")}-${String(c.d).padStart(2, "0")}`;
const pad = (n: number) => String(n).padStart(2, "0");

export function formatOffset(minutes: number): string {
  if (minutes === 0) return "UTC";
  const abs = Math.abs(minutes);
  return `UTC${minutes < 0 ? "−" : "+"}${Math.floor(abs / 60)}${abs % 60 ? `:${pad(abs % 60)}` : ""}`;
}

const MONTH_NAMES = new Map<string, number>();
MONTHS.forEach((name, i) => {
  MONTH_NAMES.set(name.toLowerCase(), i + 1);
  MONTH_NAMES.set(name.slice(0, 3).toLowerCase(), i + 1);
});
MONTH_NAMES.set("sept", 9);
const MONTH = `(${[...MONTH_NAMES.keys()].join("|")})\\.?`;
const ORD = String.raw`(\d{1,2})(?:st|nd|rd|th)?`;
const YEAR = String.raw`(?:,?\s+(\d{4}))?`;
const DAY_MONTH = new RegExp(`^${ORD}\\s+(?:of\\s+)?${MONTH}${YEAR}$`);
const MONTH_DAY = new RegExp(`^${MONTH}\\s+${ORD}${YEAR}$`);
const HOLIDAY =
  /^(christmas(?: day)?|xmas|new year'?s eve|new year'?s(?: day)?|new year)(?:\s+(\d{4}))?$/;

type Mode = "next" | "last";

/**
 * Parses a date. Numeric dates are day first (the owner is in Europe), unless
 * that is impossible ("12/25/2026"). A date without a year is its next
 * occurrence (today included), or its most recent one in "last" mode.
 */
export function parseDate(raw: string, ctx: InstantContext, mode: Mode = "next"): Civil | null {
  const s = raw.trim().toLowerCase().replace(/[’‘]/g, "'").replace(/\s+/g, " ");
  const now = today(ctx);
  if (s === "today" || s === "now") return now;
  if (s === "tomorrow") return addDays(now, 1);
  if (s === "yesterday") return addDays(now, -1);

  let c: Civil;
  let explicit = true;
  let m: RegExpExecArray | null;
  const named = (month: string, day: string, year: string | undefined) => {
    explicit = year !== undefined;
    return { y: year ? +year : now.y, m: MONTH_NAMES.get(month)!, d: +day };
  };
  if ((m = /^(\d{4})-(\d{1,2})-(\d{1,2})$/.exec(s))) {
    c = { y: +m[1], m: +m[2], d: +m[3] };
  } else if ((m = /^(\d{1,2})[/.](\d{1,2})[/.](\d{4})$/.exec(s))) {
    const [a, b] = [+m[1], +m[2]];
    c = b > 12 && a <= 12 ? { y: +m[3], m: a, d: b } : { y: +m[3], m: b, d: a };
  } else if ((m = DAY_MONTH.exec(s))) {
    c = named(m[2], m[1], m[3]);
  } else if ((m = MONTH_DAY.exec(s))) {
    c = named(m[1], m[2], m[3]);
  } else if ((m = HOLIDAY.exec(s))) {
    const christmas = m[1].startsWith("christmas") || m[1] === "xmas";
    const eve = m[1].includes("eve");
    c = named(christmas || eve ? "dec" : "jan", christmas ? "25" : eve ? "31" : "1", m[2]);
  } else {
    return null;
  }
  if (explicit) return valid(c) ? c : null;
  // Year-less: step to the next (or previous) year where the date exists and
  // is on the right side of today. Eight steps cover 29 February.
  const step = mode === "next" ? 1 : -1;
  for (let i = 0; i <= 8; i++) {
    const cand = { ...c, y: now.y + step * i };
    if (!valid(cand)) continue;
    const diff = daysBetween(now, cand);
    if (mode === "next" ? diff >= 0 : diff <= 0) return cand;
  }
  return null;
}

const UNIT_RE = "(day|week|month|year)s?";
type Span = "day" | "week" | "month" | "year";

function shift(c: Civil, n: number, unit: Span): Civil {
  switch (unit) {
    case "day":
      return addDays(c, n);
    case "week":
      return addDays(c, 7 * n);
    case "month":
      return addMonths(c, n);
    case "year":
      return addMonths(c, 12 * n);
  }
}

/** ISO 8601 week: weeks start on Monday; week 1 holds the year's first Thursday. */
export function isoWeek(c: Civil): { year: number; week: number; monday: Civil } {
  const wd = weekday(c) || 7;
  const thursday = addDays(c, 4 - wd);
  const jan1 = { y: thursday.y, m: 1, d: 1 };
  return {
    year: thursday.y,
    week: Math.floor(daysBetween(jan1, thursday) / 7) + 1,
    monday: addDays(c, 1 - wd),
  };
}

const plural = (n: number, word: string) =>
  `${n.toLocaleString("en-GB")} ${word}${Math.abs(n) === 1 ? "" : "s"}`;

/** n counts in the asked direction; a date on the other side of today says so. */
function countAnswer(input: string, n: number, target: Civil, since: boolean): InstantAnswer {
  const other = since ? `in ${plural(-n, "day")}` : `${plural(-n, "day")} ago`;
  return {
    kind: "date",
    input,
    result: n < 0 ? other : plural(n, "day"),
    detail: formatDate(target),
    copy: String(n),
  };
}

const dateAnswer = (input: string, c: Civil): InstantAnswer => ({
  kind: "date",
  input,
  result: formatDate(c),
  copy: iso(c),
});

export function dates(q: string, ctx: InstantContext): InstantAnswer | null {
  const s = q.toLowerCase().replace(/\?$/, "").trim();
  let m: RegExpExecArray | null;

  // Plural only: "day before yesterday" is a date, not a count.
  if ((m = /^(?:how many )?days (?:until|till|til|to|before) (.+)$/.exec(s))) {
    const target = parseDate(m[1], ctx, "next");
    if (!target) return null;
    return countAnswer(
      `days until ${formatDate(target)}`,
      daysBetween(today(ctx), target),
      target,
      false,
    );
  }
  if ((m = /^(?:how many )?days since (.+)$/.exec(s))) {
    const target = parseDate(m[1], ctx, "last");
    if (!target) return null;
    const n = daysBetween(target, today(ctx));
    return countAnswer(`days since ${formatDate(target)}`, n, target, true);
  }
  if ((m = /^(?:how many )?days? (?:between|from) (.+?) (?:and|to|until) (.+)$/.exec(s))) {
    const a = parseDate(m[1], ctx);
    const b = parseDate(m[2], ctx);
    if (!a || !b) return null;
    const n = Math.abs(daysBetween(a, b));
    return {
      kind: "date",
      input: `days between ${formatDate(a)} and ${formatDate(b)}`,
      result: plural(n, "day"),
      copy: String(n),
    };
  }
  if ((m = new RegExp(`^(\\d{1,5}) ${UNIT_RE} (from|after|before) (.+)$`).exec(s))) {
    const base = parseDate(m[4], ctx);
    if (!base) return null;
    const n = +m[1] * (m[3] === "before" ? -1 : 1);
    const out = shift(base, n, m[2] as Span);
    if (!valid(out)) return null;
    return dateAnswer(`${plural(+m[1], m[2])} ${m[3]} ${formatDate(base)}`, out);
  }
  if ((m = new RegExp(`^(.*\\S)\\s*([+-])\\s*(\\d{1,5})\\s*${UNIT_RE}$`).exec(s))) {
    const base = parseDate(m[1], ctx);
    if (!base) return null;
    const out = shift(base, +m[3] * (m[2] === "-" ? -1 : 1), m[4] as Span);
    if (!valid(out)) return null;
    return dateAnswer(`${formatDate(base)} ${m[2]} ${plural(+m[3], m[4])}`, out);
  }
  if (
    (m =
      /^(?:what (?:is the )?|current |iso )?week(?: number| no\.?| #)(?: (?:of|for|on) | )?(.*)$/.exec(
        s,
      )) ||
    (m = /^what week is it$/.exec(s))
  ) {
    const c = m[1] ? parseDate(m[1], ctx) : today(ctx);
    if (!c) return null;
    const w = isoWeek(c);
    const sunday = addDays(w.monday, 6);
    return {
      kind: "date",
      input: `week number of ${formatDate(c)}`,
      result: `Week ${w.week}`,
      detail: `${w.year} · Monday ${w.monday.d} ${MONTHS[w.monday.m - 1]} to Sunday ${sunday.d} ${MONTHS[sunday.m - 1]}`,
      copy: String(w.week),
    };
  }
  if (
    (m =
      /^(?:what day (?:is|was|will be|of the week is) |which day is |day of (?:the )?week(?: for| of)? )(.+)$/.exec(
        s,
      ))
  ) {
    const c = parseDate(m[1], ctx);
    if (!c) return null;
    return {
      kind: "date",
      input: `day of the week for ${c.d} ${MONTHS[c.m - 1]} ${c.y}`,
      result: WEEKDAYS[weekday(c)],
      detail: formatDate(c),
      copy: WEEKDAYS[weekday(c)],
    };
  }
  if (
    /^(?:current )?(?:unix (?:time|timestamp|epoch)|epoch(?: time)?|current timestamp)(?: now)?$/.test(
      s,
    )
  ) {
    const secs = Math.floor(ctx.now.getTime() / 1000);
    return {
      kind: "date",
      input: "current Unix time",
      result: String(secs),
      detail: formatDateTime(ctx.now.getTime(), ctx.timeZone),
      copy: String(secs),
    };
  }
  if ((m = /^(?:unix(?: time| timestamp)?|timestamp|epoch) (-?\d{1,13})$/.exec(s))) {
    const n = Number(m[1]);
    // Thirteen digits are milliseconds (JavaScript's Date.now()).
    const ms = m[1].replace("-", "").length > 11 ? n : n * 1000;
    if (!Number.isFinite(new Date(ms).getTime())) return null;
    return {
      kind: "date",
      input: `Unix time ${m[1]}`,
      result: formatDateTime(ms, ctx.timeZone),
      copy: new Date(ms).toISOString(),
    };
  }
  return null;
}

/** "Sunday 17 November 2024, 00:33 · UTC+1" in the given zone. */
export function formatDateTime(t: number, timeZone: string): string {
  const p = zonedParts(t, timeZone);
  return `${formatDate(p)}, ${pad(p.h)}:${pad(p.min)} · ${formatOffset(offsetMinutes(t, timeZone))}`;
}
