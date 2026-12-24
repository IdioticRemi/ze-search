import { categoryLabel, hasCoordinates, mapLinks } from "../lib/map-links";
import { formatDistance } from "../lib/distance";
import { Menu } from "@base-ui/react/menu";
import { Link } from "@tanstack/react-router";
import { useContext, useState, useEffect, useRef, type ReactNode } from "react";
import { MapSelection } from "../lib/map-selection";
import { DirectionsQrDialog } from "./directions-qr";
import type { PlaceInfo, Result } from "../gen/api";
import { isAndroid, useMapsTarget, type MapsTarget } from "../lib/device";
import { linkProps } from "../lib/links";
import { openingHours } from "../lib/opening-hours";
import { SaveToggle } from "./save-toggle";
import { OutLink } from "./out-link";

export function HoursLine({
  place,
  now,
  offset,
  wrap = false,
}: {
  place: PlaceInfo;
  now?: Date;
  offset?: number;
  wrap?: boolean;
}) {
  const [clock, setClock] = useState(() => new Date());
  useEffect(() => {
    if (now) return;
    const timer = setInterval(() => setClock(new Date()), 60_000);
    return () => clearInterval(timer);
  }, [now]);
  if (!place.openingHours) return null;
  const instant = now ?? clock;
  const hours = openingHours(
    place.openingHours,
    instant,
    offset ?? -instant.getTimezoneOffset(),
    place.lon,
  );
  return (
    <p className={`${wrap ? "wrap-anywhere" : "truncate"} text-sm text-muted`}>
      {hours?.text ?? place.openingHours}
    </p>
  );
}

const TARGETS: { id: MapsTarget; label: string }[] = [
  { id: "device", label: "Device maps app" },
  { id: "osm", label: "OpenStreetMap" },
  { id: "google", label: "Google Maps" },
  { id: "apple", label: "Apple Maps" },
];

export function PlaceActions({
  result,
  newTab,
  extra,
}: {
  result: Result;
  newTab: boolean;
  extra?: ReactNode;
}) {
  const target = useMapsTarget();
  const [copy, setCopy] = useState("");
  const [qrOpen, setQrOpen] = useState(false);
  const menuTrigger = useRef<HTMLButtonElement>(null);
  const place = result.place!;
  const links = mapLinks(result.title, place);
  const cls =
    "inline-flex min-h-11 min-w-11 shrink-0 items-center justify-center rounded-lg px-2 text-sm text-link hover:bg-hover focus-visible:outline-link";
  return (
    <>
      <div className="flex min-w-0 flex-wrap items-center gap-0.5">
        <a
          className={cls}
          href={target === "device" ? links.device : links.directions}
          {...linkProps(newTab)}
        >
          Directions
        </a>
        {place.website && (
          <OutLink className={cls} url={place.website} newTab={newTab}>
            Website
          </OutLink>
        )}
        {place.phone && (
          <a className={cls} href={`tel:${place.phone.replace(/[^+\d]/g, "")}`}>
            Call
          </a>
        )}
        {extra}
        <Menu.Root>
          <Menu.Trigger ref={menuTrigger} className={cls}>
            Open in…
          </Menu.Trigger>
          <Menu.Portal>
            <Menu.Backdrop className="fixed inset-0 z-50" />
            <Menu.Positioner sideOffset={4} align="end" className="z-50 outline-none">
              <Menu.Popup className="max-w-[calc(100vw-2rem)] rounded-xl border border-line-strong bg-surface p-1 text-fg shadow-[var(--ze-shadow-lg)] outline-none">
                {TARGETS.filter((t) => t.id !== target && (t.id !== "device" || isAndroid())).map(
                  (t) => (
                    <Menu.Item
                      key={t.id}
                      render={<a href={links[t.id]} {...linkProps(newTab)} />}
                      className="flex min-h-11 items-center rounded-lg px-3 text-sm data-highlighted:bg-hover"
                    >
                      {t.label}
                    </Menu.Item>
                  ),
                )}
                {hasCoordinates(place) && (
                  <Menu.Item
                    className="flex min-h-11 cursor-pointer items-center rounded-lg px-3 text-sm data-highlighted:bg-hover"
                    onClick={() => setQrOpen(true)}
                  >
                    Show directions QR
                  </Menu.Item>
                )}
                <Menu.Item
                  className="flex min-h-11 cursor-pointer items-center rounded-lg px-3 text-sm data-highlighted:bg-hover"
                  onClick={() => {
                    void navigator.clipboard?.writeText(place.address || result.title).then(
                      () => setCopy("Address copied"),
                      () => setCopy("Couldn't copy address"),
                    );
                    if (!navigator.clipboard) setCopy("Couldn't copy address");
                  }}
                >
                  Copy address
                </Menu.Item>
              </Menu.Popup>
            </Menu.Positioner>
          </Menu.Portal>
        </Menu.Root>
      </div>
      {copy && (
        <p role="status" className="text-xs text-muted">
          {copy}
        </p>
      )}
      {qrOpen && (
        <DirectionsQrDialog
          name={result.title}
          url={links.directions}
          newTab={newTab}
          returnFocus={menuTrigger}
          onClose={() => setQrOpen(false)}
        />
      )}
    </>
  );
}

export function PlaceItem({
  result,
  newTab,
  compact = false,
  hours,
  nested = false,
  saveable = true,
}: {
  result: Result;
  newTab: boolean;
  compact?: boolean;
  /** Offer the save toggle (off where the row is itself a saved item). */
  saveable?: boolean;
  /** Under a section heading, so the title is one level lower. */
  nested?: boolean;
  /** Replaces the live open/closed line, e.g. with a chosen day's hours. */
  hours?: string;
}) {
  const target = useMapsTarget();
  const place = result.place!;
  const Title = nested ? "h3" : "h2";
  const map = useContext(MapSelection);
  const openDetails = map?.openDetails;
  const number = map ? map.pins.indexOf(result) + 1 : 0;
  const selected = map?.selectedId === result.id;
  return (
    <article
      data-result={compact ? undefined : ""}
      data-place={map ? result.id : undefined}
      className={
        map
          ? `relative min-w-0 scroll-mt-20 rounded-xl border py-3 pr-2 pl-12 ${selected ? "border-link/50 bg-link/8" : "border-transparent hover:bg-hover"}`
          : "min-w-0 py-2.5"
      }
    >
      {map && number > 0 && (
        <button
          type="button"
          className="group absolute top-1.5 left-0.5 grid size-11 place-items-center rounded-full"
          aria-label={`Show ${result.title} on map`}
          aria-pressed={selected}
          onClick={() => map.show(result.id)}
        >
          <span
            className={`grid size-7 place-items-center rounded-full text-sm font-semibold tabular-nums group-hover:ring-2 group-hover:ring-link/40 ${selected ? "bg-accent text-on-accent" : "bg-link text-bg"}`}
          >
            {number}
          </span>
        </button>
      )}
      <Title className={`${map ? "wrap-anywhere" : "truncate"} text-lg font-medium sm:text-xl`}>
        <a
          data-result-link={compact ? undefined : ""}
          href={mapLinks(result.title, place)[target]}
          {...linkProps(newTab)}
          className="text-link hover:underline focus-visible:underline"
        >
          {result.title}
        </a>
      </Title>
      <p
        className={`${map ? "wrap-anywhere" : "truncate"} text-[0.8125rem] leading-[1.125rem] text-muted`}
      >
        {[
          categoryLabel(place.category),
          formatDistance(place.distanceM),
          place.address === result.title ? "" : place.address,
        ]
          .filter(Boolean)
          .join(" · ")}
      </p>
      {hours === undefined ? (
        <HoursLine place={place} />
      ) : (
        hours && <p className="truncate text-sm text-muted">{hours}</p>
      )}
      <PlaceActions
        result={result}
        newTab={newTab}
        extra={
          <>
            {openDetails && (
              <button
                type="button"
                data-details-trigger=""
                className="inline-flex min-h-11 min-w-11 shrink-0 cursor-pointer items-center justify-center rounded-lg px-2 text-sm text-link hover:bg-hover focus-visible:outline-link"
                aria-label={`Details for ${result.title}`}
                aria-expanded={map?.detailsId === result.id}
                onClick={(event) => openDetails(result.id, event.currentTarget)}
              >
                Details
              </button>
            )}
            {saveable && <SaveToggle result={result} kind="place" />}
          </>
        }
      />
    </article>
  );
}

export function HomeAreaHint() {
  return (
    <p className="py-4 text-sm text-muted">
      Set a{" "}
      <Link to="/settings" hash="search" className="text-link hover:underline">
        home area
      </Link>{" "}
      to use “near me”.
    </p>
  );
}
