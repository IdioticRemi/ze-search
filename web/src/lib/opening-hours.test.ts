import { expect, test } from "vite-plus/test";
import { openingHours, parseOpeningHours } from "./opening-hours";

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
});
