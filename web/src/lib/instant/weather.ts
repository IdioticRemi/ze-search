import type { Weather, WeatherDay, WeatherHour } from "../../gen/api";
import { daysBetween, zonedParts } from "./dates";

export type WeatherWhen = "today" | "tomorrow";

const set = (...phrases: string[]) => new Set(phrases);

/** English, French, Dutch and German, like the currency names. */
const DAYS: Record<WeatherWhen, Set<string>> = {
  today: set("today", "today's", "now", "aujourd'hui", "maintenant", "vandaag", "nu", "heute"),
  tomorrow: set("tomorrow", "tomorrow's", "demain", "morgen"),
};
const BEFORE_DAY = set("for", "pour", "voor", "für");

const WEATHER = set(
  "weather",
  "the weather",
  "weather forecast",
  "what's the weather",
  "what is the weather",
  "what's the weather like",
  "what is the weather like",
  "how's the weather",
  "how is the weather",
  "what will the weather be",
  "what will the weather be like",
  "météo",
  "meteo",
  "la météo",
  "la meteo",
  "prévisions météo",
  "prévision météo",
  "quel temps fait-il",
  "quel temps fera-t-il",
  "weer",
  "het weer",
  "weerbericht",
  "weersverwachting",
  "weersvoorspelling",
  "wat voor weer is het",
  "wat voor weer wordt het",
  "hoe is het weer",
  "hoe wordt het weer",
  "wetter",
  "das wetter",
  "wetterbericht",
  "wettervorhersage",
  "wie ist das wetter",
  "wie wird das wetter",
);

/** "rain" alone is a word or a song, so these need a day. */
const RAIN = set("rain", "pluie", "regen");

const RAIN_QUESTIONS = set(
  "rain forecast",
  "chance of rain",
  "is it raining",
  "is it going to rain",
  "will it rain",
  "va-t-il pleuvoir",
  "est-ce qu'il va pleuvoir",
  "pleut-il",
  "gaat het regenen",
  "regent het",
  "regnet es",
  "wird es regnen",
);

/**
 * Which day's weather a normalised query asks for, or null. The whole query
 * has to match: one that names a place ("weather paris") would otherwise get
 * the weather of the home area.
 */
export function weatherQuery(q: string): WeatherWhen | null {
  const words = q.normalize("NFC").toLowerCase().replace(/’/g, "'").split(" ");
  let when: WeatherWhen | null = null;
  const at = words.findIndex((w) => DAYS.today.has(w) || DAYS.tomorrow.has(w));
  if (at >= 0) {
    when = DAYS.today.has(words[at]) ? "today" : "tomorrow";
    const from = at > 0 && BEFORE_DAY.has(words[at - 1]) ? at - 1 : at;
    words.splice(from, at - from + 1);
  }
  const rest = words.join(" ");
  if (WEATHER.has(rest) || RAIN_QUESTIONS.has(rest)) return when ?? "today";
  return when && RAIN.has(rest) ? when : null;
}

const HOUR = 3600;

export type WeatherView = { day: WeatherDay; hours: WeatherHour[] };

/**
 * The day to show and its hours: the next 12 for today, all of them for
 * tomorrow. Null if the forecast doesn't reach that far, or if this browser
 * doesn't know its zone. Days are those of the home area, whatever the zone of
 * the device.
 */
export function weatherView(f: Weather, when: WeatherWhen): WeatherView | null {
  try {
    zonedParts(0, f.timeZone);
  } catch (e) {
    if (e instanceof RangeError) return null;
    throw e;
  }
  const date = (t: number) => zonedParts(t * 1000, f.timeZone);
  const today = date(f.now);
  const wanted = when === "today" ? 0 : 1;
  const inDays = (t: number) => daysBetween(today, date(t));
  // Noon, because a day's start is an hour off across a daylight-saving change.
  const day = f.days.find((d) => inDays(d.time + 12 * HOUR) === wanted);
  const hours =
    when === "today"
      ? f.hours.filter((h) => h.time > f.now).slice(0, 12)
      : f.hours.filter((h) => inDays(h.time) === wanted);
  return day && hours.length > 0 ? { day, hours } : null;
}

const CONDITIONS: Record<number, string> = {
  0: "Clear",
  1: "Mostly clear",
  2: "Partly cloudy",
  3: "Overcast",
  45: "Fog",
  48: "Freezing fog",
  51: "Light drizzle",
  53: "Drizzle",
  55: "Heavy drizzle",
  56: "Light freezing drizzle",
  57: "Freezing drizzle",
  61: "Light rain",
  63: "Rain",
  65: "Heavy rain",
  66: "Light freezing rain",
  67: "Freezing rain",
  71: "Light snow",
  73: "Snow",
  75: "Heavy snow",
  77: "Snow grains",
  80: "Light showers",
  81: "Showers",
  82: "Heavy showers",
  85: "Light snow showers",
  86: "Heavy snow showers",
  95: "Thunderstorm",
  96: "Thunderstorm with hail",
  99: "Thunderstorm with heavy hail",
};

/** The name of a WMO weather interpretation code, as Open-Meteo uses them. */
export const conditionLabel = (code: number) => CONDITIONS[code] ?? "Unknown conditions";
