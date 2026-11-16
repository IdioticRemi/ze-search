import { expect, test } from "vite-plus/test";
import { instantAnswer, type InstantContext } from "./index";

// Tuesday 17 November 2026, 14:32 in Brussels (UTC+1).
const ctx: InstantContext = {
  now: new Date(Date.UTC(2026, 10, 17, 13, 32)),
  timeZone: "Europe/Brussels",
  locale: "en-US",
};
const answer = (q: string, c = ctx) => {
  const a = instantAnswer(q, c);
  return a?.kind === "time" ? a : null;
};

test.each([
  ["time in tokyo", "22:32", "Tuesday 17 November · Tokyo (UTC+9) · 8 hours ahead"],
  ["tokyo time", "22:32", "Tuesday 17 November · Tokyo (UTC+9) · 8 hours ahead"],
  ["Time in Tokyo?", "22:32", "Tuesday 17 November · Tokyo (UTC+9) · 8 hours ahead"],
  ["what time is it in japan", "22:32", "Tuesday 17 November · Japan (UTC+9) · 8 hours ahead"],
  ["current time new york", "08:32", "Tuesday 17 November · New York (UTC−5) · 6 hours behind"],
  ["now in utc", "13:32", "Tuesday 17 November · UTC · 1 hour behind"],
  ["time in gmt", "13:32", "Tuesday 17 November · GMT (UTC) · 1 hour behind"],
  ["time in brussels", "14:32", "Tuesday 17 November · Brussels (UTC+1) · same time as here"],
  ["time in india", "19:02", "Tuesday 17 November · India (UTC+5:30) · 4 hours 30 minutes ahead"],
  ["time in são paulo", "10:32", "Tuesday 17 November · Sao Paulo (UTC−3) · 4 hours behind"],
  ["time in sao paulo", "10:32", "Tuesday 17 November · Sao Paulo (UTC−3) · 4 hours behind"],
  ["san francisco time", "05:32", "Tuesday 17 November · San Francisco (UTC−8) · 9 hours behind"],
  ["san juan time", "09:32", "Tuesday 17 November · San Juan (UTC−4) · 5 hours behind"],
  ["time in est", "08:32", "Tuesday 17 November · EST (UTC−5) · 6 hours behind"],
  // Southern hemisphere, in daylight saving time in November.
  ["time in sydney", "00:32", "Wednesday 18 November · Sydney (UTC+11) · 10 hours ahead"],
  ["local time auckland", "02:32", "Wednesday 18 November · Auckland (UTC+13) · 12 hours ahead"],
])("%s", (q, result, detail) => {
  expect(answer(q)).toMatchObject({ result, detail, copy: result });
});

test.each([
  ["3pm cet in tokyo", "23:00 Tokyo", "15:00 CET · same day"],
  ["15:00 brussels to new york", "09:00 New York", "15:00 Brussels · same day"],
  ["9am pst to cet", "18:00 CET", "09:00 PST · same day"],
  ["11pm brussels to tokyo", "07:00 Tokyo", "23:00 Brussels · next day"],
  ["8am tokyo to new york", "18:00 New York", "08:00 Tokyo · previous day"],
  ["15h30 brussels to london", "14:30 London", "15:30 Brussels · same day"],
  ["15h brussels to london", "14:00 London", "15:00 Brussels · same day"],
  ["3:30 pm in tokyo", "23:30 Tokyo", "15:30 your time · same day"],
  ["12am utc to cet", "01:00 CET", "00:00 UTC · same day"],
  ["12pm utc to cet", "13:00 CET", "12:00 UTC · same day"],
])("%s", (q, result, detail) => {
  expect(answer(q)).toMatchObject({ result, detail });
});

test("abbreviations follow their zone's current rules", () => {
  const summer = { ...ctx, now: new Date(Date.UTC(2026, 6, 1, 12)) };
  // In July, "est" and "cet" are New York and Brussels summer time.
  expect(answer("time in est", summer)?.result).toBe("08:00");
  expect(answer("time in edt", summer)?.result).toBe("08:00");
  expect(answer("12:00 utc to cet", summer)?.result).toBe("14:00 CET");
});

test("the daylight-saving change in Brussels (29 March 2026, 01:00 UTC)", () => {
  const before = { ...ctx, now: new Date(Date.UTC(2026, 2, 29, 0, 30)) };
  const after = { ...ctx, now: new Date(Date.UTC(2026, 2, 29, 1, 30)) };
  expect(answer("time in brussels", before)?.detail).toContain("UTC+1");
  expect(answer("time in brussels", after)).toMatchObject({ result: "03:30" });
  expect(answer("time in brussels", after)?.detail).toContain("UTC+2");
  // 03:00 on the change day is summer time already.
  expect(answer("3am brussels to utc", before)?.result).toBe("01:00 UTC");
  expect(answer("1am brussels to utc", before)?.result).toBe("00:00 UTC");
});

test("across the year boundary", () => {
  const nye = { ...ctx, now: new Date(Date.UTC(2026, 11, 31, 20)) };
  expect(answer("time in tokyo", nye)).toMatchObject({
    result: "05:00",
    detail: "Friday 1 January · Tokyo (UTC+9) · 8 hours ahead",
  });
});

test("works the same from another device zone", () => {
  const tokyo = { ...ctx, timeZone: "Asia/Tokyo" };
  expect(answer("time in brussels", tokyo)?.detail).toBe(
    "Tuesday 17 November · Brussels (UTC+1) · 8 hours behind",
  );
  expect(answer("3pm in brussels", tokyo)?.result).toBe("07:00 Brussels");
});

test.each([
  "time",
  "time in",
  "time in narnia",
  "narnia time",
  "bed time",
  "screen time",
  "prime time",
  "time management",
  "time zone",
  "easter time",
  "wake time",
  "christmas time",
  "3 tokyo",
  "15 brussels to tokyo",
  "25:00 brussels to tokyo",
  "13pm cet to utc",
  "15:75 cet to utc",
  "3pm narnia to tokyo",
  "3pm cet to narnia",
  "3pm",
  "9am pst",
  "9am pst to",
  "noon tokyo",
  "time travel",
  "time after time",
  "time out",
  "father time",
  "half time",
  "lunch time",
  "time in 3",
  "15:00",
  "turkey time in the oven",
])("%j is not a time answer", (q) => {
  expect(answer(q)).toBeNull();
});
