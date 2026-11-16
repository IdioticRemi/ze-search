import { expect, test } from "vite-plus/test";
import { instantAnswer, type InstantContext } from "./index";

// Tuesday 17 November 2026, 14:32 in Brussels.
const ctx: InstantContext = {
  now: new Date(Date.UTC(2026, 10, 17, 13, 32)),
  timeZone: "Europe/Brussels",
  locale: "en-US",
};
const at = (iso: string, timeZone = "Europe/Brussels"): InstantContext => ({
  now: new Date(iso),
  timeZone,
  locale: "en-US",
});
const answer = (q: string, c = ctx) => {
  const a = instantAnswer(q, c);
  return a?.kind === "date" ? a : null;
};

test.each([
  ["days until 25 dec", "38 days", "Friday 25 December 2026"],
  ["days until christmas", "38 days", "Friday 25 December 2026"],
  ["how many days until christmas?", "38 days", "Friday 25 December 2026"],
  ["days till dec 25", "38 days", "Friday 25 December 2026"],
  ["days until 25 december 2026", "38 days", "Friday 25 December 2026"],
  ["days until 2026-12-25", "38 days", "Friday 25 December 2026"],
  ["days until 25/12/2026", "38 days", "Friday 25 December 2026"],
  ["days until new year's eve", "44 days", "Thursday 31 December 2026"],
  ["days until new year", "45 days", "Friday 1 January 2027"],
  ["days until tomorrow", "1 day", "Wednesday 18 November 2026"],
  // A year-less date that is today is today, not next year.
  ["days until 17 nov", "0 days", "Tuesday 17 November 2026"],
  ["days until 16 nov", "364 days", "Tuesday 16 November 2027"],
  ["days until 1 jan 2026", "320 days ago", "Thursday 1 January 2026"],
  ["days since 1 jan", "320 days", "Thursday 1 January 2026"],
  ["days since christmas", "327 days", "Thursday 25 December 2025"],
  ["days since yesterday", "1 day", "Monday 16 November 2026"],
  ["days since 17 nov", "0 days", "Tuesday 17 November 2026"],
  // A date on the other side of today says which way it is.
  ["days since 2026-12-25", "in 38 days", "Friday 25 December 2026"],
])("%s", (q, result, detail) => {
  expect(answer(q)).toMatchObject({ result, detail });
});

test.each([
  ["days between 2026-01-01 and 2026-12-31", "364 days", "364"],
  ["days between 2026-12-31 and 2026-01-01", "364 days", "364"],
  // 2024 is a leap year.
  ["days between 28 feb 2024 and 1 mar 2024", "2 days", "2"],
  ["days between 28 feb 2026 and 1 mar 2026", "1 day", "1"],
])("%s", (q, result, copy) => {
  expect(answer(q)).toMatchObject({ result, copy });
});

test.each([
  ["100 days from today", "Thursday 25 February 2027", "2027-02-25"],
  ["100 days from now", "Thursday 25 February 2027", "2027-02-25"],
  ["3 weeks after 2026-12-25", "Friday 15 January 2027", "2027-01-15"],
  ["2 days before new year", "Wednesday 30 December 2026", "2026-12-30"],
  ["2026-12-25 + 45 days", "Monday 8 February 2027", "2027-02-08"],
  ["today - 2 weeks", "Tuesday 3 November 2026", "2026-11-03"],
  ["today+1 day", "Wednesday 18 November 2026", "2026-11-18"],
  ["1 year from today", "Wednesday 17 November 2027", "2027-11-17"],
  // Month arithmetic clamps to the end of the month.
  ["1 month after 31 jan 2027", "Sunday 28 February 2027", "2027-02-28"],
  ["1 month after 31 jan 2028", "Tuesday 29 February 2028", "2028-02-29"],
  ["31 mar 2026 - 1 month", "Saturday 28 February 2026", "2026-02-28"],
  ["1 year after 29 feb 2028", "Wednesday 28 February 2029", "2029-02-28"],
  ["12 months after 2026-11-17", "Wednesday 17 November 2027", "2027-11-17"],
])("%s", (q, result, copy) => {
  expect(answer(q)).toMatchObject({ result, copy });
});

test.each([
  ["week number", "Week 47", "2026 · Monday 16 November to Sunday 22 November"],
  ["week number 25 dec", "Week 52", "2026 · Monday 21 December to Sunday 27 December"],
  // ISO weeks across the year boundary: 2026 has 53 weeks.
  ["week number 2027-01-01", "Week 53", "2026 · Monday 28 December to Sunday 3 January"],
  ["week number 2024-12-30", "Week 1", "2025 · Monday 30 December to Sunday 5 January"],
  ["week number of 2026-01-01", "Week 1", "2026 · Monday 29 December to Sunday 4 January"],
])("%s", (q, result, detail) => {
  expect(answer(q)).toMatchObject({ result, detail });
});

test.each([
  ["what day is 25 dec", "Friday", "Friday 25 December 2026"],
  ["what day is christmas", "Friday", "Friday 25 December 2026"],
  ["day of week 2000-01-01", "Saturday", "Saturday 1 January 2000"],
  ["what day was 1 jan 2000", "Saturday", "Saturday 1 January 2000"],
  ["what day is 29 feb 2028", "Tuesday", "Tuesday 29 February 2028"],
  // Years below 100 are not 19xx; 50 and 2050 are 2000 years (5 × 400) apart.
  ["what day is 0050-01-01", "Saturday", "Saturday 1 January 50"],
  // Day first, unless the first number cannot be a day of that month.
  ["what day is 03/04/2026", "Friday", "Friday 3 April 2026"],
  ["what day is 12/25/2026", "Friday", "Friday 25 December 2026"],
  ["day of the week for 25.12.2026", "Friday", "Friday 25 December 2026"],
])("%s", (q, result, detail) => {
  expect(answer(q)).toMatchObject({ result, detail });
});

test("unix time is the current timestamp; a timestamp is shown in the device zone", () => {
  const secs = String(Date.UTC(2026, 10, 17, 13, 32) / 1000);
  expect(answer("unix time")).toMatchObject({
    result: secs,
    copy: secs,
    detail: "Tuesday 17 November 2026, 14:32 · UTC+1",
  });
  expect(answer("epoch")?.result).toBe(secs);
  expect(answer("unix 1731800000")).toMatchObject({
    result: "Sunday 17 November 2024, 00:33 · UTC+1",
    copy: "2024-11-16T23:33:20.000Z",
  });
  expect(answer("timestamp 1731800000", { ...ctx, timeZone: "Asia/Tokyo" })?.result).toBe(
    "Sunday 17 November 2024, 08:33 · UTC+9",
  );
  expect(answer("unix 1731800000000")?.copy).toBe("2024-11-16T23:33:20.000Z");
});

test("today is the calendar day in ctx.timeZone, across daylight saving", () => {
  // 01:30 on the day Brussels moves to summer time, and 00:30 the day after.
  expect(answer("days until 30 mar", at("2026-03-29T00:30:00Z"))?.result).toBe("1 day");
  expect(answer("days until 30 mar", at("2026-03-29T22:30:00Z"))?.result).toBe("0 days");
  expect(answer("days until 2026-03-30", at("2026-03-28T12:00:00Z"))?.result).toBe("2 days");
  expect(answer("2026-03-28 + 1 day", at("2026-03-28T12:00:00Z"))?.copy).toBe("2026-03-29");
  expect(answer("2026-03-29 + 1 day", at("2026-03-28T12:00:00Z"))?.copy).toBe("2026-03-30");
});

test("southern hemisphere: Sydney is already on the next day", () => {
  const sydney = at("2026-11-17T13:32:00Z", "Australia/Sydney");
  expect(answer("days until 25 dec", sydney)?.result).toBe("37 days");
  expect(answer("today - 1 day", sydney)?.result).toBe("Tuesday 17 November 2026");
  // Daylight saving in Sydney starts on 4 October 2026.
  expect(answer("days between 2026-10-03 and 2026-10-05", sydney)?.result).toBe("2 days");
});

test("year boundary", () => {
  // 00:30 on 1 January 2027 in Brussels, still 31 December in UTC.
  const c = at("2026-12-31T23:30:00Z");
  expect(answer("days until new year", c)?.result).toBe("0 days");
  expect(answer("days since christmas", c)?.result).toBe("7 days");
  expect(answer("days until new year", at("2026-12-31T23:30:00Z", "UTC"))?.result).toBe("1 day");
});

test("leap day", () => {
  const c = at("2028-02-29T12:00:00Z");
  expect(answer("days until 29 feb", c)?.result).toBe("0 days");
  expect(answer("days until 28 feb", c)).toMatchObject({ result: "365 days", copy: "365" });
  expect(answer("1 year from today", c)?.copy).toBe("2029-02-28");
  // The next 29 February after 2026 is in 2028.
  expect(answer("days until 29 feb")?.detail).toBe("Tuesday 29 February 2028");
});

test.each([
  "days",
  "days until",
  "days until narnia",
  "days until 30 feb 2026",
  "days until 32 dec",
  "days until 2026-13-01",
  "days since tomorrowland",
  "5 days",
  "5 days from narnia",
  "week",
  "week number abc",
  "what day is it",
  "unix",
  "epoch 99999999999999",
  "2026-11-17",
  "christmas",
  "25 dec",
  "today",
  "what day is 29 feb 2027",
  "day before yesterday",
  "day before christmas",
  "day after tomorrow",
  "5 days until christmas",
  "days to weeks",
  "days of our lives",
  "days gone",
  "days between christmas",
  "days between narnia and christmas",
  "week number 2026-02-30",
  "week numbers",
  "3 weeks",
  "100 days",
  "1 year",
  "month after christmas",
  "tomorrow",
  "yesterday",
  "timestamp",
  "unix 1.5",
  "unix philosophy",
  "epoch times",
  "what day is narnia",
  "day of week",
  "days until 25",
  "christmas + 3",
  "today + 3 apples",
  "+ 3 days",
])("%j is not a date answer", (q) => {
  expect(answer(q)).toBeNull();
});
