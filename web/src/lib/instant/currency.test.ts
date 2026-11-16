import { expect, test } from "vite-plus/test";
import type { Rates } from "../../gen/api";
import { convert, currencyQuery, ECB_CODES } from "./currency";
import { currencyCandidate, instantAnswer, type InstantContext } from "./index";
import { UNIT_ALIASES } from "./units";

// Tuesday 17 November 2026; the ECB file is dated the day before.
const ctx: InstantContext = {
  now: new Date(Date.UTC(2026, 10, 17, 13, 32)),
  timeZone: "Europe/Brussels",
  locale: "en-US",
};
const rates: Rates = {
  base: "EUR",
  date: "2026-11-16",
  rates: { USD: 1.1014, JPY: 175.78, GBP: 0.8345, CHF: 0.9244, KRW: 1470.23, PLN: 4.403 },
};

test.each([
  ["100 usd to eur", 100, "USD", "EUR"],
  ["100 usd in eur", 100, "USD", "EUR"],
  ["100 USD EUR", 100, "USD", "EUR"],
  ["100 usd naar eur", 100, "USD", "EUR"],
  ["100 usd -> eur", 100, "USD", "EUR"],
  ["usd to eur", 1, "USD", "EUR"],
  ["€100 in gbp", 100, "EUR", "GBP"],
  ["€ 100 in gbp", 100, "EUR", "GBP"],
  ["100€ to usd", 100, "EUR", "USD"],
  ["$50 to eur", 50, "USD", "EUR"],
  ["£20 in €", 20, "GBP", "EUR"],
  ["¥1000 to eur", 1000, "JPY", "EUR"],
  ["100 dollars to euros", 100, "USD", "EUR"],
  ["100 pounds in yen", 100, "GBP", "JPY"],
  ["100 livres en euros", 100, "GBP", "EUR"],
  ["100 pond naar euro", 100, "GBP", "EUR"],
  ["100 pfund in euro", 100, "GBP", "EUR"],
  ["100 swiss francs to eur", 100, "CHF", "EUR"],
  ["100 franken in euro", 100, "CHF", "EUR"],
  ["100 eur to canadian dollars", 100, "EUR", "CAD"],
  ["100 cad to eur", 100, "CAD", "EUR"],
  ["100 TRY to eur", 100, "TRY", "EUR"],
  ["100 try", 100, "TRY", "EUR"],
  ["100 rub", 100, "RUB", "EUR"],
  ["100 RUB EUR", 100, "RUB", "EUR"],
  ["1 btc", 1, "BTC", "EUR"],
  ["100 usd", 100, "USD", "EUR"],
  ["$100", 100, "USD", "EUR"],
  ["100 gbp", 100, "GBP", "EUR"],
  ["1 btc to eur", 1, "BTC", "EUR"],
  // Decimal rules from the calculator.
  ["1,5 usd to eur", 1.5, "USD", "EUR"],
  ["1,500 usd to eur", 1500, "USD", "EUR"],
  ["1e6 usd to eur", 1e6, "USD", "EUR"],
])("%s", (q, amount, from, to) => {
  expect(currencyQuery(q)).toEqual({ amount, from, to });
});

test.each([
  "usd",
  "100",
  "eur usd jpy",
  "100 lb to kg",
  "100 eur",
  "€100",
  "eur",
  "dollars",
  "0 usd to eur",
  "-100 usd to eur",
  "100 usd to",
  "to eur",
  "100 usd to narnia",
  "100 narnia to eur",
  "try to eur",
  "100 xyz to eur",
  "cats to dogs",
  "100 apples to oranges",
  "how to convert usd to eur",
  "usd eur",
])("%j is not a currency query", (q) => {
  expect(currencyQuery(q)).toBeNull();
});

test("units run first: weights in pounds are not currencies", () => {
  expect(instantAnswer("100 pounds to kg", ctx)?.kind).toBe("unit");
  expect(currencyCandidate("!w 100 usd to eur")).toBeNull();
});

test("no unit alias is an ECB currency code", () => {
  // A unit alias added later must not silently steal a currency.
  const codes = new Set([...ECB_CODES].map((c) => c.toLowerCase()));
  expect(UNIT_ALIASES.filter((a) => codes.has(a))).toEqual([]);
});

test("cross rates go through the euro, rounded to the target's decimals", () => {
  const ok = (q: string) => {
    const c = convert(currencyQuery(q)!, rates, ctx);
    if (!c.ok) throw new Error("missing" in c ? `no rate for ${c.missing}` : c.error);
    return c.answer;
  };
  expect(ok("100 usd to eur")).toMatchObject({
    input: "100 USD to EUR",
    result: "90.79 EUR",
    detail: "1 USD = 0.9079 EUR · ECB reference rate, 16 Nov 2026",
    copy: "90.79",
  });
  expect(ok("100 eur to usd")).toMatchObject({ result: "110.14 USD", copy: "110.14" });
  // Yen and won have no decimals.
  expect(ok("100 usd to jpy")).toMatchObject({
    result: "15,960 JPY",
    detail: "1 USD = 159.6 JPY · ECB reference rate, 16 Nov 2026",
    copy: "15960",
  });
  expect(ok("10 gbp to krw")).toMatchObject({ copy: "17618" });
  expect(ok("1 eur to eur")).toMatchObject({ result: "1.00 EUR" });
  expect(ok("1.005 eur to eur")).toMatchObject({ result: "1.01 EUR", copy: "1.01" });
  expect(
    convert(currencyQuery("100 eur to gbp")!, rates, { ...ctx, locale: "de-DE" }),
  ).toMatchObject({
    answer: { result: "83,45 GBP", copy: "83.45" },
  });
});

test("a currency missing from the ECB file says so", () => {
  expect(convert(currencyQuery("1 btc to eur")!, rates, ctx)).toEqual({
    ok: false,
    input: "1 BTC to EUR",
    missing: "BTC",
  });
  expect(convert(currencyQuery("100 cad to eur")!, rates, ctx)).toMatchObject({ missing: "CAD" });
});

test("overflow never produces an infinite conversion", () => {
  expect(convert(currencyQuery("1e308 eur to jpy")!, rates, ctx)).toMatchObject({
    ok: false,
    error: "The amount is too large to convert.",
  });
});

test("old rates keep their date and are marked outdated after four days", () => {
  const at = (iso: string) => ({ ...ctx, now: new Date(iso) });
  const detail = (c: InstantContext) => {
    const r = convert(currencyQuery("100 usd to eur")!, rates, c);
    return r.ok ? r.answer.detail : "";
  };
  // A weekend: Friday's rates on Monday are not outdated.
  expect(detail(at("2026-11-20T12:00:00Z"))).toBe(
    "1 USD = 0.9079 EUR · ECB reference rate, 16 Nov 2026",
  );
  expect(detail(at("2026-11-21T12:00:00Z"))).toBe(
    "1 USD = 0.9079 EUR · ECB reference rate, 16 Nov 2026 (outdated)",
  );
});
