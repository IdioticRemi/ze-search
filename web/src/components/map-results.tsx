import {
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { MapSelection } from "../lib/map-selection";
import type { MapBounds, Result } from "../gen/api";
import { hasCoordinates } from "../lib/map-links";
import type { OpenAtGroups } from "../lib/opening-hours";
import { PlaceDetails } from "./place-details";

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
  newTab = false,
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
  newTab?: boolean;
  children: ReactNode;
}) {
  // Each explicit pin/row selection recenters the map; opening details keeps the viewport.
  const [selection, select] = useState<{ id: string; recenter?: boolean } | null>(null);
  const [detailsId, setDetailsId] = useState<string | null>(null);
  const detailsOrigin = useRef<HTMLElement | null>(null);
  const lastDetailsId = useRef<string | null>(null);
  const restoreFocus = useRef(false);
  const map = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const visible = useMemo(
    () => (groups ? [...groups.open, ...groups.unknown] : results),
    [groups, results],
  );
  const pins = useMemo(() => visible.filter((r) => r.place && hasCoordinates(r.place)), [visible]);
  const hasSelected = selection ? visible.some((r) => r.id === selection.id) : false;
  const activeSelection = isPlaceholder || hasSelected ? selection : null;
  const selectedId = activeSelection?.id ?? null;
  const detailsResult = useMemo(
    () => (detailsId ? (visible.find((r) => r.id === detailsId) ?? null) : null),
    [detailsId, visible],
  );
  const activeDetailsId = detailsResult?.id ?? null;
  // Clear selection/details once their place leaves non-placeholder results so
  // Back/Forward never resurrects an old selection or overrides the restored viewport.
  if (selection && !isPlaceholder && !hasSelected) {
    select(null);
  }
  if (detailsId && !isPlaceholder && !detailsResult) {
    setDetailsId(null);
  }

  useEffect(() => {
    if (activeDetailsId) return;
    const shouldRestore = restoreFocus.current;
    restoreFocus.current = false;
    const origin = detailsOrigin.current;
    const closedId = lastDetailsId.current;
    detailsOrigin.current = null;
    lastDetailsId.current = null;
    if (!shouldRestore) return;
    if (origin?.isConnected) {
      origin.focus({ preventScroll: true });
      return;
    }
    // Grouping/filtering can remount the row DOM node; fall back to the same place's Details control.
    if (closedId) {
      const replacement =
        list.current?.querySelector<HTMLElement>(
          `[data-place="${CSS.escape(closedId)}"] [data-details-trigger]`,
        ) ??
        (selectedId === closedId
          ? map.current?.querySelector<HTMLElement>("[data-map-details-trigger]")
          : null);
      replacement?.focus({ preventScroll: true });
    }
  }, [activeDetailsId, selectedId]);

  const openDetails = useCallback(
    (id: string, origin?: HTMLElement | null) => {
      if (activeDetailsId === id) {
        detailsOrigin.current = origin ?? detailsOrigin.current;
        lastDetailsId.current = id;
        restoreFocus.current = true;
        setDetailsId(null);
        return;
      }
      detailsOrigin.current = origin ?? null;
      lastDetailsId.current = id;
      restoreFocus.current = false;
      setDetailsId(id);
      if (pins.some((p) => p.id === id)) {
        select((prev) => (prev?.id === id ? prev : { id, recenter: false }));
      }
    },
    [activeDetailsId, pins],
  );

  const closeDetails = useCallback(() => {
    restoreFocus.current = true;
    setDetailsId(null);
  }, []);

  if (!pins.length && !keepMap && !committedBounds) return children;

  function show(id: string) {
    select({ id });
    if (detailsId && detailsId !== id) {
      detailsOrigin.current = null;
      restoreFocus.current = false;
      setDetailsId(null);
    }
    map.current?.scrollIntoView({ block: "nearest" });
  }

  function reveal(id: string) {
    select({ id });
    if (detailsId && detailsId !== id) {
      detailsOrigin.current = null;
      restoreFocus.current = false;
      setDetailsId(null);
    }
    const row = list.current?.querySelector<HTMLElement>(`[data-place="${CSS.escape(id)}"]`);
    row?.querySelector<HTMLElement>("[data-result-link]")?.focus({ preventScroll: true });
    row?.scrollIntoView({ block: "nearest" });
  }

  return (
    <div className="grid items-start gap-3 md:-ml-48 lg:grid-cols-[minmax(22rem,36%)_1fr] lg:gap-6">
      <div ref={list} className="min-w-0 lg:col-start-1 lg:row-start-1">
        <MapSelection
          value={{
            pins,
            selectedId,
            detailsId: activeDetailsId,
            show,
            openDetails,
          }}
        >
          {children}
        </MapSelection>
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
            onOpenDetails={openDetails}
            detailsOpen={activeDetailsId !== null && activeDetailsId === selectedId}
          />
        </Suspense>
        {detailsResult && (
          <PlaceDetails
            key={detailsResult.id}
            result={detailsResult}
            number={pins.indexOf(detailsResult) + 1}
            selected={selectedId === detailsResult.id}
            newTab={newTab}
            hasToolbar={Boolean(toolbar)}
            onClose={closeDetails}
          />
        )}
      </div>
    </div>
  );
}
