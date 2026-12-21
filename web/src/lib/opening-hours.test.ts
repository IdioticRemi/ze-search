import { expect, test } from "vite-plus/test";
import {
  hoursAt,
  openingHours,
  parseOpenAt,
  parseOpeningHours,
  weeklyOpeningHours,
} from "./opening-hours";

// 2026-11-16 is a Monday. Times are wall-clock at the venue: no offset or longitude.
test.each([
  ["Mo-Fr 08:00-20:00", "2026-11-16T19:30", "open", "Mon 08:00–20:00"],
  ["Mo-Fr 08:00-19:30", "2026-11-16T19:30", "closed", "Mon 08:00–19:30"],
  ["Mo-Fr 08:00-19:30", "2026-11-16T08:00", "open", "Mon 08:00–19:30"],
  [undefined, "2026-11-16T19:30", "unknown", undefined],
  ["", "2026-11-16T19:30", "unknown", undefined],
  ["Mo-Fr 08:00-20:00; PH off", "2026-11-16T19:30", "unknown", undefined],
  ["Mo-Fr 08:00-20:00; PH closed", "2026-11-16T19:30", "unknown", undefined],
  ["Jan-Mar Mo-Fr 08:00-20:00", "2026-11-16T19:30", "unknown", undefined],
  ['Mo 09:00-18:00 "by appointment"', "2026-11-16T10:00", "unknown", undefined],
  ["Fr 18:00-02:00", "2026-11-20T23:30", "open", "Fri 18:00–02:00"],
  ["Fr 18:00-02:00", "2026-11-21T01:59", "open", "Sat 00:00–02:00"],
  ["Fr 18:00-02:00", "2026-11-21T02:00", "closed", "Sat 00:00–02:00"],
  ["Su 22:00-03:00", "2026-11-23T02:30", "open", "Mon 00:00–03:00"],
  ["Su 22:00-03:00", "2026-11-22T21:59", "closed", "Sun 22:00–03:00"],
  ["Mo 18:00-02:00,20:00-04:00", "2026-11-16T21:00", "open", "Mon 18:00–04:00"],
  ["Mo 18:00-02:00,20:00-04:00", "2026-11-17T03:00", "open", "Tue 00:00–04:00"],
  ["Mo 08:00-24:00; Tu 00:00-12:00", "2026-11-16T19:30", "open", "Mon 08:00–24:00"],
  ["Mo-Fr 09:00-12:00,13:00-18:00", "2026-11-16T12:30", "closed", "Mon 09:00–12:00, 13:00–18:00"],
  ["Mo-Fr 09:00-12:00,13:00-18:00", "2026-11-16T13:00", "open", "Mon 09:00–12:00, 13:00–18:00"],
  ["24/7", "2026-11-16T03:00", "open", "Mon open 24 hours"],
  ["Mo-Sa 09:00-18:00; Su off", "2026-11-22T12:00", "closed", "Sun closed"],
  ["Mo-Fr 09:00-18:00", "2028-02-29T10:00", "open", "Tue 09:00–18:00"],
] as const)("%s at %s is %s", (raw, value, status, text) => {
  expect(hoursAt(raw, parseOpenAt(value)!)).toEqual({ status, text });
});

test.each([
  ["2026-11-16T19:30", 1, 1170],
  ["2028-02-29T00:00", 2, 0],
  ["2000-02-29T23:59", 2, 1439],
  ["2026-11-22T12:00", 0, 720],
  ["2027-01-01T00:00", 5, 0],
] as const)("openAt %s is weekday %i minute %i", (value, weekday, minute) => {
  expect(parseOpenAt(value)).toMatchObject({ weekday, minute });
});

test.each([
  undefined,
  "",
  "2026-11-16",
  "2026-11-16T19:30Z",
  "2026-11-16T19:30+01:00",
  "2026-11-16T19:30:00",
  "2026-11-16 19:30",
  "2026-02-29T10:00",
  "1900-02-29T10:00",
  "2026-04-31T10:00",
  "2026-13-01T10:00",
  "2026-00-10T10:00",
  "2026-11-00T10:00",
  "2026-11-16T24:00",
  "2026-11-16T19:60",
  "0000-01-01T10:00",
])("invalid openAt %s is ignored", (value) => {
  expect(parseOpenAt(value)).toBeNull();
});

test.each([
  ["Mo-Sa 11:00-18:00", "2026-11-16T12:00:00Z", 60, 3, "Open · closes 18:00"],
  [
    "Mo,Th,Fr 07:00-18:00; Sa 07:00-17:00; Su 07:00-14:00; Tu,We off",
    "2026-11-17T12:00:00Z",
    60,
    3,
    "Closed · opens Thu 07:00",
  ],
  ["24/7", "2026-11-16T12:00:00Z", 60, 3, "Open 24 hours"],
  ["Mo-Fr 09:00-12:00,13:00-18:00", "2026-11-16T11:30:00Z", 60, 3, "Closed · opens 13:00"],
  ["Fr 18:00-02:00", "2026-11-20T23:30:00Z", 60, 3, "Open · closes 02:00"],
  ["Fr 18:00-02:00", "2026-11-21T00:30:00Z", 60, 3, "Open · closes 02:00"],
  ["Mo-Fr 09:00-18:00; PH off", "2026-11-16T12:00:00Z", 60, 3, "Open · closes 18:00"],
  ["Mo-Fr 09:00-18:00; PH closed", "2026-11-16T12:00:00Z", 60, 3, "Open · closes 18:00"],
  ["Mo-Fr 09:00-18:00; Mo closed", "2026-11-16T12:00:00Z", 60, 3, "Closed · opens Tue 09:00"],
  ["Mo 09:00-18:00", "2026-11-16T06:00:00Z", 60, 3, "Closed · opens 09:00"],
  ["off", "2026-11-16T12:00:00Z", 60, 3, "Closed today"],
  ["Mo-Su 00:00-24:00", "2026-11-16T12:00:00Z", 60, 3, "Open 24 hours"],
  ["Mo 07:00-18:00", "2026-11-16T12:00:00Z", 60, 120, "Mon 07:00–18:00"],
  ["Mo 07:00-18:00", "2026-11-16T12:00:00Z", 60, -120, "Mon 07:00–18:00"],
  ["Mo 09:00-18:00; Tu off", "2026-11-16T20:00:00Z", 0, 140, "Tue closed"],
  ["Fr 18:00-02:00; Sa off", "2026-11-21T00:30:00Z", 0, 0, "Closed · opens Fri 18:00"],
  ["24/7; Mo off", "2026-11-16T12:00:00Z", 0, 0, "Closed · opens Tue 00:00"],
  ["Sa-Mo 09:00-18:00", "2026-11-16T12:00:00Z", 60, 3, "Open · closes 18:00"],
] as const)("%s at %s", (raw, now, offset, lon, text) => {
  expect(openingHours(raw, new Date(now), offset, lon)?.text).toBe(text);
});

test.each([
  "",
  "PH 09:00-18:00",
  "SH off",
  "Jan-Mar Mo-Fr 09:00-18:00",
  "week 20 09:00-18:00",
  "2026 Nov 16 off",
  "Mo sunrise-sunset",
  'Mo 09:00-18:00 "appointment"',
  "Mo 09:00-18:00 || closed",
  "Mo 25:00-26:00",
  "Mo 09:60-18:00",
  "Mo 09:00-09:00",
  "Tu-Fr 08:30-18:00, Sa 08:00-18:00, Su 08:00-13:00",
])("unsupported %s is never partially interpreted", (raw) => {
  expect(parseOpeningHours(raw)).toBeNull();
  expect(weeklyOpeningHours(raw)).toBeNull();
});

test("weeklyOpeningHours formats Mon-Sun schedule, today highlight, and public holiday note", () => {
  const monday = new Date("2026-11-16T12:00:00Z");
  const weekly = weeklyOpeningHours(
    "Mo-Fr 08:00-18:00; Sa 09:00-13:00; Su off; PH off",
    monday,
    60,
    3.72,
  )!;
  expect(weekly.publicHolidayNote).toBe("Closed on public holidays");
  expect(weekly.days.map((d) => [d.label, d.text, d.today])).toEqual([
    ["Mon", "08:00–18:00", true],
    ["Tue", "08:00–18:00", false],
    ["Wed", "08:00–18:00", false],
    ["Thu", "08:00–18:00", false],
    ["Fri", "08:00–18:00", false],
    ["Sat", "09:00–13:00", false],
    ["Sun", "Closed", false],
  ]);

  // Far-away longitude omits today highlight instead of guessing.
  const far = weeklyOpeningHours("Mo-Fr 08:00-18:00", monday, 60, 120)!;
  expect(far.days.every((d) => !d.today)).toBe(true);
  expect(far.publicHolidayNote).toBeUndefined();
});

test("weeklyOpeningHours distinguishes overnight spills from separate midnight ranges", () => {
  expect(weeklyOpeningHours("24/7")!.days.every((d) => d.text === "Open 24 hours")).toBe(true);
  const overnight = weeklyOpeningHours("Fr 18:00-02:00")!;
  expect(overnight.days.find((d) => d.label === "Fri")?.text).toBe("18:00–02:00");
  expect(overnight.days.find((d) => d.label === "Sat")?.text).toBe("00:00–02:00 (from Fri)");
  expect(overnight.days.find((d) => d.label === "Sun")?.text).toBe("Closed");

  const replaced = weeklyOpeningHours("Fr 18:00-02:00; Sa off")!;
  expect(replaced.days.find((d) => d.label === "Fri")?.text).toBe("18:00–24:00");
  expect(replaced.days.find((d) => d.label === "Sat")?.text).toBe("Closed");

  const separate = weeklyOpeningHours("Mo 18:00-24:00; Tu 00:00-08:00")!;
  expect(separate.days.find((d) => d.label === "Mon")?.text).toBe("18:00–24:00");
  expect(separate.days.find((d) => d.label === "Tue")?.text).toBe("00:00–08:00");

  // Later rule on Sa replaces Friday's spill, matching parseOpeningHours and hoursAt.
  const touching = weeklyOpeningHours("Fr 22:00-06:00; Sa 06:00-12:00")!;
  expect(touching.days.find((d) => d.label === "Fri")?.text).toBe("22:00–24:00");
  expect(touching.days.find((d) => d.label === "Sat")?.text).toBe("06:00–12:00");

  // Consecutive overnight days show both continuation and own range.
  const consecutive = weeklyOpeningHours("Fr-Sa 18:00-02:00")!;
  expect(consecutive.days.find((d) => d.label === "Sat")?.text).toBe(
    "00:00–02:00 (from Fri), 18:00–02:00",
  );

  // Replacement rule on Fr does not absorb the surviving spill from the earlier rule.
  const overridden = weeklyOpeningHours("Fr 18:00-02:00; Fr 20:00-24:00")!;
  expect(overridden.days.find((d) => d.label === "Fri")?.text).toBe("20:00–24:00");
  expect(overridden.days.find((d) => d.label === "Sat")?.text).toBe("00:00–02:00");
});
