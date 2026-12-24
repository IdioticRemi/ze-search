import { expect, test } from "vite-plus/test";
import { sampleWeather } from "../weather-sample";
import { zonedParts } from "./dates";
import { definitionCandidate, weatherCandidate } from "./index";
import { weatherView } from "./weather";

test.each([
  ["weather", "today"],
  ["  Weather? ", "today"],
  ["weather today", "today"],
  ["today's weather", "today"],
  ["what’s the weather like today?", "today"],
  ["rain today", "today"],
  ["is it raining?", "today"],
  ["regnet es?", "today"],
  ["weather tomorrow", "tomorrow"],
  ["tomorrow's weather", "tomorrow"],
  ["weather forecast for tomorrow", "tomorrow"],
  ["will it rain tomorrow?", "tomorrow"],
  ["météo", "today"],
  ["METEO", "today"],
  ["météo aujourd’hui", "today"],
  ["météo demain", "tomorrow"],
  ["quel temps fera-t-il demain ?", "tomorrow"],
  ["pluie demain", "tomorrow"],
  ["weer", "today"],
  ["weer morgen", "tomorrow"],
  ["gaat het morgen regenen", "tomorrow"],
  ["regen vandaag", "today"],
  ["Wetter heute", "today"],
  ["wetter für morgen", "tomorrow"],
  ["regnet es heute?", "today"],
])("%j asks for the weather of %s", (q, when) => {
  expect(weatherCandidate(q)).toBe(when);
});

test.each([
  "",
  "today",
  "rain",
  "rain man",
  "weather paris",
  "weather paris tomorrow",
  "weather in ghent",
  "rain today in london",
  "weather today tomorrow",
  "wetter heute morgen", // this morning
  "weather for",
  "weather widget react",
  "!w weather",
  "weather !w",
  "define weather",
  "weather definition",
  "weather meaning",
])("%j gets no weather", (q) => {
  expect(weatherCandidate(q)).toBeNull();
});

test("the dictionary keeps its own queries", () => {
  expect(definitionCandidate("define weather")).toBe("weather");
  expect(definitionCandidate("weather tomorrow")).toBeNull();
});

const clock = (t: number, zone: string) => {
  const p = zonedParts(t * 1000, zone);
  return `${p.d} ${p.h}:${String(p.min).padStart(2, "0")}`;
};

test("today has the next 12 hours, which may run past midnight", () => {
  const f = sampleWeather(new Date("2026-12-22T23:00Z"), new Date("2026-12-23T21:22Z"));
  const view = weatherView(f, "today")!;
  expect(view.day).toBe(f.days[0]);
  expect(view.hours).toHaveLength(12);
  expect(clock(view.hours[0].time, f.timeZone)).toBe("23 23:00");
  expect(clock(view.hours[11].time, f.timeZone)).toBe("24 10:00");
});

test("a forecast from before midnight moves on to the new day", () => {
  const first = new Date("2026-12-22T23:00Z");
  const before = sampleWeather(first, new Date("2026-12-23T22:59:59Z"));
  const after = sampleWeather(first, new Date("2026-12-23T23:00:00Z"));
  expect(weatherView(before, "today")!.day).toBe(before.days[0]);
  expect(weatherView(before, "tomorrow")!.day).toBe(before.days[1]);
  expect(weatherView(after, "today")!.day).toBe(after.days[1]);
  expect(weatherView(after, "tomorrow")!.day).toBe(after.days[2]);
  // Two days later there is nothing to show, rather than the wrong day.
  expect(weatherView(sampleWeather(first, new Date("2026-12-25T23:30Z")), "tomorrow")).toBeNull();
});

test.each([
  // Clocks go forward: tomorrow has no 02:00. The third day "starts" at 01:00.
  ["spring", "2027-03-26T23:00Z", "2027-03-27T12:00Z", 23, "28 0:00", "28 23:00", 28, 29],
  // Clocks go back: 02:00 comes twice. The third day "starts" at 23:00 the day before.
  ["autumn", "2026-10-23T22:00Z", "2026-10-24T12:00Z", 25, "25 0:00", "25 23:00", 25, 26],
])("the days are right when the clocks change in %s", (_, first, now, count, from, to, d1, d2) => {
  const f = sampleWeather(new Date(first), new Date(now));
  const { day, hours } = weatherView(f, "tomorrow")!;
  expect(day).toBe(f.days[1]);
  expect(hours).toHaveLength(count);
  expect(clock(hours[0].time, f.timeZone)).toBe(from);
  expect(clock(hours.at(-1)!.time, f.timeZone)).toBe(to);
  expect(zonedParts((day.time + 12 * 3600) * 1000, f.timeZone).d).toBe(d1);

  const next = sampleWeather(new Date(first), new Date(Date.parse(now) + 24 * 3600_000));
  expect(weatherView(next, "today")!.day).toBe(next.days[1]);
  expect(weatherView(next, "tomorrow")!.day).toBe(next.days[2]);
  expect(zonedParts((next.days[2].time + 12 * 3600) * 1000, f.timeZone).d).toBe(d2);
});

test("a zone that the browser doesn't know has no view, rather than an error", () => {
  const now = new Date("2026-12-23T12:00Z");
  const f = sampleWeather(new Date("2026-12-22T23:00Z"), now, { timeZone: "Mars/Olympus" });
  expect(weatherView(f, "today")).toBeNull();
});

test("days are those of a home area in another time zone", () => {
  // It is still the 23rd in Brussels, and already the 24th in Tokyo.
  const f = sampleWeather(new Date("2026-12-23T15:00Z"), new Date("2026-12-23T16:30Z"), {
    timeZone: "Asia/Tokyo",
  });
  expect(weatherView(f, "today")!.day).toBe(f.days[0]);
  const { day, hours } = weatherView(f, "tomorrow")!;
  expect(day).toBe(f.days[1]);
  expect(clock(hours[0].time, f.timeZone)).toBe("25 0:00");
  expect(hours).toHaveLength(24);
});
