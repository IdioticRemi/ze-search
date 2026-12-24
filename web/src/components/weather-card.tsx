import { Link } from "@tanstack/react-router";
import {
  Cloud,
  CloudDrizzle,
  CloudFog,
  CloudHail,
  CloudLightning,
  CloudMoon,
  CloudRain,
  CloudSnow,
  CloudSun,
  Droplet,
  Moon,
  Sun,
  type LucideIcon,
  type LucideProps,
} from "lucide-react";
import { createElement } from "react";
import type { Weather } from "../gen/api";
import { offsetMinutes } from "../lib/instant/dates";
import { conditionLabel, type WeatherView, type WeatherWhen } from "../lib/instant/weather";

const SOURCE = "https://open-meteo.com/";
const LICENCE = "https://creativecommons.org/licenses/by/4.0/";

function conditionIcon(code: number, isDay: boolean): LucideIcon {
  if (code <= 1) return isDay ? Sun : Moon;
  if (code === 2) return isDay ? CloudSun : CloudMoon;
  if (code === 45 || code === 48) return CloudFog;
  if (code >= 51 && code <= 57) return CloudDrizzle;
  if ((code >= 61 && code <= 67) || (code >= 80 && code <= 82)) return CloudRain;
  if ((code >= 71 && code <= 77) || code === 85 || code === 86) return CloudSnow;
  if (code === 96 || code === 99) return CloudHail;
  if (code === 95) return CloudLightning;
  return Cloud;
}

/** Decorative: the condition is always written next to it. */
function ConditionIcon({ code, isDay, ...props }: { code: number; isDay: boolean } & LucideProps) {
  return createElement(conditionIcon(code, isDay), { "aria-hidden": true, ...props });
}

const frame = "rounded-xl border border-line bg-surface px-5 py-4";

/** The forecast for the home area. Times are the home area's, in the device's format. */
export function WeatherCard({
  forecast: f,
  view,
  when,
  locale,
  deviceZone,
}: {
  forecast: Weather;
  view: WeatherView;
  when: WeatherWhen;
  locale: string;
  deviceZone: string;
}) {
  const { day, hours } = view;
  const degrees = (t: number) => `${Math.round(t)}°`;
  const unit = f.imperial ? "F" : "C";
  // Formatters are slow to create, so the hours share them.
  const formatter = (options: Intl.DateTimeFormatOptions) => {
    const inZone = new Intl.DateTimeFormat(locale, { ...options, timeZone: f.timeZone });
    return (t: number) => inZone.format(t * 1000);
  };
  const time = formatter({ hour: "numeric", minute: "2-digit" });
  const wholeHour = formatter({ hour: "numeric" });
  const date = formatter({ weekday: "long", day: "numeric", month: "long" });
  // Some zones are half an hour off, and so are their hours.
  const hour = (t: number) =>
    offsetMinutes(t * 1000, f.timeZone) % 60 === 0 && t % 3600 === 0 ? wholeHour(t) : time(t);
  const amount = new Intl.NumberFormat(locale, { maximumFractionDigits: f.imperial ? 2 : 1 });

  const precipitation = amount.format(day.precipitation);

  const now = when === "today";
  const code = now ? f.current.code : day.code;
  const elsewhere =
    offsetMinutes(f.now * 1000, f.timeZone) !== offsetMinutes(f.now * 1000, deviceZone);
  const rain = [
    day.rainChance !== undefined && `${day.rainChance}% chance of rain or snow`,
    precipitation !== amount.format(0) && `${precipitation} ${f.imperial ? "in" : "mm"} expected`,
  ].filter(Boolean);

  return (
    <section aria-label="Weather" className={frame}>
      <h2 className="text-sm break-words text-fg-soft">
        <span className="font-medium text-fg">{f.area}</span>
        <span aria-hidden> · </span>
        {now ? "Now" : "Tomorrow"}
        {!now && `, ${date(day.time + 12 * 3600)}`}
      </h2>
      <div className="mt-1 flex flex-wrap items-center gap-x-6 gap-y-2">
        <p className="flex items-center gap-3">
          <ConditionIcon
            code={code}
            isDay={now ? f.current.isDay : true}
            className="size-9 shrink-0 text-fg-soft"
            strokeWidth={1.5}
          />
          {now && (
            <span className="text-[2rem] leading-10 font-semibold text-fg tabular-nums">
              {degrees(f.current.temperature)}
              {unit}
            </span>
          )}{" "}
          <span className={now ? "text-fg" : "text-lg font-semibold text-fg"}>
            {conditionLabel(code)}
          </span>
        </p>
        <p className="text-sm text-fg-soft tabular-nums">
          High{" "}
          <span className="font-medium text-fg">
            {degrees(day.high)}
            {unit}
          </span>
          <span aria-hidden> · </span>
          <span className="sr-only">, </span>
          Low{" "}
          <span className="font-medium text-fg">
            {degrees(day.low)}
            {unit}
          </span>
          {rain.length > 0 && <span className="block">{rain.join(", ")}</span>}
        </p>
      </div>
      {/* Focusable, so that the keyboard can scroll it. Positioned, so that it also clips the
          screen reader texts, which are absolute and would widen the page. */}
      <div
        role="region"
        tabIndex={0}
        aria-label={now ? "Next 12 hours" : "Hour by hour"}
        className="relative -mx-5 mt-3 overflow-x-auto overscroll-x-contain px-5 pb-1 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-link"
      >
        <ol className="flex min-w-max">
          {hours.map((h) => {
            return (
              <li
                key={h.time}
                className="flex min-w-13 shrink-0 flex-col items-center gap-1 px-1 text-center text-sm tabular-nums"
              >
                <span className="text-xs whitespace-nowrap text-muted">{hour(h.time)}</span>
                <ConditionIcon
                  code={h.code}
                  isDay={h.isDay}
                  className="size-5 text-fg-soft"
                  strokeWidth={1.75}
                />
                <span className="sr-only">{conditionLabel(h.code)}</span>{" "}
                <span className="font-medium text-fg">{degrees(h.temperature)}</span>{" "}
                {h.rainChance !== undefined && (
                  <span className="flex items-center gap-0.5 text-xs text-muted">
                    <Droplet aria-hidden className="size-3" />
                    <span className="sr-only">Chance of rain or snow </span>
                    {h.rainChance}%
                  </span>
                )}
              </li>
            );
          })}
        </ol>
      </div>
      <p className="mt-2 text-sm break-words text-fg-soft tabular-nums">
        {day.sunrise && day.sunset ? (
          <>
            Sunrise {time(day.sunrise)}
            <span aria-hidden> · </span>
            <span className="sr-only">, </span>
            Sunset {time(day.sunset)}
          </>
        ) : (
          "No sunrise or sunset"
        )}
        {elsewhere && ` (local time in ${f.area})`}
      </p>
      <p className="mt-2 text-xs text-muted">
        <a href={SOURCE} rel="noreferrer" className="underline underline-offset-2 hover:text-fg">
          Weather data by Open-Meteo.com
        </a>
        ,{" "}
        <a href={LICENCE} rel="noreferrer" className="underline underline-offset-2 hover:text-fg">
          CC BY 4.0
        </a>
        <span aria-hidden> · </span>
        <span className="sr-only">, </span>
        Updated {time(f.current.time)}
      </p>
    </section>
  );
}

/** One line instead of a forecast. */
export function WeatherNote({
  reason,
  retrying = false,
  onRetry,
}: {
  reason: "home" | "unavailable";
  retrying?: boolean;
  onRetry?: () => void;
}) {
  return (
    <p role="status" className="text-sm text-muted">
      {reason === "home" ? (
        <>
          Set a{" "}
          <Link to="/settings" hash="search" className="text-link hover:underline">
            home area
          </Link>{" "}
          to see its weather here.
        </>
      ) : (
        <>
          The weather is unavailable right now.{" "}
          {onRetry && (
            <button
              type="button"
              onClick={retrying ? undefined : onRetry}
              className="text-link hover:underline pointer-coarse:min-h-11"
            >
              {retrying ? "Trying…" : "Try again"}
            </button>
          )}
        </>
      )}
    </p>
  );
}

/** Holds the card's place, so that results don't jump when the forecast arrives. */
export function WeatherSkeleton() {
  return (
    <section aria-label="Weather" aria-busy className={`h-[19.5rem] sm:h-[15.625rem] ${frame}`}>
      <span className="sr-only">Loading the weather…</span>
      <div aria-hidden className="space-y-4 motion-safe:animate-pulse">
        <div className="h-4 w-32 rounded bg-raised" />
        <div className="h-10 w-56 max-w-full rounded bg-raised" />
        <div className="h-24 rounded bg-raised" />
        <div className="h-4 w-48 max-w-full rounded bg-raised" />
      </div>
    </section>
  );
}
