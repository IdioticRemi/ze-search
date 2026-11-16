import type { Rates } from "../../gen/api";
import { parseNumber } from "./calc";
import { daysBetween, MONTHS, today } from "./dates";
import type { InstantAnswer, InstantContext } from "./index";
import { roundDisplay } from "./units";

/**
 * Currency conversion from the ECB's daily reference rates. Recognising the
 * shape of a query is synchronous and pure, so the card can be laid out in
 * the first paint; the rates themselves load from the server.
 */

export type CurrencyQuery = { amount: number; from: string; to: string };

const SYMBOLS: Record<string, string> = { "€": "EUR", $: "USD", "£": "GBP", "¥": "JPY" };

/**
 * Names in English, French, Dutch and German for the most common currencies.
 * "$" and "dollar" mean USD; other dollars need their code or full name.
 */
const NAMES: Record<string, string> = {};
const name = (code: string, ...names: string[]) => names.forEach((n) => (NAMES[n] = code));
name(
  "USD",
  "dollar",
  "dollars",
  "us dollar",
  "us dollars",
  "dollar américain",
  "dollars américains",
  "amerikaanse dollar",
  "us-dollar",
);
name("EUR", "euro", "euros");
name(
  "GBP",
  "pound",
  "pounds",
  "pound sterling",
  "sterling",
  "british pound",
  "british pounds",
  "livre",
  "livres",
  "livre sterling",
  "livres sterling",
  "pond",
  "ponden",
  "britse pond",
  "pfund",
  "britisches pfund",
);
name("JPY", "yen", "japanese yen", "yen japonais", "japanse yen", "japanischer yen");
name(
  "CHF",
  "swiss franc",
  "swiss francs",
  "franc suisse",
  "francs suisses",
  "zwitserse frank",
  "franken",
  "schweizer franken",
);
name("CNY", "yuan", "renminbi", "chinese yuan", "yuan chinois", "chinese yuan renminbi");
name(
  "CAD",
  "canadian dollar",
  "canadian dollars",
  "dollar canadien",
  "dollars canadiens",
  "canadese dollar",
  "kanadischer dollar",
);
name(
  "AUD",
  "australian dollar",
  "australian dollars",
  "dollar australien",
  "dollars australiens",
  "australische dollar",
  "australischer dollar",
);
name(
  "INR",
  "rupee",
  "rupees",
  "indian rupee",
  "indian rupees",
  "roupie",
  "roupies",
  "roupie indienne",
  "indiase roepie",
  "indische rupie",
);
name(
  "SEK",
  "swedish krona",
  "swedish kronor",
  "couronne suédoise",
  "couronnes suédoises",
  "zweedse kroon",
  "schwedische krone",
);
name(
  "NOK",
  "norwegian krone",
  "norwegian kroner",
  "couronne norvégienne",
  "noorse kroon",
  "norwegische krone",
);
name("DKK", "danish krone", "danish kroner", "couronne danoise", "deense kroon", "dänische krone");
name("PLN", "zloty", "zlotys", "złoty", "poolse zloty", "polnischer zloty");
name("TRY", "turkish lira", "livre turque", "turkse lira", "türkische lira");

// Not issued by any central bank, so never in the ECB file; recognised only to
// say so rather than to fall back to another source.
const CRYPTO = ["BTC", "XBT", "ETH", "USDT", "SOL", "XRP", "DOGE"];

/** What the ECB publishes. Other codes only count in the full "100 xxx to eur" form. */
export const ECB_CODES = new Set(
  "EUR USD JPY CZK DKK GBP HUF PLN RON SEK CHF ISK NOK TRY AUD BRL CAD CNY HKD IDR ILS INR KRW MXN MYR NZD PHP SGD THB ZAR".split(
    " ",
  ),
);

// Without an amount, lowercase codes that are everyday words need care.
const WORDS = new Set(["try", "ron", "php"]);

let codes: Set<string> | undefined;
function isCode(s: string): boolean {
  if (!codes) {
    codes = new Set([
      ...(typeof Intl.supportedValuesOf === "function" ? Intl.supportedValuesOf("currency") : []),
      ...ECB_CODES,
      ...CRYPTO,
    ]);
  }
  return codes.has(s);
}

type Found = { code: string; strict: boolean };

function currency(raw: string): Found | null {
  const s = raw.trim();
  if (SYMBOLS[s]) return { code: SYMBOLS[s], strict: false };
  const lower = s.toLowerCase().replace(/\s+/g, " ");
  if (NAMES[lower]) return { code: NAMES[lower], strict: false };
  const upper = s.toUpperCase();
  if (/^[a-z]{3,4}$/i.test(s) && isCode(upper)) {
    return { code: upper, strict: !ECB_CODES.has(upper) || (WORDS.has(lower) && s !== upper) };
  }
  return null;
}

const NUM = String.raw`(?:\d[\d,]*(?:\.\d+)?|\.\d+)(?:e[+-]?\d+)?`;
const SYMBOL = "[€$£¥]";
const PREFIXED = new RegExp(`^(${SYMBOL})\\s*(${NUM})$`, "i");
const SUFFIXED = new RegExp(`^(${NUM})\\s*(${SYMBOL})$`, "i");
const AMOUNT = new RegExp(`^(${NUM})\\s*(.+)$`, "i");
const SEPARATOR = /\s+(?:to|in|into|as|en|naar)\s+|\s*(?:->|→|=)\s*/gi;

type Source = { amount?: number; cur: Found };

function source(s: string): Source | null {
  let m = PREFIXED.exec(s) ?? null;
  if (m) return withAmount(m[2], currency(m[1]));
  if ((m = SUFFIXED.exec(s))) return withAmount(m[1], currency(m[2]));
  if ((m = AMOUNT.exec(s))) return withAmount(m[1], currency(m[2]));
  const cur = currency(s);
  return cur && { cur };
}

function withAmount(n: string, cur: Found | null): Source | null {
  const amount = parseNumber(n);
  // Negative or zero amounts are not conversions.
  return cur && amount !== null && amount > 0 ? { amount, cur } : null;
}

/** Recognises "100 usd to eur", "€100 in gbp", "100 USD EUR", "usd to eur", "100 usd". */
export function currencyQuery(q: string): CurrencyQuery | null {
  const s = q.trim();
  if (!s || s.length > 100) return null;
  for (const sep of s.matchAll(SEPARATOR)) {
    const from = source(s.slice(0, sep.index));
    const to = currency(s.slice(sep.index + sep[0].length));
    if (!from || !to) continue;
    // "usd to eur" means one; a word-like code needs the full form.
    if (from.amount === undefined && (from.cur.strict || to.strict)) return null;
    return { amount: from.amount ?? 1, from: from.cur.code, to: to.code };
  }
  // "100 USD EUR": the target is the last word or two.
  const words = s.split(" ");
  for (let i = words.length - 1; i >= 1 && i >= words.length - 2; i--) {
    const from = source(words.slice(0, i).join(" "));
    const to = currency(words.slice(i).join(" "));
    if (from?.amount !== undefined && to) {
      return { amount: from.amount, from: from.cur.code, to: to.code };
    }
  }
  // "100 usd": a non-euro amount converts to euros.
  const only = source(s);
  if (only?.amount !== undefined && only.cur.code !== "EUR") {
    return { amount: only.amount, from: only.cur.code, to: "EUR" };
  }
  return null;
}

export type Conversion =
  | { ok: true; answer: InstantAnswer }
  | { ok: false; input: string; missing: string }
  | { ok: false; input: string; error: string };

const fractionDigits = (code: string, locale: string) => {
  try {
    return (
      new Intl.NumberFormat(locale, { style: "currency", currency: code }).resolvedOptions()
        .maximumFractionDigits ?? 2
    );
  } catch {
    return 2;
  }
};

/** Stale rates keep their real date; past four days it says so. */
const OUTDATED_DAYS = 4;

export function describeQuery(c: CurrencyQuery, locale: string): string {
  return `${new Intl.NumberFormat(locale, { maximumFractionDigits: 20 }).format(c.amount)} ${c.from} to ${c.to}`;
}

/** Cross rates go through the euro: amount / rate[from] × rate[to]. */
export function convert(c: CurrencyQuery, rates: Rates, ctx: InstantContext): Conversion {
  const input = describeQuery(c, ctx.locale);
  const rate = (code: string) => (code === "EUR" ? 1 : rates.rates[code]);
  for (const code of [c.from, c.to]) {
    if (!(rate(code) > 0)) return { ok: false, input, missing: code };
  }
  const unit = rate(c.to) / rate(c.from);
  const digits = fractionDigits(c.to, ctx.locale);
  const value = (c.amount / rate(c.from)) * rate(c.to);
  if (!Number.isFinite(value))
    return { ok: false, input, error: "The amount is too large to convert." };
  // Intl rounds decimal ties consistently; toFixed rounds the binary float
  // first and would turn an amount such as 1.005 into 1.00.
  const copy = new Intl.NumberFormat("en-US", {
    useGrouping: false,
    minimumFractionDigits: digits,
    maximumFractionDigits: digits,
  }).format(value);
  const [y, m, d] = rates.date.split("-").map(Number);
  const age = daysBetween({ y, m, d }, today(ctx));
  const date = `${d} ${MONTHS[m - 1].slice(0, 3)} ${y}${age > OUTDATED_DAYS ? " (outdated)" : ""}`;
  const fmt = (v: number, min: number, max: number) =>
    new Intl.NumberFormat(ctx.locale, {
      minimumFractionDigits: min,
      maximumFractionDigits: max,
    }).format(v);
  return {
    ok: true,
    answer: {
      kind: "currency",
      input,
      result: `${fmt(value, digits, digits)} ${c.to}`,
      detail: `1 ${c.from} = ${fmt(roundDisplay(unit), 0, 20)} ${c.to} · ECB reference rate, ${date}`,
      copy,
    },
  };
}
