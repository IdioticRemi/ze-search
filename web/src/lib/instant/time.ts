import {
  type Civil,
  daysBetween,
  formatOffset,
  offsetMinutes,
  WEEKDAYS,
  MONTHS,
  zonedParts,
  zonedTime,
} from "./dates";
import type { InstantAnswer, InstantContext } from "./index";

/**
 * Time zones through Intl, which already ships the zone database. Unknown
 * places return null: a guessed zone is worse than no answer.
 */

/**
 * What Intl's zone names miss: one-zone countries, well-known cities that are
 * not zone names, and abbreviations.
 *
 * An abbreviation names a representative zone and follows that zone's
 * current rules, so "est" and "edt" both mean New York time (EDT in summer),
 * and "cet" is Central European summer time in July. This is what people
 * almost always mean, and it never answers with an offset nobody uses.
 */
const ABBREVIATIONS: Record<string, string> = {
  // "utc" and "gmt" are fixed offsets, not London.
  utc: "Etc/UTC",
  gmt: "Etc/UTC",
  cet: "Europe/Brussels",
  cest: "Europe/Brussels",
  eet: "Europe/Athens",
  eest: "Europe/Athens",
  wet: "Europe/Lisbon",
  west: "Europe/Lisbon",
  bst: "Europe/London",
  ist: "Asia/Kolkata",
  msk: "Europe/Moscow",
  sgt: "Asia/Singapore",
  hkt: "Asia/Hong_Kong",
  jst: "Asia/Tokyo",
  kst: "Asia/Seoul",
  awst: "Australia/Perth",
  acst: "Australia/Adelaide",
  aest: "Australia/Sydney",
  aedt: "Australia/Sydney",
  nzst: "Pacific/Auckland",
  nzdt: "Pacific/Auckland",
  hst: "Pacific/Honolulu",
  akst: "America/Anchorage",
  pst: "America/Los_Angeles",
  pdt: "America/Los_Angeles",
  // Denver, so "mst" follows daylight saving like most of the zone (not Arizona).
  mst: "America/Denver",
  mdt: "America/Denver",
  cst: "America/Chicago",
  cdt: "America/Chicago",
  est: "America/New_York",
  edt: "America/New_York",
};

const PLACES: Record<string, string> = {
  pacific: "America/Los_Angeles",
  mountain: "America/Denver",
  central: "America/Chicago",
  eastern: "America/New_York",
  // Countries with one zone (or one that nearly everyone means).
  belgium: "Europe/Brussels",
  netherlands: "Europe/Amsterdam",
  france: "Europe/Paris",
  germany: "Europe/Berlin",
  switzerland: "Europe/Zurich",
  austria: "Europe/Vienna",
  italy: "Europe/Rome",
  spain: "Europe/Madrid",
  portugal: "Europe/Lisbon",
  uk: "Europe/London",
  "united kingdom": "Europe/London",
  england: "Europe/London",
  ireland: "Europe/Dublin",
  iceland: "Atlantic/Reykjavik",
  denmark: "Europe/Copenhagen",
  norway: "Europe/Oslo",
  sweden: "Europe/Stockholm",
  finland: "Europe/Helsinki",
  poland: "Europe/Warsaw",
  greece: "Europe/Athens",
  turkey: "Europe/Istanbul",
  ukraine: "Europe/Kiev",
  israel: "Asia/Jerusalem",
  egypt: "Africa/Cairo",
  "south africa": "Africa/Johannesburg",
  uae: "Asia/Dubai",
  india: "Asia/Kolkata",
  china: "Asia/Shanghai",
  japan: "Asia/Tokyo",
  korea: "Asia/Seoul",
  "south korea": "Asia/Seoul",
  "new zealand": "Pacific/Auckland",
  // Cities that are not zone names.
  "san francisco": "America/Los_Angeles",
  // Intl's "San_Juan" is in Argentina; people mean Puerto Rico.
  "san juan": "America/Puerto_Rico",
  seattle: "America/Los_Angeles",
  "las vegas": "America/Los_Angeles",
  washington: "America/New_York",
  boston: "America/New_York",
  miami: "America/New_York",
  nyc: "America/New_York",
  dallas: "America/Chicago",
  houston: "America/Chicago",
  montreal: "America/Toronto",
  antwerp: "Europe/Brussels",
  ghent: "Europe/Brussels",
  munich: "Europe/Berlin",
  frankfurt: "Europe/Berlin",
  geneva: "Europe/Zurich",
  barcelona: "Europe/Madrid",
  milan: "Europe/Rome",
  kyiv: "Europe/Kiev",
  "abu dhabi": "Asia/Dubai",
  "tel aviv": "Asia/Jerusalem",
  mumbai: "Asia/Kolkata",
  delhi: "Asia/Kolkata",
  bangalore: "Asia/Kolkata",
  beijing: "Asia/Shanghai",
  osaka: "Asia/Tokyo",
};

const fold = (s: string) =>
  s
    .normalize("NFD")
    .replace(/\p{M}/gu, "")
    .toLowerCase()
    .replace(/[_\s]+/g, " ")
    .replace(/[.,]/g, "")
    .trim();

// Zone names that are also ordinary words ("easter time", "christmas time"),
// and research stations nobody means. Their full names still work.
const NOT_CITIES = /^(?:Antarctica\/|Pacific\/(?:Easter|Wake|Midway)$|Indian\/Christmas$)/;

let cities: Map<string, string> | undefined;
function cityZones(): Map<string, string> {
  if (!cities) {
    cities = new Map();
    for (const zone of Intl.supportedValuesOf("timeZone")) {
      if (!NOT_CITIES.test(zone)) cities.set(fold(zone.split("/").at(-1)!), zone);
      cities.set(fold(zone), zone);
    }
  }
  return cities;
}

export type Place = { zone: string; label: string };

export function findZone(raw: string): Place | null {
  const key = fold(raw);
  if (!key) return null;
  if (key in ABBREVIATIONS) return { zone: ABBREVIATIONS[key], label: key.toUpperCase() };
  if (key in PLACES) return { zone: PLACES[key], label: titleCase(key) };
  const zone = cityZones().get(key);
  return zone ? { zone, label: zone.split("/").at(-1)!.replace(/_/g, " ") } : null;
}

const titleCase = (s: string) =>
  s
    .replace(/\b\p{L}/gu, (c) => c.toUpperCase())
    .replace(/\b(Uk|Uae|Nyc|Dc)\b/g, (w) => w.toUpperCase());

const pad = (n: number) => String(n).padStart(2, "0");
const clock = (h: number, min: number) => `${pad(h)}:${pad(min)}`;

function relative(minutes: number): string {
  if (minutes === 0) return "same time as here";
  const abs = Math.abs(minutes);
  const h = Math.floor(abs / 60);
  const m = abs % 60;
  const parts = [h ? `${h} hour${h === 1 ? "" : "s"}` : "", m ? `${m} minutes` : ""].filter(
    Boolean,
  );
  return `${parts.join(" ")} ${minutes > 0 ? "ahead" : "behind"}`;
}

/** "3pm", "3:30 pm", "15:00", "15h30", "15h". A bare number is not a time. */
const CLOCK = /^(\d{1,2})(?:(?::|h|\.)(\d{2})|(h))?\s*(am|pm|a\.m\.|p\.m\.)?(?=\s|$)/;

function parseClock(s: string): { h: number; min: number; rest: string } | null {
  const m = CLOCK.exec(s);
  if (!m || (m[2] === undefined && m[3] === undefined && m[4] === undefined)) return null;
  let h = Number(m[1]);
  const min = m[2] === undefined ? 0 : Number(m[2]);
  if (min > 59) return null;
  if (m[4]) {
    if (h < 1 || h > 12) return null;
    h = (h % 12) + (m[4].startsWith("p") ? 12 : 0);
  } else if (h > 23) {
    return null;
  }
  return { h, min, rest: s.slice(m[0].length).trim() };
}

const CURRENT = [
  /^(?:what(?:'s| is) the )?(?:current |local )*time(?: now)? (?:in|at) (.+)$/,
  /^(?:what time is it|what's the time) (?:in|at) (.+)$/,
  /^(?:current|local) time (.+)$/,
  /^(?:time|now) in (.+)$/,
  /^time (.+)$/,
  /^(.+?) (?:local |current )?time(?: now)?$/,
];

const SEPARATOR = /(?:^|\s+)(?:in|to|as)(?=\s)|\s*(?:->|→)/g;

function dayWord(from: Civil, to: Civil): string {
  const d = daysBetween(from, to);
  return d === 0
    ? "same day"
    : d === 1
      ? "next day"
      : d === -1
        ? "previous day"
        : `${d > 0 ? "+" : ""}${d} days`;
}

export function times(q: string, ctx: InstantContext): InstantAnswer | null {
  const s = q.toLowerCase().replace(/\?$/, "").trim();
  const now = ctx.now.getTime();

  const at = parseClock(s);
  if (at) {
    for (const sep of at.rest.matchAll(SEPARATOR)) {
      const fromText = at.rest.slice(0, sep.index).trim();
      const from = fromText ? findZone(fromText) : { zone: ctx.timeZone, label: "your time" };
      const to = findZone(at.rest.slice(sep.index + sep[0].length));
      if (!from || !to) continue;
      // The given time is today's, on the source zone's calendar.
      const { y, m, d } = zonedParts(now, from.zone);
      const t = zonedTime({ y, m, d }, at.h, at.min, from.zone);
      const src = zonedParts(t, from.zone);
      const dst = zonedParts(t, to.zone);
      return {
        kind: "time",
        input: `${clock(at.h, at.min)} ${from.label} to ${to.label}`,
        result: `${clock(dst.h, dst.min)} ${to.label}`,
        detail: `${clock(src.h, src.min)} ${from.label} · ${dayWord(src, dst)}`,
        copy: clock(dst.h, dst.min),
      };
    }
    return null;
  }

  for (const re of CURRENT) {
    const m = re.exec(s);
    const place = m && findZone(m[1]);
    if (!place) continue;
    const p = zonedParts(now, place.zone);
    const offset = offsetMinutes(now, place.zone);
    const date = `${WEEKDAYS[new Date(Date.UTC(p.y, p.m - 1, p.d)).getUTCDay()]} ${p.d} ${MONTHS[p.m - 1]}`;
    const here = offsetMinutes(now, ctx.timeZone);
    return {
      kind: "time",
      input: `time in ${place.label}`,
      result: clock(p.h, p.min),
      detail: `${date} · ${place.label}${place.label === formatOffset(offset) ? "" : ` (${formatOffset(offset)})`} · ${relative(offset - here)}`,
      copy: clock(p.h, p.min),
    };
  }
  return null;
}
