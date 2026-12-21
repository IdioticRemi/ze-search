import L from "leaflet";
import "leaflet/dist/leaflet.css";
import { Hand, Maximize2, Minus, Plus } from "lucide-react";
import { useEffect, useEffectEvent, useRef, useState, type ReactNode } from "react";
import type { MapBounds, Result } from "../gen/api";
import { getActiveProfileHeader } from "../lib/api";
import { boundsRoughlyEqual, normalizeViewportBounds } from "../lib/map-bounds";
import "./place-map.css";

const MAX_ZOOM = 19;
const MIN_ZOOM = 0;

type Props = {
  results: Result[];
  selection: { id: string; recenter?: boolean } | null;
  onSelect: (id: string) => void;
  /** Committed viewport bounds currently driving results (from URL), if any. */
  committedBounds?: MapBounds | null;
  /** Changes when a new query or area mode starts so unbounded searches re-fit. */
  fitKey?: string;
  /** True while `results` are TanStack Query placeholderData; unbounded fits
   * wait until real results for `fitKey` arrive. */
  isPlaceholder?: boolean;
  /** Called with settled raw bounds after user pan/zoom (and refreshed after
   * resize or programmatic centering). `moved` is true only after meaningful
   * user movement away from the last framed/committed view. */
  onBoundsChange?: (bounds: MapBounds, moved: boolean) => void;
  /** Optional toolbar slot rendered above the map canvas (e.g. "Search this area"). */
  toolbar?: ReactNode;
  onOpenDetails?: (id: string, origin: HTMLElement) => void;
  detailsOpen?: boolean;
};

type Anchor = { center: L.LatLng; zoom: number };

function rawBounds(map: L.Map): MapBounds {
  const b = map.getBounds();
  return {
    west: b.getWest(),
    south: b.getSouth(),
    east: b.getEast(),
    north: b.getNorth(),
  };
}

function isMeaningfulMove(map: L.Map, anchor: Anchor | null): boolean {
  if (!anchor) return false;
  const zoom = map.getZoom();
  if (Math.abs(zoom - anchor.zoom) >= 1) return true;
  const size = map.getSize();
  const a = map.project(anchor.center, zoom);
  const b = map.project(map.getCenter(), zoom);
  const minX = Math.max(24, size.x * 0.15);
  const minY = Math.max(24, size.y * 0.15);
  return Math.abs(b.x - a.x) >= minX || Math.abs(b.y - a.y) >= minY;
}

function fitPlaces(map: L.Map, results: Result[]) {
  if (!results.length) return;
  const bounds = L.latLngBounds(
    results.map(({ place }) => [place!.lat, place!.lon] as L.LatLngTuple),
  );
  map.fitBounds(bounds, {
    paddingTopLeft: [32, 32],
    paddingBottomRight: [70, 48],
    maxZoom: 16,
    animate: false,
  });
}

function fitBox(map: L.Map, b: MapBounds) {
  map.fitBounds(
    [
      [b.south, b.west],
      [b.north, b.east],
    ],
    { padding: [0, 0], animate: false },
  );
}

function matchesCommitted(map: L.Map, committed: MapBounds): boolean {
  const norm = normalizeViewportBounds(rawBounds(map));
  if (!norm.ok) return false;
  return boundsRoughlyEqual(norm.bounds, committed);
}

export default function PlaceMap({
  results,
  selection,
  onSelect,
  committedBounds = null,
  fitKey = "",
  isPlaceholder = false,
  onBoundsChange,
  toolbar,
  onOpenDetails,
  detailsOpen = false,
}: Props) {
  const mapElRef = useRef<HTMLDivElement>(null);
  const mapRef = useRef<L.Map | null>(null);
  const layer = useRef<L.TileLayer | null>(null);
  const pins = useRef(new Map<string, { marker: L.Marker; button: HTMLButtonElement }>());
  const anchorRef = useRef<Anchor | null>(null);
  const movedRef = useRef(false);
  const programmaticRef = useRef(false);
  const mountedRef = useRef(false);
  const lastFitKeyRef = useRef(fitKey);
  const fittedKeyRef = useRef<string | null>(null);
  const lastCommittedRef = useRef<MapBounds | null>(committedBounds);
  const lastSelectionRef = useRef<{ id: string } | null>(selection);
  const selectionRef = useRef<{ id: string } | null>(selection);
  selectionRef.current = selection;
  const select = useEffectEvent(onSelect);
  const notifyBounds = useEffectEvent((b: MapBounds, moved: boolean) => {
    onBoundsChange?.(b, moved);
  });
  const [zoom, setZoom] = useState(0);
  const [failed, setFailed] = useState(false);
  const [pan, setPan] = useState(false);

  // Create the Leaflet map once so area refreshes replace pins without
  // tearing down tiles or jumping the viewport.
  useEffect(() => {
    const el = mapElRef.current!;
    const map = L.map(el, {
      minZoom: MIN_ZOOM,
      maxZoom: MAX_ZOOM,
      zoomControl: false,
      attributionControl: false,
      scrollWheelZoom: false,
      fadeAnimation: false,
    });
    mapRef.current = map;

    const runProgrammatic = (fn: () => void) => {
      programmaticRef.current = true;
      try {
        fn();
      } finally {
        programmaticRef.current = false;
      }
    };

    map.on("zoomend", () => setZoom(map.getZoom()));
    map.on("moveend", () => {
      if (programmaticRef.current) return;
      const moved = isMeaningfulMove(map, anchorRef.current);
      movedRef.current = moved;
      notifyBounds(rawBounds(map), moved);
    });

    // Fit before adding tiles to avoid fetching an unrelated initial viewport.
    runProgrammatic(() => {
      if (committedBounds) {
        fitBox(map, committedBounds);
        fittedKeyRef.current = fitKey;
      } else if (results.length) {
        fitPlaces(map, results);
        if (!isPlaceholder) {
          fittedKeyRef.current = fitKey;
        }
      } else {
        map.setView([0, 0], 2, { animate: false });
      }
    });
    setZoom(map.getZoom());
    anchorRef.current = { center: map.getCenter(), zoom: map.getZoom() };
    lastFitKeyRef.current = fitKey;
    lastCommittedRef.current = committedBounds;
    mountedRef.current = true;

    const profile = getActiveProfileHeader();
    const url = "/api/tiles/{z}/{x}/{y}" + (profile ? `?_p=${encodeURIComponent(profile)}` : "");
    const tiles = L.tileLayer(url, { maxZoom: MAX_ZOOM, keepBuffer: 0 });
    layer.current = tiles;
    const errors = new Set<HTMLElement>();
    tiles.on("tileerror", ({ tile }: L.TileErrorEvent) => {
      errors.add(tile);
      setFailed(true);
    });
    tiles.on("tileunload", ({ tile }: L.TileEvent) => {
      if (errors.delete(tile) && !errors.size) setFailed(false);
    });
    tiles.addTo(map);

    const observer = new ResizeObserver(() => {
      runProgrammatic(() => map.invalidateSize({ animate: false }));
      // Refresh bounds for the post-resize viewport without letting a changed
      // pixel threshold flip whether the user moved the map.
      notifyBounds(rawBounds(map), movedRef.current);
    });
    observer.observe(el);

    const entries = pins.current;
    return () => {
      mountedRef.current = false;
      observer.disconnect();
      tiles.off("tileunload");
      map.remove();
      entries.clear();
      mapRef.current = null;
      layer.current = null;
    };
    // Initial framing reads initial props once; subsequent updates run in dedicated effects.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Re-frame only when committed bounds change to a box different from the
  // current viewport (e.g. Back/Forward), or when real (non-placeholder)
  // results arrive for a new unbounded fitKey.
  useEffect(() => {
    if (!mountedRef.current) return;
    const map = mapRef.current;
    if (!map) return;
    const prevKey = lastFitKeyRef.current;
    const prevBounds = lastCommittedRef.current;
    lastFitKeyRef.current = fitKey;
    lastCommittedRef.current = committedBounds;

    const boundsChanged =
      (committedBounds === null) !== (prevBounds === null) ||
      (committedBounds !== null &&
        prevBounds !== null &&
        !boundsRoughlyEqual(committedBounds, prevBounds));
    const keyChanged = fitKey !== prevKey;

    if (committedBounds) {
      if (!boundsChanged && !keyChanged) return;
      const raw = rawBounds(map);
      const wrapShift = Math.floor((raw.west + 180) / 360) * 360;
      if (!matchesCommitted(map, committedBounds)) {
        programmaticRef.current = true;
        try {
          fitBox(map, committedBounds);
        } finally {
          programmaticRef.current = false;
        }
      } else if (wrapShift !== 0) {
        // Keep the viewport in [-180, 180) so markers returned in canonical
        // WGS84 longitudes appear inside the visible map.
        const c = map.getCenter();
        programmaticRef.current = true;
        try {
          map.setView([c.lat, c.lng - wrapShift], map.getZoom(), { animate: false });
        } finally {
          programmaticRef.current = false;
        }
      }
      anchorRef.current = { center: map.getCenter(), zoom: map.getZoom() };
      movedRef.current = false;
      fittedKeyRef.current = fitKey;
      notifyBounds(rawBounds(map), false);
      return;
    }

    if (keyChanged && isPlaceholder) {
      fittedKeyRef.current = null;
      return;
    }
    if (!isPlaceholder && results.length && (keyChanged || fittedKeyRef.current !== fitKey)) {
      programmaticRef.current = true;
      try {
        fitPlaces(map, results);
      } finally {
        programmaticRef.current = false;
      }
      anchorRef.current = { center: map.getCenter(), zoom: map.getZoom() };
      movedRef.current = false;
      fittedKeyRef.current = fitKey;
      notifyBounds(rawBounds(map), false);
    }
  }, [committedBounds, fitKey, isPlaceholder, results]);

  // Sync markers in place without altering the map viewport or tile layer.
  useEffect(() => {
    const map = mapRef.current;
    if (!map) return;
    const entries = pins.current;
    for (const { marker } of entries.values()) {
      marker.remove();
    }
    entries.clear();
    results.forEach((result, index) => {
      const button = document.createElement("button");
      button.type = "button";
      // Each place has a keyboard equivalent in the list. Offscreen pins
      // must not trap focus when the user has panned away.
      button.tabIndex = -1;
      button.className = "ze-map-pin";
      button.textContent = String(index + 1);
      button.setAttribute("aria-label", `Show ${result.title} in list`);
      button.title = result.title;

      L.DomEvent.disableClickPropagation(button);
      button.addEventListener("click", () => {
        select(result.id);
      });

      const icon = L.divIcon({
        className: "ze-map-pin-wrap",
        html: button,
        iconSize: [28, 28],
        iconAnchor: [14, 14],
      });

      const active = result.id === selectionRef.current?.id;
      button.setAttribute("aria-current", String(active));
      const marker = L.marker([result.place!.lat, result.place!.lon], {
        icon,
        keyboard: false,
        zIndexOffset: active ? 1000 : 0,
      }).addTo(map);
      entries.set(result.id, { marker, button });
    });
  }, [results]);

  // Pan to a newly selected place, updating anchor & clearing stale moved
  // bounds so selecting a pin neither triggers Search this area on a tiny
  // nudge nor submits pre-selection coordinates.
  useEffect(() => {
    const selectionChanged = lastSelectionRef.current !== selection;
    lastSelectionRef.current = selection;
    if (!selectionChanged) return;
    let panned = false;
    for (const [id, { marker, button }] of pins.current) {
      const active = id === selection?.id;
      button.setAttribute("aria-current", String(active));
      marker.setZIndexOffset(active ? 1000 : 0);
      if (active && selection?.recenter !== false && mapRef.current) {
        programmaticRef.current = true;
        try {
          mapRef.current.panTo(marker.getLatLng(), { animate: false });
          panned = true;
        } finally {
          programmaticRef.current = false;
        }
      }
    }
    if (panned && mapRef.current) {
      anchorRef.current = { center: mapRef.current.getCenter(), zoom: mapRef.current.getZoom() };
      movedRef.current = false;
      notifyBounds(rawBounds(mapRef.current), false);
    }
  }, [selection]);

  const selected = results.find((result) => result.id === selection?.id);

  const showAllPlaces = () => {
    const map = mapRef.current;
    if (!map || !results.length) return;
    programmaticRef.current = true;
    try {
      fitPlaces(map, results);
    } finally {
      programmaticRef.current = false;
    }
    anchorRef.current = { center: map.getCenter(), zoom: map.getZoom() };
    movedRef.current = false;
    onBoundsChange?.(rawBounds(map), false);
  };

  return (
    <div className="ze-place-map relative isolate size-full">
      <div
        ref={mapElRef}
        className="ze-place-map-canvas size-full"
        data-touch-pan={pan}
        onPointerDownCapture={(event) => {
          // Choose per gesture so a touchscreen laptop can still drag with a mouse.
          const dragging = mapRef.current?.dragging;
          if (event.pointerType === "touch" && !pan) dragging?.disable();
          else dragging?.enable();
        }}
        role="group"
        aria-label="Interactive map"
      />

      {(selected || failed || toolbar) && (
        <div className="pointer-events-none absolute top-3 right-18 left-3 z-[500] flex flex-col items-center gap-2">
          {failed && (
            <div
              role="status"
              aria-live="polite"
              className="pointer-events-auto inline-flex items-center gap-2 self-start rounded-xl border border-line bg-surface px-3 py-1 text-xs shadow-sm"
            >
              <span>Map tiles unavailable</span>
              <button
                type="button"
                className="min-h-8 font-medium text-link hover:underline pointer-coarse:min-h-11"
                onClick={() => layer.current?.redraw()}
              >
                Retry
              </button>
            </div>
          )}
          {toolbar && <div className="pointer-events-auto max-w-full">{toolbar}</div>}
          {selected && !failed && (
            <div className="pointer-events-auto flex max-w-full items-center self-start overflow-hidden rounded-xl border border-line bg-surface shadow-sm">
              <button
                type="button"
                className="min-w-0 cursor-pointer truncate px-3 py-2 text-sm font-medium text-link hover:bg-hover hover:underline pointer-coarse:min-h-11"
                onClick={() => onSelect(selected.id)}
              >
                {selected.title}
              </button>
              {onOpenDetails && (
                <button
                  type="button"
                  data-map-details-trigger=""
                  className="shrink-0 cursor-pointer border-l border-line px-3 py-2 text-sm font-medium text-fg-soft hover:bg-hover hover:text-fg pointer-coarse:min-h-11"
                  aria-label={`Details for ${selected.title}`}
                  aria-expanded={detailsOpen}
                  onClick={(event) => onOpenDetails(selected.id, event.currentTarget)}
                >
                  Details
                </button>
              )}
            </div>
          )}
        </div>
      )}

      <div className="absolute top-3 right-3 z-[500] grid gap-2">
        <button
          type="button"
          className="ze-place-map-btn border border-line bg-surface shadow-sm aria-pressed:bg-link aria-pressed:text-bg"
          aria-label="Pan map with one finger"
          aria-pressed={pan}
          onClick={() => setPan(!pan)}
        >
          <Hand aria-hidden className="size-4" />
        </button>
        <div
          className="divide-y divide-line rounded-xl border border-line bg-surface shadow-sm"
          role="group"
          aria-label="Map zoom"
        >
          <button
            type="button"
            className="ze-place-map-btn"
            aria-label="Zoom in"
            title="Zoom in"
            disabled={zoom >= MAX_ZOOM}
            onClick={() => mapRef.current?.zoomIn()}
          >
            <Plus aria-hidden className="size-4" />
          </button>
          <button
            type="button"
            className="ze-place-map-btn"
            aria-label="Zoom out"
            title="Zoom out"
            disabled={zoom <= MIN_ZOOM}
            onClick={() => mapRef.current?.zoomOut()}
          >
            <Minus aria-hidden className="size-4" />
          </button>
        </div>
        <div className="divide-y divide-line rounded-xl border border-line bg-surface shadow-sm">
          <button
            type="button"
            className="ze-place-map-btn"
            aria-label="Show all places"
            title="Show all places"
            disabled={!results.length}
            onClick={showAllPlaces}
          >
            <Maximize2 aria-hidden className="size-4" />
          </button>
        </div>
      </div>

      <div className="absolute right-2 bottom-2 z-[500] rounded-md bg-surface/95 px-2 py-1 text-[0.6875rem] text-fg-soft">
        ©{" "}
        <a
          className="text-link hover:underline"
          href="https://www.openstreetmap.org/copyright"
          target="_blank"
          rel="noopener noreferrer"
        >
          OpenStreetMap
        </a>{" "}
        contributors
      </div>
    </div>
  );
}
