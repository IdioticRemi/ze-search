import { expect, test } from "vite-plus/test";
import { formatPublished } from "./format";

const now = Date.parse("2026-11-15T12:00:00Z");
const rtf = new Intl.RelativeTimeFormat(undefined, { numeric: "auto", style: "short" });

test.each([
  [0, "just now"],
  [20_000, "just now"],
  [59_999, "just now"],
  [60_000, rtf.format(-1, "minute")],
  [120_000, rtf.format(-2, "minute")],
  [3_600_000, rtf.format(-1, "hour")],
  [31 * 60_000, rtf.format(-31, "minute")],
  [13 * 3_600_000, rtf.format(-13, "hour")],
] as const)("formats a timestamp %i ms ago", (age, expected) => {
  expect(formatPublished(new Date(now - age).toISOString(), now)).toBe(expected);
});

test("omits invalid timestamps", () => {
  expect(formatPublished("invalid", now)).toBe("");
});
