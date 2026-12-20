import { lazy, Suspense, useMemo, useRef, useState, type ReactNode } from "react";
import { MapSelection } from "../lib/map-selection";
import type { MapBounds, Result } from "../gen/api";
import { hasCoordinates } from "../lib/map-links";
import type { OpenAtGroups } from "../lib/opening-hours";

const PlaceMap = lazy(() => import("./place-map"));

export function MapResults({
  results,
  groups,
  committedBounds = null,
  fitKey = "",
  isPlaceholder = false,
  keepMap = false,
  onBoundsChange,
  toolbar,
  children,
}: {
  results: Result[];
  groups: OpenAtGroups | null;
  committedBounds?: MapBounds | null;
  fitKey?: string;
  isPlaceholder?: boolean;
  /** Keeps the map mounted even when there are zero pins (e.g. empty or failed area search). */
  keepMap?: boolean;
  onBoundsChange?: (bounds: MapBounds, moved: boolean) => void;
  toolbar?: ReactNode;
  children: ReactNode;
}) {
  // Each selection recenters the map, even after panning away from the same pin.
  const [selection, select] = useState<{ id: string } | null>(null);
  const map = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const pins = useMemo(() => {
    const visible = groups ? [...groups.open, ...groups.unknown] : results;
    return visible.filter((r) => r.place && hasCoordinates(r.place));
  }, [groups, results]);
  // Clear selection once its pin leaves non-placeholder results so Back/Forward
  // never resurrects an old selection and overrides the restored viewport.
  if (selection && !isPlaceholder && !pins.some((pin) => pin.id === selection.id)) {
    select(null);
  }
  const selectedId = selection && pins.some((pin) => pin.id === selection.id) ? selection.id : null;
  const activeSelection = selectedId ? selection : null;

  if (!pins.length && !keepMap && !committedBounds) return children;

  function show(id: string) {
    select({ id });
    map.current?.scrollIntoView({ block: "nearest" });
  }

  function reveal(id: string) {
    select({ id });
    const row = list.current?.querySelector<HTMLElement>(`[data-place="${CSS.escape(id)}"]`);
    row?.querySelector<HTMLElement>("[data-result-link]")?.focus({ preventScroll: true });
    row?.scrollIntoView({ block: "nearest" });
  }

  return (
    <div className="grid items-start gap-3 md:-ml-48 lg:grid-cols-[minmax(22rem,36%)_1fr] lg:gap-6">
      <div ref={list} className="min-w-0 lg:col-start-1 lg:row-start-1">
        <MapSelection value={{ pins, selectedId, show }}>{children}</MapSelection>
      </div>
      <div
        ref={map}
        role="region"
        aria-label="Map of results"
        className="relative isolate row-start-1 h-[clamp(16rem,36svh,24rem)] scroll-mt-20 overflow-hidden rounded-2xl border border-line bg-raised lg:sticky lg:top-20 lg:col-start-2 lg:h-[clamp(22rem,calc(100dvh-11rem),50rem)]"
      >
        <Suspense
          fallback={
            <p className="grid h-full place-items-center text-sm text-muted">Loading map…</p>
          }
        >
          <PlaceMap
            results={pins}
            selection={activeSelection}
            onSelect={reveal}
            committedBounds={committedBounds}
            fitKey={fitKey}
            isPlaceholder={isPlaceholder}
            onBoundsChange={onBoundsChange}
            toolbar={toolbar}
          />
        </Suspense>
      </div>
    </div>
  );
}
