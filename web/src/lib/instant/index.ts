import { calc } from "./calc";
import { currencyQuery, type CurrencyQuery } from "./currency";
import { dates } from "./dates";
import { defineQuery } from "./define";
import { times } from "./time";
import { convertUnits } from "./units";
import { weatherQuery, type WeatherWhen } from "./weather";

/**
 * Instant answers, computed in the browser as pure synchronous functions so
 * they can run on every keystroke and appear in the first paint. Nothing
 * leaves the browser. The modules never read the clock or the device zone:
 * everything comes from ctx, so tests are deterministic.
 */

export type InstantAnswer = {
  kind: "calc" | "unit" | "time" | "date" | "currency";
  /** What was understood, normalised, e.g. "15% of 80". */
  input: string;
  /** The answer as displayed, e.g. "12" or "22.22 °C". */
  result: string;
  /** Optional muted second line, e.g. "Tuesday 17 November · UTC+9 · 8 hours ahead". */
  detail?: string;
  /** Plain value for the clipboard: no grouping, "." decimal. */
  copy: string;
};
export type InstantContext = { now: Date; timeZone: string; locale: string };

const MAX_LENGTH = 200;
const MODULES = [convertUnits, dates, times, calc];

/** Pasted text: non-breaking spaces, Unicode minus, "=2+2", "2+2=" and "2+2?". */
export function normalize(q: string): string {
  return q
    .replace(/[   \t]/g, " ")
    .replace(/[−‒–]/g, "-")
    .trim()
    .replace(/^=\s*/, "")
    .replace(/\s*[=?]+$/, "")
    .replace(/\s+/g, " ");
}

export function instantAnswer(q: string, ctx: InstantContext): InstantAnswer | null {
  if (q.length > MAX_LENGTH) return null;
  const s = normalize(q);
  if (!s || s.startsWith("!")) return null;
  for (const answer of MODULES) {
    try {
      const a = answer(s, ctx);
      if (a) return a;
    } catch (e) {
      // An unknown zone or locale in Intl is "no answer", never a broken page.
      if (!(e instanceof RangeError)) throw e;
    }
  }
  return null;
}

/**
 * A currency conversion needs rates from the server, so it isn't part of
 * instantAnswer: callers use this only when instantAnswer found nothing
 * (units run first: "100 pounds to kg" is a weight).
 */
export function currencyCandidate(q: string): CurrencyQuery | null {
  if (q.length > MAX_LENGTH) return null;
  const s = normalize(q);
  return s && !s.startsWith("!") ? currencyQuery(s) : null;
}

/**
 * The word or phrase a query asks to define, or null. Like currencies it needs
 * the server, so callers use it only when nothing above answered.
 */
export function definitionCandidate(q: string): string | null {
  if (q.length > MAX_LENGTH) return null;
  const s = normalize(q);
  return s && !s.startsWith("!") ? defineQuery(s) : null;
}

/** The day whose weather a query asks for, or null. It needs the server too. */
export function weatherCandidate(q: string): WeatherWhen | null {
  if (q.length > MAX_LENGTH) return null;
  return weatherQuery(normalize(q));
}

/** The device's clock, zone and language. The one place that reads them. */
export function deviceContext(): InstantContext {
  return {
    now: new Date(),
    timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    locale: typeof navigator === "undefined" ? "en" : navigator.language,
  };
}
