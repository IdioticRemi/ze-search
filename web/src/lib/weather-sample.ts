import type { Weather } from "../gen/api.ts";

const HOUR = 3600;
const CODES = [0, 1, 2, 3, 61, 63, 80, 95, 71, 45, 2, 0];

/**
 * A made-up forecast for tests and screenshots. Like Open-Meteo's, its days
 * are 24 hours apart, so they start an hour off after a daylight-saving change.
 * firstDay is midnight of the first day in the forecast's zone.
 */
export function sampleWeather(
  firstDay: Date,
  now: Date,
  overrides: Partial<Weather> = {},
): Weather {
  const start = firstDay.getTime() / 1000;
  return {
    area: "Ghent",
    timeZone: "Europe/Brussels",
    imperial: false,
    now: now.getTime() / 1000,
    current: { time: now.getTime() / 1000 - 600, temperature: 8.8, code: 2, isDay: true },
    hours: Array.from({ length: 72 }, (_, i) => ({
      time: start + i * HOUR,
      temperature: 8 + 4 * Math.sin(((i - 9) / 12) * Math.PI),
      code: CODES[i % CODES.length],
      isDay: i % 24 >= 8 && i % 24 < 18,
      rainChance: (i * 7) % 101,
    })),
    days: [0, 1, 2].map((i) => ({
      time: start + i * 24 * HOUR,
      code: [2, 63, 71][i],
      high: 12.4 + i,
      low: 3.6 - i,
      rainChance: [10, 85, 40][i],
      precipitation: [0, 5.2, 1.1][i],
      sunrise: start + i * 24 * HOUR + 8 * HOUR,
      sunset: start + i * 24 * HOUR + 17.5 * HOUR,
    })),
    ...overrides,
  };
}
