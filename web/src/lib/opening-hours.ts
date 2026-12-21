import type { Result } from "../gen/api";

type Range = readonly [number, number];
type Week = Range[][];
const DAYS = ["Su", "Mo", "Tu", "We", "Th", "Fr", "Sa"];
export const DAY_LABELS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

type DetailedRange = { from: number; to: number; spill: boolean; rule: number };
type DetailedWeek = DetailedRange[][];

/** Deliberately strict: a partial parse would make a false open/closed claim. */
function parseOpeningHoursDetailed(raw: string): DetailedWeek | null {
  const week: DetailedWeek = Array.from({ length: 7 }, () => []);
  if (raw === "24/7") return week.map(() => [{ from: 0, to: 1440, spill: false, rule: 0 }]);
  let understood = false;
  let ruleIndex = 0;
  for (const rule of raw.split(";")) {
    ruleIndex++;
    const text = rule.trim();
    if (/^PH (off|closed)$/.test(text)) continue;
    if (text === "24/7") {
      for (let day = 0; day < 7; day++) {
        week[day] = [{ from: 0, to: 1440, spill: false, rule: ruleIndex }];
      }
      understood = true;
      continue;
    }
    const match = /^(?:([A-Za-z,-]+)\s+)?(.+)$/.exec(text);
    if (!match) return null;
    if (
      match[1] &&
      !/^(?:Mo|Tu|We|Th|Fr|Sa|Su)(?:-(?:Mo|Tu|We|Th|Fr|Sa|Su))?(?:,(?:Mo|Tu|We|Th|Fr|Sa|Su)(?:-(?:Mo|Tu|We|Th|Fr|Sa|Su))?)*$/.test(
        match[1],
      )
    )
      return null;
    const days: number[] = [];
    if (!match[1]) days.push(0, 1, 2, 3, 4, 5, 6);
    else
      for (const part of match[1].split(",")) {
        const [start, end = start] = part.split("-").map((d) => DAYS.indexOf(d));
        for (let day = start; ; day = (day + 1) % 7) {
          days.push(day);
          if (day === end) break;
        }
      }
    const ranges: Range[] = [];
    if (!/^(off|closed)$/.test(match[2]))
      for (const part of match[2].split(",")) {
        const times = /^(\d{2}):(\d{2})-(\d{2}):(\d{2})$/.exec(part.trim());
        if (!times) return null;
        const [, h1, m1, h2, m2] = times.map(Number);
        if (h1 > 23 || h2 > 24 || m1 > 59 || m2 > 59 || (h2 === 24 && m2 !== 0)) return null;
        const from = h1 * 60 + m1;
        let to = h2 * 60 + m2;
        if (to === from) return null;
        if (to < from) to += 1440;
        ranges.push([from, to]);
      }
    // Split at midnight so a later rule naming tomorrow can replace the spill.
    for (const day of days) {
      week[day] = ranges.map(([a, b]) => ({
        from: a,
        to: Math.min(b, 1440),
        spill: false,
        rule: ruleIndex,
      }));
    }
    for (const day of days) {
      for (const [, end] of ranges) {
        if (end > 1440) {
          week[(day + 1) % 7].push({ from: 0, to: end - 1440, spill: true, rule: ruleIndex });
        }
      }
    }
    understood = true;
  }
  return understood ? week : null;
}

/** Deliberately strict: a partial parse would make a false open/closed claim. */
export function parseOpeningHours(raw: string): Week | null {
  const week = parseOpeningHoursDetailed(raw);
  return week ? week.map((day) => day.map((r) => [r.from, r.to] as Range)) : null;
}

export const clock = (minutes: number) =>
  `${String(Math.floor(minutes / 60) % 24).padStart(2, "0")}:${String(minutes % 60).padStart(2, "0")}`;

/** A wall-clock date and time at the venue, deliberately without a time zone. */
export type OpenAt = { year: number; month: number; day: number; weekday: number; minute: number };

const MONTH_DAYS = [31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31];

/** Parses `YYYY-MM-DDTHH:mm`; anything else, or a date that doesn't exist, is null. */
export function parseOpenAt(value: string | undefined): OpenAt | null {
  const match = value ? /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})$/.exec(value) : null;
  if (!match) return null;
  const [year, month, day, hour, minute] = match.slice(1).map(Number);
  const leap = year % 4 === 0 && (year % 100 !== 0 || year % 400 === 0);
  const days = month === 2 && leap ? 29 : MONTH_DAYS[month - 1];
  if (year < 1 || !days || day < 1 || day > days || hour > 23 || minute > 59) return null;
  // Sakamoto's method: no Date, so the device time zone can never shift the weekday.
  const y = month < 3 ? year - 1 : year;
  const weekday =
    (y +
      Math.floor(y / 4) -
      Math.floor(y / 100) +
      Math.floor(y / 400) +
      [0, 3, 2, 5, 0, 3, 5, 1, 4, 6, 2, 4][month - 1] +
      day) %
    7;
  return { year, month, day, weekday, minute: hour * 60 + minute };
}

function merged(ranges: Range[]): Range[] {
  const out: [number, number][] = [];
  for (const [a, b] of [...ranges].sort((x, y) => x[0] - y[0])) {
    const last = out.at(-1);
    if (last && a <= last[1]) last[1] = Math.max(last[1], b);
    else out.push([a, b]);
  }
  return out;
}

export type HoursAt = { status: "open" | "closed" | "unknown"; text?: string };

/**
 * Compares listed weekly hours with a wall-clock weekday and minute at the
 * venue. Public-holiday rules make the answer date-dependent, so they are
 * unknown rather than guessed.
 */
export function hoursAt(raw: string | undefined, at: OpenAt): HoursAt {
  const week = raw ? parseOpeningHours(raw) : null;
  if (!week || raw!.split(";").some((rule) => /^PH\b/.test(rule.trim())))
    return { status: "unknown" };
  const day = at.weekday;
  const ranges = merged(week[day]);
  const open = ranges.some(([a, b]) => a <= at.minute && at.minute < b);
  // A span ending at midnight continues into the next day's first span, but only
  // an end before the start reads as overnight ("18:00–02:00"); otherwise say 24:00.
  const spill = merged(week[(day + 1) % 7]).find(([a, b]) => a === 0 && b < 1440);
  const text = !ranges.length
    ? `${DAY_LABELS[day]} closed`
    : ranges.length === 1 && ranges[0][0] === 0 && ranges[0][1] === 1440
      ? `${DAY_LABELS[day]} open 24 hours`
      : `${DAY_LABELS[day]} ${ranges
          .map(
            ([a, b]) =>
              `${clock(a)}–${b < 1440 ? clock(b) : spill && spill[1] < a ? clock(spill[1]) : "24:00"}`,
          )
          .join(", ")}`;
  return { status: open ? "open" : "closed", text };
}

export type Hours = { text: string; status?: "Open" | "Closed" };

/** offsetMinutes is east of UTC; now and offset are explicit for deterministic tests. */
export function openingHours(
  raw: string,
  now: Date,
  offsetMinutes: number,
  lon: number,
): Hours | null {
  const week = parseOpeningHours(raw);
  if (!week) return null;
  const honest = Math.abs(offsetMinutes / 60 - lon / 15) <= 1.5;
  const local = new Date(now.getTime() + (honest ? offsetMinutes : lon * 4) * 60_000);
  const day = local.getUTCDay();
  const minute = local.getUTCHours() * 60 + local.getUTCMinutes();
  const today = [
    ...week[(day + 6) % 7]
      .filter(([, end]) => end > 1440)
      .map(([, end]) => [0, end - 1440] as Range),
    ...week[day],
  ].sort((a, b) => a[0] - b[0]);
  if (!honest)
    return {
      text: today.length
        ? `${DAY_LABELS[day]} ${today.map(([a, b]) => `${clock(a)}–${b === 1440 ? "24:00" : clock(b)}`).join(", ")}`
        : `${DAY_LABELS[day]} closed`,
    };
  if (raw === "24/7") return { text: "Open 24 hours", status: "Open" };
  const intervals: [number, number][] = [];
  for (let delta = -1; delta <= 7; delta++) {
    for (const [a, b] of week[(day + delta + 7) % 7])
      intervals.push([delta * 1440 + a, delta * 1440 + b]);
  }
  intervals.sort((a, b) => a[0] - b[0]);
  const merged: [number, number][] = [];
  for (const range of intervals) {
    const last = merged.at(-1);
    if (last && range[0] <= last[1]) last[1] = Math.max(last[1], range[1]);
    else merged.push([...range]);
  }
  const current = merged.find(([a, b]) => a <= minute && minute < b);
  if (current)
    return {
      text: current[1] >= 7 * 1440 ? "Open 24 hours" : `Open · closes ${clock(current[1])}`,
      status: "Open",
    };
  const next = merged.find(([a]) => a > minute && a < 7 * 1440);
  if (next) {
    const delta = Math.floor(next[0] / 1440);
    return {
      text: `Closed · opens ${delta === 0 ? "" : DAY_LABELS[(day + delta) % 7] + " "}${clock(next[0])}`,
      status: "Closed",
    };
  }
  return { text: "Closed today", status: "Closed" };
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

export function openAtLabel(at: OpenAt, thisYear: number) {
  const year = at.year === thisYear ? "" : ` ${at.year}`;
  return `${DAY_LABELS[at.weekday]} ${at.day} ${MONTHS[at.month - 1]}${year}, ${clock(at.minute)}`;
}

export type OpenAtGroups = { open: Result[]; unknown: Result[]; closed: number };

export type WeeklyHoursDay = {
  day: number;
  label: string;
  text: string;
  today: boolean;
};

export type WeeklyHours = {
  days: WeeklyHoursDay[];
  publicHolidayNote?: string;
};

const WEEK_ORDER = [1, 2, 3, 4, 5, 6, 0] as const;

function formatDetailedDayRanges(week: DetailedWeek, day: number): string {
  const prevDay = (day + 6) % 7;
  const nextDay = (day + 1) % 7;
  const all = merged(week[day].map((r) => [r.from, r.to] as Range));
  if (!all.length) return "Closed";
  if (all.length === 1 && all[0][0] === 0 && all[0][1] === 1440) return "Open 24 hours";
  const prevRules = new Set(
    week[prevDay].filter((r) => !r.spill && r.to === 1440).map((r) => r.rule),
  );
  const ownRules = new Set(week[day].filter((r) => !r.spill && r.to === 1440).map((r) => r.rule));
  const own = merged(week[day].filter((r) => !r.spill).map((r) => [r.from, r.to] as Range));
  // Only label a spill "(from Prev)" when its source rule still survives on prevDay;
  // likewise only join nextDay's spill onto today's own range from the same rule.
  const linkedSpills = merged(
    week[day].filter((r) => r.spill && prevRules.has(r.rule)).map((r) => [r.from, r.to] as Range),
  );
  const orphanSpills = merged(
    week[day].filter((r) => r.spill && !prevRules.has(r.rule)).map((r) => [r.from, r.to] as Range),
  );
  const nextSpills = merged(
    week[nextDay]
      .filter((r) => r.spill && ownRules.has(r.rule))
      .map((r) => [r.from, r.to] as Range),
  );
  const nextSpill = nextSpills.find(([a, b]) => a === 0 && b < 1440);
  const parts: string[] = [];
  for (const [a, b] of linkedSpills) {
    parts.push(`${clock(a)}–${clock(b)} (from ${DAY_LABELS[prevDay]})`);
  }
  for (const [a, b] of orphanSpills) {
    parts.push(`${clock(a)}–${clock(b)}`);
  }
  for (const [a, b] of own) {
    const end = b < 1440 ? clock(b) : nextSpill && nextSpill[1] < a ? clock(nextSpill[1]) : "24:00";
    parts.push(`${clock(a)}–${end}`);
  }
  return parts.join(", ");
}

/**
 * Formats supported opening_hours strings into a Monday–Sunday schedule.
 * Returns null whenever parsing is uncertain so callers show the raw string.
 */
export function weeklyOpeningHours(
  raw: string,
  now?: Date,
  offsetMinutes?: number,
  lon?: number,
): WeeklyHours | null {
  const week = parseOpeningHoursDetailed(raw);
  if (!week) return null;
  const honest =
    now !== undefined &&
    offsetMinutes !== undefined &&
    lon !== undefined &&
    Math.abs(offsetMinutes / 60 - lon / 15) <= 1.5;
  const today = honest ? new Date(now.getTime() + offsetMinutes * 60_000).getUTCDay() : undefined;
  const hasPublicHoliday = raw.split(";").some((rule) => /^PH (off|closed)$/.test(rule.trim()));
  return {
    days: WEEK_ORDER.map((day) => ({
      day,
      label: DAY_LABELS[day],
      text: formatDetailedDayRanges(week, day),
      today: day === today,
    })),
    ...(hasPublicHoliday ? { publicHolidayNote: "Closed on public holidays" } : {}),
  };
}

/** Splits places by their listed hours at `at`, keeping the original order in each group. */
export function groupOpenAt(results: Result[], at: OpenAt): OpenAtGroups {
  const groups: OpenAtGroups = { open: [], unknown: [], closed: 0 };
  for (const r of results) {
    if (!r.place) continue;
    const status = hoursAt(r.place.openingHours, at).status;
    if (status === "closed") groups.closed++;
    else groups[status].push(r);
  }
  return groups;
}
