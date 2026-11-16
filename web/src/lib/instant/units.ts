import { parseNumber } from "./calc";
import type { InstantAnswer, InstantContext } from "./index";

/**
 * Unit conversion: "<number> <unit> to <unit>". A target is required, so a
 * bare "5 km" (usually a search about a race) is not an answer.
 */

type Dim =
  | "length"
  | "mass"
  | "temperature"
  | "volume"
  | "area"
  | "speed"
  | "data"
  | "duration"
  | "energy";

export type Unit = {
  dim: Dim;
  /** Display symbol. */
  sym: string;
  /** Size in the dimension's base unit (m, g, K, ml, m², m/s, B, s, J). */
  factor: number;
  /** Temperatures: base = value * factor + offset. */
  offset?: number;
  /** Lower-case names; matched case-insensitively. */
  names: string[];
  /** Names whose case carries meaning ("Mb" is a megabit, "mb" a megabyte). */
  exact?: string[];
  /** Plural display ("3 days"), when the symbol is a word. */
  plural?: string;
};

const plurals = (...words: string[]) => words.flatMap((w) => [w, `${w}s`]);
// British and American spellings.
const metric = (prefix: string) => plurals(`${prefix}metre`, `${prefix}meter`);

const LENGTH: [string, number, string[]][] = [
  ["mm", 0.001, metric("milli")],
  ["cm", 0.01, metric("centi")],
  ["m", 1, metric("")],
  ["km", 1000, metric("kilo")],
  ["in", 0.0254, ["inch", "inches"]],
  ["ft", 0.3048, ["foot", "feet"]],
  ["yd", 0.9144, plurals("yard")],
  ["mi", 1609.344, plurals("mile")],
];

/** Area units built from the lengths: "m²", "m2", "sq m", "square metres". */
const AREA: Unit[] = LENGTH.filter(([sym]) => sym !== "yd").map(([sym, f, names]) => ({
  dim: "area",
  sym: `${sym}²`,
  factor: f * f,
  names: [
    `${sym}²`,
    `${sym}2`,
    `${sym}^2`,
    `sq ${sym}`,
    `square ${sym}`,
    ...names.map((n) => `square ${n}`),
    ...names.map((n) => `sq ${n}`),
  ],
}));

export const UNITS: Unit[] = [
  ...LENGTH.map(([sym, factor, names]): Unit => ({
    dim: "length",
    sym,
    factor,
    names: [sym, ...names],
  })),
  { dim: "length", sym: "nmi", factor: 1852, names: ["nmi", ...plurals("nautical mile")] },

  { dim: "mass", sym: "mg", factor: 0.001, names: ["mg", ...plurals("milligram", "milligramme")] },
  { dim: "mass", sym: "g", factor: 1, names: ["g", ...plurals("gram", "gramme")] },
  {
    dim: "mass",
    sym: "kg",
    factor: 1000,
    names: ["kg", "kgs", ...plurals("kilo", "kilogram", "kilogramme")],
  },
  { dim: "mass", sym: "t", factor: 1e6, names: ["t", ...plurals("tonne", "metric ton")] },
  { dim: "mass", sym: "oz", factor: 28.349523125, names: ["oz", ...plurals("ounce")] },
  { dim: "mass", sym: "lb", factor: 453.59237, names: ["lb", "lbs", ...plurals("pound")] },
  { dim: "mass", sym: "st", factor: 6350.29318, names: ["st", ...plurals("stone")] },

  {
    dim: "temperature",
    sym: "°C",
    factor: 1,
    offset: 273.15,
    names: ["c", "celsius", "centigrade"],
  },
  {
    dim: "temperature",
    sym: "°F",
    factor: 5 / 9,
    offset: 273.15 - (32 * 5) / 9,
    names: ["f", "fahrenheit"],
  },
  { dim: "temperature", sym: "K", factor: 1, offset: 0, names: ["k", ...plurals("kelvin")] },

  { dim: "volume", sym: "ml", factor: 1, names: ["ml", ...plurals("millilitre", "milliliter")] },
  { dim: "volume", sym: "cl", factor: 10, names: ["cl", ...plurals("centilitre", "centiliter")] },
  { dim: "volume", sym: "dl", factor: 100, names: ["dl", ...plurals("decilitre", "deciliter")] },
  { dim: "volume", sym: "L", factor: 1000, names: ["l", "ltr", ...plurals("litre", "liter")] },
  { dim: "volume", sym: "tsp", factor: 4.92892159375, names: ["tsp", ...plurals("teaspoon")] },
  {
    dim: "volume",
    sym: "tbsp",
    factor: 14.78676478125,
    names: ["tbsp", "tbs", ...plurals("tablespoon")],
  },
  { dim: "volume", sym: "cup", plural: "cups", factor: 236.5882365, names: plurals("cup") },
  {
    dim: "volume",
    sym: "fl oz",
    factor: 29.5735295625,
    names: ["fl oz", "floz", "fl. oz", "fl. oz.", ...plurals("fluid ounce")],
  },
  { dim: "volume", sym: "pt", factor: 473.176473, names: ["pt", "pts", ...plurals("pint")] },
  { dim: "volume", sym: "gal", factor: 3785.411784, names: ["gal", "gals", ...plurals("gallon")] },

  ...AREA,
  { dim: "area", sym: "ha", factor: 1e4, names: ["ha", ...plurals("hectare")] },
  { dim: "area", sym: "ac", factor: 4046.8564224, names: ["ac", ...plurals("acre")] },

  {
    dim: "speed",
    sym: "m/s",
    factor: 1,
    names: ["m/s", "mps", "metres per second", "meters per second"],
  },
  {
    dim: "speed",
    sym: "km/h",
    factor: 1 / 3.6,
    names: ["km/h", "kmh", "kph", "km/hr", "kmph", "kilometres per hour", "kilometers per hour"],
  },
  { dim: "speed", sym: "mph", factor: 0.44704, names: ["mph", "mi/h", "miles per hour"] },
  { dim: "speed", sym: "kn", factor: 1852 / 3600, names: ["kn", "kts", ...plurals("knot")] },

  { dim: "data", sym: "bit", factor: 1 / 8, names: plurals("bit"), plural: "bits" },
  { dim: "data", sym: "kbit", factor: 125, names: ["kbit", ...plurals("kilobit")], exact: ["Kb"] },
  {
    dim: "data",
    sym: "Mbit",
    factor: 125e3,
    names: ["mbit", ...plurals("megabit")],
    exact: ["Mb"],
  },
  {
    dim: "data",
    sym: "Gbit",
    factor: 125e6,
    names: ["gbit", ...plurals("gigabit")],
    exact: ["Gb"],
  },
  {
    dim: "data",
    sym: "Tbit",
    factor: 125e9,
    names: ["tbit", ...plurals("terabit")],
    exact: ["Tb"],
  },
  { dim: "data", sym: "B", factor: 1, names: plurals("byte"), exact: ["B"] },
  { dim: "data", sym: "kB", factor: 1e3, names: ["kb", ...plurals("kilobyte")] },
  { dim: "data", sym: "MB", factor: 1e6, names: ["mb", ...plurals("megabyte")] },
  { dim: "data", sym: "GB", factor: 1e9, names: ["gb", ...plurals("gigabyte")] },
  { dim: "data", sym: "TB", factor: 1e12, names: ["tb", ...plurals("terabyte")] },
  { dim: "data", sym: "KiB", factor: 1024, names: ["kib", ...plurals("kibibyte")] },
  { dim: "data", sym: "MiB", factor: 1024 ** 2, names: ["mib", ...plurals("mebibyte")] },
  { dim: "data", sym: "GiB", factor: 1024 ** 3, names: ["gib", ...plurals("gibibyte")] },
  { dim: "data", sym: "TiB", factor: 1024 ** 4, names: ["tib", ...plurals("tebibyte")] },

  { dim: "duration", sym: "ms", factor: 0.001, names: ["ms", "msec", ...plurals("millisecond")] },
  { dim: "duration", sym: "s", factor: 1, names: ["s", "sec", "secs", ...plurals("second")] },
  { dim: "duration", sym: "min", factor: 60, names: ["min", "mins", ...plurals("minute")] },
  { dim: "duration", sym: "h", factor: 3600, names: ["h", "hr", "hrs", ...plurals("hour")] },
  { dim: "duration", sym: "day", plural: "days", factor: 86400, names: ["d", ...plurals("day")] },
  {
    dim: "duration",
    sym: "week",
    plural: "weeks",
    factor: 604800,
    names: ["wk", "wks", ...plurals("week")],
  },

  { dim: "energy", sym: "J", factor: 1, names: ["j", ...plurals("joule")] },
  { dim: "energy", sym: "kJ", factor: 1000, names: ["kj", ...plurals("kilojoule")] },
  {
    dim: "energy",
    sym: "kWh",
    factor: 3.6e6,
    names: ["kwh", "kw h", "kw·h", ...plurals("kilowatt hour", "kilowatt-hour")],
  },
  { dim: "energy", sym: "cal", factor: 4.184, names: ["cal", ...plurals("calorie")] },
  { dim: "energy", sym: "kcal", factor: 4184, names: ["kcal", ...plurals("kilocalorie")] },
];

const BY_EXACT = new Map<string, Unit>();
const BY_NAME = new Map<string, Unit>();
for (const u of UNITS) {
  for (const n of u.exact ?? []) BY_EXACT.set(n, u);
  for (const n of u.names) BY_NAME.set(n, u);
}

/** Every case-insensitive unit alias, for the currency disjointness test. */
export const UNIT_ALIASES: readonly string[] = [...BY_NAME.keys()];

export function findUnit(raw: string): Unit | undefined {
  const s = raw.trim().replace(/\.$/, "");
  const exact = BY_EXACT.get(s);
  if (exact) return exact;
  const key = s
    .toLowerCase()
    .replace(/^deg(?:ree)?s?\s+/, "")
    .replace(/°\s*/, "")
    .replace(/\s+/g, " ");
  return BY_NAME.get(key);
}

const NUM = String.raw`-?(?:\d[\d,]*(?:\.\d+)?|\.\d+)(?:e[+-]?\d+)?`;
const QUANTITY = new RegExp(`^(${NUM})\\s*(.+)$`, "i");
// 5'11", 5 ft 11 in, 5 feet 11 inches.
const FEET_INCHES =
  /^(\d+(?:[.,]\d+)?)\s*(?:'|’|′|ft|feet|foot)\s*(\d+(?:[.,]\d+)?)\s*(?:"|”|″|''|in|inch|inches)?$/i;
// The trailing space is a lookahead so that "5 ft 11 in to cm" can split at either word.
const SEPARATOR = /\s+(?:to|in|into|as|en|naar)(?=\s)|\s*(?:->|→|=>)/gi;

type Quantity = { value: number; unit: Unit; text?: string };

function quantity(s: string): Quantity | null {
  const fi = FEET_INCHES.exec(s);
  if (fi) {
    const ft = parseNumber(fi[1]);
    const inch = parseNumber(fi[2]);
    if (ft === null || inch === null) return null;
    const unit = findUnit("in")!;
    return { value: ft * 12 + inch, unit, text: `${fi[1]} ft ${fi[2]} in` };
  }
  const m = QUANTITY.exec(s);
  if (!m) return null;
  const value = parseNumber(m[1]);
  const unit = findUnit(m[2]);
  return value === null || !unit ? null : { value, unit };
}

/** At most four significant digits, but never rounding away whole units (1609 m, not 1610). */
export function roundDisplay(v: number): number {
  if (!Number.isFinite(v)) return v;
  const abs = Math.abs(v);
  if (abs < 1) return Number(v.toPrecision(4));
  const decimals = Math.max(0, 4 - (Math.floor(Math.log10(abs)) + 1));
  const f = 10 ** decimals;
  // 273.15 is stored as 273.149999…: nudge by an ulp so halves round up.
  return (Math.sign(v) * Math.round(abs * f * (1 + Number.EPSILON))) / f;
}

function show(v: number, u: Unit, locale: string): string {
  const n = new Intl.NumberFormat(locale, { maximumFractionDigits: 20 }).format(v);
  return `${n} ${u.plural && Math.abs(v) !== 1 ? u.plural : u.sym}`;
}

export function convertUnits(q: string, ctx: InstantContext): InstantAnswer | null {
  for (const sep of q.matchAll(SEPARATOR)) {
    const from = quantity(q.slice(0, sep.index).trim());
    const to = findUnit(q.slice(sep.index + sep[0].length));
    if (!from || !to) continue;
    if (from.unit.dim !== to.dim) return null;
    const base = from.value * from.unit.factor + (from.unit.offset ?? 0);
    // Below absolute zero is not a temperature.
    if (to.dim === "temperature" && base < 0) return null;
    const out = roundDisplay((base - (to.offset ?? 0)) / to.factor);
    if (!Number.isFinite(out)) return null;
    let detail: string | undefined;
    if (to.sym === "ft" && from.unit.sym !== "ft" && out > 0) {
      // Heights are usually read as feet and inches: 180 cm is 5 ft 10.9 in.
      const tenths = Math.round(base / 0.00254);
      const inches = (tenths % 120) / 10;
      detail = `${Math.floor(tenths / 120)} ft ${inches.toLocaleString(ctx.locale)} in`;
    }
    const fromText = from.text ?? show(from.value, from.unit, ctx.locale);
    return {
      kind: "unit",
      input: `${fromText} to ${to.plural ?? to.sym}`,
      result: show(out, to, ctx.locale),
      detail,
      copy: String(out),
    };
  }
  return null;
}
