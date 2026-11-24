import { Link } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import type { Result } from "../gen/api";
import { useMapsTarget } from "../lib/device";
import type { SearchLanguage } from "../lib/languages";
import { categoryLabel, mapLinks } from "../lib/map-links";
import { linkProps } from "../lib/links";
import { openingHours } from "../lib/opening-hours";
import { formatDistance } from "../lib/distance";
import { HomeAreaHint, PlaceItem } from "./places";

export function PlacesCard({
  q,
  lang,
  places,
  pending,
  newTab,
  hint,
}: {
  q: string;
  lang?: SearchLanguage;
  places: Result[];
  pending: boolean;
  newTab: boolean;
  hint?: string;
}) {
  return (
    <section
      aria-label="Places"
      className="h-56 min-w-0 rounded-xl border border-line bg-surface p-4"
    >
      <header className="mb-1 flex items-center justify-between gap-2 text-sm">
        <h2 className="font-medium text-fg">Places</h2>
        <Link
          to="/search"
          search={{ q, type: "maps", lang }}
          className="inline-flex min-h-11 items-center text-link hover:underline"
        >
          More places
        </Link>
      </header>
      {hint === "home_area_required" ? (
        <HomeAreaHint />
      ) : pending ? (
        <div aria-label="Finding places" className="space-y-3 pt-2 motion-safe:animate-pulse">
          {[0, 1, 2].map((n) => (
            <div key={n} className="h-8 rounded bg-raised" />
          ))}
        </div>
      ) : places.length === 1 ? (
        <PlaceItem result={places[0]} newTab={newTab} compact />
      ) : (
        <div>
          {places.map((place) => (
            <CompactPlace key={place.id} result={place} newTab={newTab} />
          ))}
        </div>
      )}
    </section>
  );
}

function CompactPlace({ result, newTab }: { result: Result; newTab: boolean }) {
  const target = useMapsTarget();
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const timer = setInterval(() => setNow(new Date()), 60_000);
    return () => clearInterval(timer);
  }, []);
  const place = result.place!;
  const status = place.openingHours
    ? openingHours(place.openingHours, now, -now.getTimezoneOffset(), place.lon)?.status
    : undefined;
  const address = place.address?.split(",").slice(0, 2).join(",");
  return (
    <a
      href={mapLinks(result.title, place)[target]}
      {...linkProps(newTab)}
      className="flex min-h-11 min-w-0 items-center gap-1.5 rounded-lg text-sm hover:bg-hover focus-visible:outline-link"
    >
      <span className="max-w-[45%] shrink-0 truncate font-medium text-link">{result.title}</span>
      <span className="min-w-0 truncate text-xs text-muted">
        {[categoryLabel(place.category), formatDistance(place.distanceM), address]
          .filter(Boolean)
          .join(" · ")}
      </span>
      {status && <span className="ml-auto shrink-0 text-xs text-muted">{status}</span>}
    </a>
  );
}
