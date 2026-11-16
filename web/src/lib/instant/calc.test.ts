import { expect, test } from "vite-plus/test";
import { calc } from "./calc";
import { instantAnswer, type InstantContext } from "./index";

const ctx: InstantContext = {
  now: new Date(Date.UTC(2026, 10, 17, 13, 32)),
  timeZone: "Europe/Brussels",
  locale: "en-US",
};
// Through instantAnswer, so normalisation (=, Unicode minus, NBSP) is covered too.
const answer = (q: string) => {
  const a = instantAnswer(q, ctx);
  return a?.kind === "calc" ? a : null;
};

test.each([
  ["2+2", "4"],
  ["2+2=", "4"],
  ["=2+2", "4"],
  ["  2 + 2  ", "4"],
  ["2 + 2", "4"],
  ["15% of 80", "12"],
  ["80 + 15%", "92"],
  ["80 - 15%", "68"],
  ["50% * 200", "100"],
  ["0.1 + 0.2", "0.3"],
  ["0.1 + 0.2 - 0.3", "0"],
  ["2^3^2", "512"],
  ["-2^2", "-4"],
  ["2^-1", "0.5"],
  ["2 ** 10", "1024"],
  ["(1+2)*3", "9"],
  ["-(3 + 4)", "-7"],
  ["2--2", "4"],
  ["3 x 4", "12"],
  ["0,125 * 8", "1"],
  ["2+2=?", "4"],
  ["6 × 7", "42"],
  ["10 ÷ 4", "2.5"],
  ["5 − 3", "2"],
  ["2·3", "6"],
  ["sqrt(16)", "4"],
  ["abs(-5)", "5"],
  ["round(2.5)", "3"],
  ["floor(2.7)", "2"],
  ["ceil(2.1)", "3"],
  ["ln(e)", "1"],
  ["log(1000)", "3"],
  ["sin(0)", "0"],
  ["sin(pi)", "0"],
  ["cos(pi)", "-1"],
  ["tan(0)", "0"],
  ["min(3, 1, 2)", "1"],
  ["max(3, 1, 2)", "3"],
  ["max(1,500, 2)", "1500"],
  ["2 * pi", "6.28318530718"],
  ["π * 2", "6.28318530718"],
  ["1e6 * 2", "2000000"],
  ["0x1f + 1", "32"],
  ["0b1010 + 0", "10"],
  ["255 in hex", "0xff"],
  ["10 in binary", "0b1010"],
  ["8 in octal", "0o10"],
  ["0xff in decimal", "255"],
  ["1,500 * 2", "3000"],
  ["1,234,567 + 1", "1234568"],
  ["1,5 * 2", "3"],
  ["100/7", "14.2857142857"],
  ["1/2 + 1/3", "0.833333333333"],
  ["10 / 40", "0.25"],
  ["2^0.5", "1.41421356237"],
  ["5 - 10", "-5"],
  ["7 - 11", "-4"],
  ["1e20 * 1e5", "1e+25"],
  ["2 + 2", "4"],
])("%s = %s", (q, copy) => {
  expect(answer(q)?.copy).toBe(copy);
});

test("pasted text: non-breaking spaces, a trailing question mark", () => {
  const nbsp = String.fromCharCode(0xa0);
  expect(answer(`2${nbsp}+${nbsp}2`)?.copy).toBe("4");
  expect(answer(`${nbsp}2 + 2?`)?.copy).toBe("4");
});

test.each([
  ["15% of 80", "15% of 80", "12"],
  ["1500 * 2", "1500 * 2", "3,000"],
  ["2+2=", "2+2", "4"],
  ["1e20 * 1e5", "1e20 * 1e5", "1E25"],
  ["1 / 3e10", "1 / 3e10", "3.33333333333E-11"],
  ["255 in hex", "255 in hex", "0xff"],
])("%s displays as %s = %s", (q, input, result) => {
  expect(answer(q)).toMatchObject({ input, result });
});

test("results use the locale's separators, copy stays plain", () => {
  expect(calc("1500.5 * 2", { ...ctx, locale: "de-DE" })).toMatchObject({
    result: "3.001",
    copy: "3001",
  });
  expect(calc("1,5 * 3", { ...ctx, locale: "fr-FR" })).toMatchObject({ copy: "4.5" });
});

test.each([
  // Ordinary searches.
  "c++",
  "a+b",
  "5-10 business days",
  "hello",
  "what is 2+2",
  "2 apples + 3",
  "x+1",
  "2x",
  "3 x",
  "$5 + 3",
  // A single number, or nothing to compute.
  "1984",
  "42",
  "-5",
  "pi",
  "e",
  "0x1f",
  "1e6",
  "50%",
  "",
  "=",
  // Dates and idioms.
  "9/11",
  "24/7",
  "1/2",
  "31/12",
  "12/25",
  "11/2026",
  "3x4",
  "4x4",
  "1920x1080",
  "5-10",
  "7-11",
  "9-5",
  "24-7",
  "2024-25",
  "1914-18",
  "800-555-1234",
  "10 / 4",
  "2024-2025",
  "1999 - 2000",
  "2026-11-17",
  "17/11/2026",
  "17.11.2026",
  "08:30",
  // Versions, addresses, phone numbers.
  "1.2.3",
  "v1.2.3",
  "192.168.1.1",
  "10.0.0.1:8080",
  "+32 470 12 34 56",
  "+1 555 1234",
  "0470 12 34 56",
  "555-123-4567-890",
  // Not a valid expression.
  "2 +",
  "(2+3",
  "2+3)",
  "2++2",
  "1..2",
  "1,5,3",
  "1, 5",
  "sqrt 16",
  "sqrt()",
  "sqrt",
  "foo(2)",
  "round(1, 2)",
  "15 of 80",
  "% of 80",
  // No finite answer.
  "1/0",
  "0/0",
  "sqrt(-1)",
  "log(0)",
  "ln(-1)",
  "10^400",
  "1.5 in hex",
  // Limits.
  `${"1+".repeat(100)}1`,
  `${"(".repeat(60)}1+1${")".repeat(60)}`,
])("%j is not a calculation", (q) => {
  expect(answer(q)).toBeNull();
});
