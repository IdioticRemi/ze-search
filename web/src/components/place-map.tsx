import L from "leaflet";
import "leaflet/dist/leaflet.css";
import { Hand, Maximize2, Minus, Plus } from "lucide-react";
import { useEffect, useEffectEvent, useRef, useState } from "react";
import type { Result } from "../gen/api";
import { getActiveProfileHeader } from "../lib/api";
import "./place-map.css";

const MAX_ZOOM = 19;
const MIN_ZOOM = 0;

type Props = {
  results: Result[];
  selection: { id: string } | null;
  onSelect: (id: string) => void;
};

function fit(map: L.Map, results: Result[]) {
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

export default function PlaceMap({ results, selection, onSelect }: Props) {
  const mapElRef = useRef<HTMLDivElement>(null);
  const mapRef = useRef<L.Map | null>(null);
  const layer = useRef<L.TileLayer | null>(null);
  const pins = useRef(new Map<string, { marker: L.Marker; button: HTMLButtonElement }>());
  const select = useEffectEvent(onSelect);
  const [zoom, setZoom] = useState(0);
  const [failedResults, setFailedResults] = useState<Result[] | null>(null);
  const failed = failedResults === results;
  const [pan, setPan] = useState(false);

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
    map.on("zoomend", () => setZoom(map.getZoom()));
    // Fit before adding tiles to avoid fetching an unrelated initial viewport.
    fit(map, results);
    const profile = getActiveProfileHeader();
    const url = "/api/tiles/{z}/{x}/{y}" + (profile ? `?_p=${encodeURIComponent(profile)}` : "");
    const tiles = L.tileLayer(url, { maxZoom: MAX_ZOOM, keepBuffer: 0 });
    layer.current = tiles;
    const errors = new Set<HTMLElement>();
    tiles.on("tileerror", ({ tile }: L.TileErrorEvent) => {
      errors.add(tile);
      setFailedResults(results);
    });
    tiles.on("tileunload", ({ tile }: L.TileEvent) => {
      if (errors.delete(tile) && !errors.size) setFailedResults(null);
    });
    tiles.addTo(map);
    const entries = pins.current;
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

      const marker = L.marker([result.place!.lat, result.place!.lon], {
        icon,
        keyboard: false,
      }).addTo(map);
      entries.set(result.id, { marker, button });
    });
    const observer = new ResizeObserver(() => map.invalidateSize({ animate: false }));
    observer.observe(el);
    return () => {
      observer.disconnect();
      tiles.off("tileunload");
      map.remove();
      entries.clear();
      mapRef.current = null;
      layer.current = null;
    };
  }, [results]);

  useEffect(() => {
    for (const [id, { marker, button }] of pins.current) {
      const active = id === selection?.id;
      button.setAttribute("aria-current", String(active));
      marker.setZIndexOffset(active ? 1000 : 0);
      if (active) mapRef.current?.panTo(marker.getLatLng(), { animate: false });
    }
  }, [selection, results]);

  const selected = results.find((result) => result.id === selection?.id);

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

      {selected && !failed && (
        <button
          type="button"
          className="absolute top-3 left-3 z-[500] max-w-[calc(100%-5rem)] cursor-pointer truncate rounded-xl border border-line bg-surface px-3 py-2 text-sm font-medium text-link shadow-sm hover:underline pointer-coarse:min-h-11"
          onClick={() => onSelect(selected.id)}
        >
          {selected.title}
        </button>
      )}
      {failed && (
        <div
          className="pointer-events-none absolute top-3 right-18 left-3 z-[500]"
          role="status"
          aria-live="polite"
        >
          <div className="pointer-events-auto inline-flex items-center gap-2 rounded-xl border border-line bg-surface px-3 py-1 text-xs shadow-sm">
            <span>Map tiles unavailable</span>
            <button
              type="button"
              className="min-h-8 font-medium text-link hover:underline pointer-coarse:min-h-11"
              onClick={() => layer.current?.redraw()}
            >
              Retry
            </button>
          </div>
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
            onClick={() => mapRef.current && fit(mapRef.current, results)}
          >
            <Maximize2 aria-hidden className="size-4" />
          </button>
        </div>
      </div>

      <div className="absolute right-2 bottom-2 z-[500] rounded-md bg-surface/95 px-2 py-1 text-[0.6875rem] text-fg-soft">
        ©{" "}
        <a
          className="hover:underline text-link"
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
