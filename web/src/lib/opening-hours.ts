type Range = readonly [number, number];
type Week = Range[][];
const DAYS = ["Su", "Mo", "Tu", "We", "Th", "Fr", "Sa"];
const LABELS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

/** Deliberately strict: a partial parse would make a false open/closed claim. */
export function parseOpeningHours(raw: string): Week | null {
  const week: Week = Array.from({ length: 7 }, () => []);
  if (raw === "24/7") return week.map(() => [[0, 1440]]);
  let understood = false;
  for (const rule of raw.split(";")) {
    const text = rule.trim();
    if (/^PH (off|closed)$/.test(text)) continue;
    if (text === "24/7") {
      for (let day = 0; day < 7; day++) week[day] = [[0, 1440]];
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
    for (const day of days) week[day] = ranges.map(([a, b]) => [a, Math.min(b, 1440)]);
    for (const day of days) {
      for (const [, end] of ranges) if (end > 1440) week[(day + 1) % 7].push([0, end - 1440]);
    }
    understood = true;
  }
  return understood ? week : null;
}

const clock = (minutes: number) =>
  `${String(Math.floor(minutes / 60) % 24).padStart(2, "0")}:${String(minutes % 60).padStart(2, "0")}`;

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
        ? `${LABELS[day]} ${today.map(([a, b]) => `${clock(a)}–${b === 1440 ? "24:00" : clock(b)}`).join(", ")}`
        : `${LABELS[day]} closed`,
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
      text: `Closed · opens ${delta === 0 ? "" : LABELS[(day + delta) % 7] + " "}${clock(next[0])}`,
      status: "Closed",
    };
  }
  return { text: "Closed today", status: "Closed" };
}
