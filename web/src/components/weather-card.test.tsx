// @vitest-environment jsdom
import { renderToStaticMarkup } from "react-dom/server";
import { expect, test } from "vite-plus/test";
import type { Weather } from "../gen/api";
import type { WeatherWhen } from "../lib/instant/weather";
import { sampleWeather } from "../lib/weather-sample";
import { WeatherCard } from "./weather-card";

const FIRST = new Date("2026-12-22T23:00Z");
const NOW = new Date("2026-12-23T14:20Z");

function text(when: WeatherWhen, overrides?: Partial<Weather>, deviceZone = "Europe/Brussels") {
  const el = document.createElement("div");
  el.innerHTML = renderToStaticMarkup(
    <WeatherCard
      forecast={sampleWeather(FIRST, NOW, overrides)}
      when={when}
      locale="en-GB"
      deviceZone={deviceZone}
    />,
  );
  return el.textContent.replace(/\s+/g, " ");
}

test("today has current conditions, the day's range, sun times and the credit", () => {
  const card = text("today");
  expect(card).toContain("Ghent · Now");
  expect(card).toContain("9°C Partly cloudy");
  expect(card).toContain("High 12°C · , Low 4°C");
  expect(card).toContain("10% chance of rain or snow");
  expect(card).toContain("Sunrise 8:00 · , Sunset 17:30");
  expect(card).not.toContain("local time");
  expect(card).toContain("Open-Meteo.com, CC BY 4.0 · , Updated 15:10");
});

test("tomorrow has that day's conditions and date, not the current ones", () => {
  const card = text("tomorrow");
  expect(card).toContain("Tomorrow, Thursday 24 December");
  expect(card).toContain("Rain");
  expect(card).toContain("85% chance of rain or snow, 5.2 mm expected");
  expect(card).not.toContain("9°C Partly cloudy");
});

test("units, the zone and missing values come from the forecast", () => {
  const { days } = sampleWeather(FIRST, NOW);
  const polar = days.map((d) => ({
    ...d,
    precipitation: 0.254,
    rainChance: undefined,
    sunrise: undefined,
    sunset: undefined,
  }));
  const card = text("today", { imperial: true, days: polar }, "America/New_York");
  expect(card).toContain("9°F");
  expect(card).toContain("0.25 in expected");
  expect(card).toContain("No sunrise or sunset (local time in Ghent)");
  expect(text("today", { timeZone: "Mars/Olympus" })).toBe("The weather is unavailable right now.");
});
