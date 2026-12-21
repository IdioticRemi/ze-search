import { X } from "lucide-react";
import { useEffect, useId, useRef, useState, useSyncExternalStore } from "react";
import { createPortal } from "react-dom";
import type { Result } from "../gen/api";
import { useMapsTarget } from "../lib/device";
import { formatDistance } from "../lib/distance";
import { linkProps } from "../lib/links";
import { categoryLabel, mapLinks } from "../lib/map-links";
import { weeklyOpeningHours } from "../lib/opening-hours";
import { hasNestedPopup } from "../lib/overlays";
import { HoursLine, PlaceActions } from "./places";

const DESKTOP_QUERY = "(min-width: 1024px)";

function subscribeDesktop(callback: () => void) {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return () => {};
  }
  const media = window.matchMedia(DESKTOP_QUERY);
  media.addEventListener("change", callback);
  return () => media.removeEventListener("change", callback);
}

function getDesktopSnapshot() {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return true;
  return window.matchMedia(DESKTOP_QUERY).matches;
}

function useIsDesktop() {
  return useSyncExternalStore(subscribeDesktop, getDesktopSnapshot, () => true);
}

function focusableElements(root: HTMLElement): HTMLElement[] {
  return [
    ...root.querySelectorAll<HTMLElement>(
      'a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex="-1"])',
    ),
  ].filter((el) => !el.hasAttribute("inert") && el.getClientRects().length > 0);
}

export function PlaceDetails({
  result,
  number,
  selected,
  newTab,
  hasToolbar = false,
  onClose,
  now,
  offset,
}: {
  result: Result;
  number: number;
  selected: boolean;
  newTab: boolean;
  hasToolbar?: boolean;
  onClose: () => void;
  now?: Date;
  offset?: number;
}) {
  const isDesktop = useIsDesktop();
  const target = useMapsTarget();
  const titleId = useId();
  const panelRef = useRef<HTMLDivElement>(null);
  const backdropRef = useRef<HTMLDivElement>(null);
  const closeRef = useRef<HTMLButtonElement>(null);
  const [clock, setClock] = useState(() => new Date());

  useEffect(() => {
    if (now) return;
    const timer = setInterval(() => setClock(new Date()), 60_000);
    return () => clearInterval(timer);
  }, [now]);

  // Move focus into details when opened, switched to another place, or remounted across breakpoints.
  useEffect(() => {
    closeRef.current?.focus({ preventScroll: true });
  }, [result.id, isDesktop]);

  // Lock background scroll and mark background inert for the modal mobile sheet;
  // Base UI portals and native dialogs opened afterward remain interactive.
  useEffect(() => {
    if (isDesktop) return;
    const panel = panelRef.current;
    const backdrop = backdropRef.current;
    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    const inerted = [...document.body.children].filter(
      (el): el is HTMLElement =>
        el instanceof HTMLElement &&
        !el.hasAttribute("inert") &&
        el !== backdrop &&
        !(panel && el.contains(panel)) &&
        !el.matches('[data-base-ui-portal], [role="menu"], dialog'),
    );
    for (const el of inerted) el.inert = true;
    return () => {
      document.body.style.overflow = prevOverflow;
      for (const el of inerted) el.inert = false;
    };
  }, [isDesktop]);

  // Yield Escape and Tab trapping to nested menus, popovers and the modal QR dialog.
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        if (event.defaultPrevented || hasNestedPopup()) return;
        if (isDesktop) {
          // Use event.target: SearchBox blurs on Escape before window keydown fires.
          const target =
            event.target instanceof HTMLElement
              ? event.target
              : (document.activeElement as HTMLElement | null);
          const inScope =
            !target ||
            target === document.body ||
            Boolean(panelRef.current?.contains(target)) ||
            Boolean(target.closest('[aria-label="Map of results"]'));
          if (!inScope) return;
        }
        event.preventDefault();
        onClose();
        return;
      }
      if (event.key !== "Tab" || isDesktop || hasNestedPopup()) return;
      const panel = panelRef.current;
      if (!panel) return;
      const items = focusableElements(panel);
      if (!items.length) return;
      const first = items[0];
      const last = items[items.length - 1];
      const active = document.activeElement as HTMLElement | null;
      if (event.shiftKey) {
        if (!active || active === first || !panel.contains(active)) {
          event.preventDefault();
          last.focus();
        }
      } else if (!active || active === last || !panel.contains(active)) {
        event.preventDefault();
        first.focus();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [isDesktop, onClose]);

  const place = result.place;
  const instant = now ?? clock;
  const offsetMinutes = offset ?? -instant.getTimezoneOffset();
  const weekly = place?.openingHours
    ? weeklyOpeningHours(place.openingHours, instant, offsetMinutes, place.lon)
    : null;
  if (!place) return null;

  const links = mapLinks(result.title, place);
  const meta = [categoryLabel(place.category), formatDistance(place.distanceM)]
    .filter(Boolean)
    .join(" · ");
  const address = place.address && place.address !== result.title ? place.address : "";
  const phoneHref = place.phone ? `tel:${place.phone.replace(/[^+\d]/g, "")}` : "";
  const hasDetailsList = Boolean(address || place.phone || place.website || place.openingHours);

  const panel = (
    <div
      ref={panelRef}
      role="dialog"
      aria-modal={isDesktop ? "false" : "true"}
      aria-labelledby={titleId}
      data-place-details={result.id}
      className={
        isDesktop
          ? `absolute bottom-3 left-3 z-[600] ${hasToolbar ? "max-h-[calc(100%-6.75rem)] pointer-coarse:max-h-[calc(100%-7.75rem)]" : "max-h-[calc(100%-4.75rem)]"} w-[min(22rem,calc(100%-5rem))] overflow-y-auto overscroll-contain rounded-2xl border border-line bg-surface p-4 text-fg shadow-(--ze-shadow-lg)`
          : "fixed inset-x-0 bottom-0 z-40 max-h-[min(85dvh,40rem)] overflow-y-auto overscroll-contain rounded-t-2xl border-t border-line bg-surface p-4 pb-[max(1rem,env(safe-area-inset-bottom))] text-fg shadow-(--ze-shadow-lg)"
      }
    >
      <div className="flex items-start justify-between gap-2">
        <div className="flex min-w-0 items-start gap-2.5">
          {number > 0 && (
            <span
              aria-hidden
              className={`mt-0.5 grid size-7 shrink-0 place-items-center rounded-full text-sm font-semibold tabular-nums ${selected ? "bg-accent text-on-accent" : "bg-link text-bg"}`}
            >
              {number}
            </span>
          )}
          <div className="min-w-0">
            <h2
              id={titleId}
              className="wrap-anywhere text-lg leading-snug font-medium text-fg sm:text-xl"
            >
              <a
                href={links[target]}
                {...linkProps(newTab)}
                className="text-link hover:underline focus-visible:underline"
              >
                {result.title}
              </a>
            </h2>
            {meta && <p className="mt-0.5 wrap-anywhere text-[0.8125rem] text-muted">{meta}</p>}
          </div>
        </div>
        <button
          ref={closeRef}
          type="button"
          onClick={onClose}
          aria-label="Close place details"
          className="-mt-1.5 -mr-2 grid size-11 shrink-0 cursor-pointer place-items-center rounded-lg text-muted hover:bg-hover hover:text-fg focus-visible:outline-link"
        >
          <X aria-hidden className="size-5" />
        </button>
      </div>

      <div className="mt-2 -ml-2 [&>p[role=status]]:pl-2">
        <PlaceActions result={result} newTab={newTab} />
      </div>

      {hasDetailsList && (
        <dl className="mt-3 space-y-3 border-t border-line pt-3 text-sm">
          {address && (
            <div>
              <dt className="text-xs font-medium text-muted">Address</dt>
              <dd className="mt-0.5 wrap-anywhere text-fg-soft">{address}</dd>
            </div>
          )}
          {place.phone && (
            <div>
              <dt className="text-xs font-medium text-muted">Phone</dt>
              <dd className="mt-0.5">
                <a
                  href={phoneHref}
                  className="wrap-anywhere text-link hover:underline focus-visible:underline"
                >
                  {place.phone}
                </a>
              </dd>
            </div>
          )}
          {place.website && (
            <div>
              <dt className="text-xs font-medium text-muted">Website</dt>
              <dd className="mt-0.5">
                <a
                  href={place.website}
                  {...linkProps(newTab)}
                  className="break-all text-link hover:underline focus-visible:underline"
                >
                  {place.website}
                </a>
              </dd>
            </div>
          )}
          {place.openingHours && (
            <div>
              <dt className="text-xs font-medium text-muted">Hours</dt>
              <dd className="mt-0.5">
                {weekly ? (
                  <>
                    {!weekly.publicHolidayNote && (
                      <HoursLine place={place} now={instant} offset={offsetMinutes} wrap />
                    )}
                    <dl
                      className={`${weekly.publicHolidayNote ? "" : "mt-2 "}grid grid-cols-[2.75rem_1fr] gap-x-2 gap-y-0.5 text-[0.8125rem] tabular-nums`}
                    >
                      {weekly.days.map((day) => (
                        <div key={day.day} className="contents">
                          <dt className={day.today ? "font-medium text-fg" : "text-muted"}>
                            {day.label}
                            {day.today && <span className="sr-only"> (today)</span>}
                          </dt>
                          <dd
                            className={`wrap-anywhere ${day.today ? "font-medium text-fg" : "text-fg-soft"}`}
                          >
                            {day.text}
                          </dd>
                        </div>
                      ))}
                    </dl>
                    {weekly.publicHolidayNote && (
                      <p className="mt-1.5 text-xs text-muted">{weekly.publicHolidayNote}</p>
                    )}
                  </>
                ) : (
                  <p className="wrap-anywhere text-fg-soft">{place.openingHours}</p>
                )}
              </dd>
            </div>
          )}
        </dl>
      )}
    </div>
  );

  if (isDesktop) return panel;
  return createPortal(
    <>
      <div
        ref={backdropRef}
        aria-hidden
        data-place-details-backdrop=""
        className="fixed inset-0 z-40 bg-bg/80"
        onClick={onClose}
      />
      {panel}
    </>,
    document.body,
  );
}
