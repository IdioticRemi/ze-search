import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import type { HomeArea, Result } from "../gen/api";
import { categoryLabel } from "../lib/map-links";
import { searchQuery } from "../lib/queries";

function referencePlace(result: Result): HomeArea {
  const place = result.place!;
  const name =
    place.isAddress && place.locality ? place.locality : result.title.split(",")[0].trim();
  const titleParts = result.title.split(",").map((part) => part.trim());
  return {
    label: Array.from(name).slice(0, 80).join(""),
    lat: place.lat,
    lon: place.lon,
    countryCode: place.countryCode,
    // Photon city matches have no structured address. Keep the final country
    // label for exact-name comparison, without guessing an ISO country code.
    country: place.country || (titleParts.length >= 3 ? titleParts.at(-1) : undefined),
  };
}

export function HomeAreaSetting({
  home,
  save,
  saving,
}: {
  home?: HomeArea;
  save: (home: HomeArea | undefined) => void;
  saving: boolean;
}) {
  const [input, setInput] = useState("");
  const inputRef = useRef<HTMLInputElement>(null);
  const qc = useQueryClient();
  const lookup = useMutation({
    networkMode: "always",
    mutationFn: async (q: string) => {
      const response = await qc.fetchQuery({ ...searchQuery({ q, type: "maps" }), staleTime: 0 });
      if (response.degraded.length && !response.results.some((r) => r.kind === "place" && r.place))
        throw new Error("Place sources unavailable");
      return response;
    },
    retry: false,
  });
  const matches = lookup.data?.results.filter((r) => r.kind === "place" && r.place).slice(0, 5);
  const buttonClass =
    "min-h-12 rounded-lg px-3 text-sm text-link hover:bg-hover focus-visible:outline-link disabled:opacity-50";
  return (
    <div className="py-4">
      <search>
        <form
          action="/search"
          method="get"
          aria-labelledby="home-area-label"
          onSubmit={(e) => {
            e.preventDefault();
            if (input.trim() && !lookup.isPending && !saving) lookup.mutate(input.trim());
          }}
        >
          <label
            id="home-area-label"
            htmlFor="home-area"
            className="block text-sm font-medium text-fg"
          >
            Home area
          </label>
          <p id="home-area-help" className="mt-1 text-sm text-muted">
            Used for “near me” searches, to show distances and for the weather. Saved on your
            server. Its name is sent to your SearXNG as part of “near me” searches; the coordinates
            are only sent, rounded, to Open-Meteo if you turn on the weather.
          </p>
          {home && (
            <div className="mt-2 flex items-center justify-between gap-2 text-sm">
              <span className="min-w-0 break-words font-medium">{home.label}</span>
              <button
                type="button"
                className={buttonClass}
                disabled={saving}
                onClick={() => {
                  save(undefined);
                  lookup.reset();
                  inputRef.current?.focus();
                }}
              >
                Clear
              </button>
            </div>
          )}
          <div className="mt-2 flex gap-2">
            <input
              id="home-area"
              ref={inputRef}
              name="q"
              type="search"
              required
              maxLength={512}
              value={input}
              readOnly={lookup.isPending || saving}
              aria-describedby="home-area-help"
              placeholder="Town or area"
              autoComplete="off"
              autoCorrect="off"
              autoCapitalize="none"
              spellCheck={false}
              enterKeyHint="search"
              onChange={(e) => {
                setInput(e.target.value);
                if (!lookup.isPending) lookup.reset();
              }}
              className="min-h-12 min-w-0 flex-1 rounded-lg border border-line-strong bg-bg px-3 text-base text-fg focus-visible:outline-link"
            />
            <input type="hidden" name="type" value="maps" />
            <button type="submit" className={buttonClass} disabled={lookup.isPending || saving}>
              {lookup.isPending ? "Finding…" : "Find"}
            </button>
          </div>
        </form>
      </search>
      <div aria-live="polite" className="text-sm">
        {lookup.isError && (
          <p role="alert" className="mt-2 text-danger">
            Couldn't find places.{" "}
            <button
              type="button"
              className={buttonClass}
              onClick={() => lookup.variables && lookup.mutate(lookup.variables)}
            >
              Retry lookup
            </button>
          </p>
        )}
        {lookup.isSuccess && matches?.length === 0 && (
          <p className="mt-3 text-muted">No places found. Try a town or region.</p>
        )}
      </div>
      {!!matches?.length && (
        <ul aria-label="Home area matches" className="mt-2 divide-y divide-line">
          {matches.map((r) => (
            <li key={r.id}>
              <button
                type="button"
                disabled={saving}
                onClick={() => {
                  save(referencePlace(r));
                  lookup.reset();
                  inputRef.current?.focus();
                }}
                className="min-h-12 w-full rounded-lg px-2 py-2 text-left text-sm hover:bg-hover focus-visible:outline-link disabled:opacity-50"
              >
                <span className="block font-medium text-link">{r.title}</span>
                <span className="block text-xs text-muted">
                  {[categoryLabel(r.place?.category), r.place?.address].filter(Boolean).join(" · ")}
                </span>
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
