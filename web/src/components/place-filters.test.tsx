// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, useState, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import type { Result } from "../gen/api";
import { filterPlaces, type PlaceFilterState } from "../lib/place-filters";
import { MapResults } from "./map-results";
import { ActivePlaceFilters, PlaceFilterEmpty, PlaceFiltersPicker } from "./place-filters";
import { PlaceItem } from "./places";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ children, to, hash }: { children: ReactNode; to?: string; hash?: string }) => (
    <a href={`${to ?? ""}${hash ? `#${hash}` : ""}`}>{children}</a>
  ),
}));
vi.mock("./place-map", () => ({
  default: ({ results, selection }: { results: Result[]; selection: { id: string } | null }) => (
    <div data-testid="mock-map" data-selected={selection?.id ?? ""}>
      {results.map((r, i) => (
        <span key={r.id} data-pin={r.id}>
          {i + 1}:{r.title}
        </span>
      ))}
    </div>
  ),
}));

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  Element.prototype.scrollIntoView = vi.fn();
});
afterEach(() => {
  document.body.replaceChildren();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

async function mount(ui: ReactNode) {
  const host = document.body.appendChild(document.createElement("div"));
  const root = createRoot(host);
  // Place rows carry a save toggle, which reads the query cache.
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  await act(async () => root.render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>));
  return { host, unmount: () => act(async () => root.unmount()) };
}

test("picker names home-area origin, explains missing distances, and never calls geolocation", async () => {
  const geolocation = { getCurrentPosition: vi.fn(), watchPosition: vi.fn() };
  vi.stubGlobal("navigator", Object.assign(Object.create(navigator), { geolocation }));
  const onChange = vi.fn();

  const { host, unmount } = await mount(
    <PlaceFiltersPicker
      value={{}}
      options={[
        { value: "bakery", label: "Bakery", count: 3 },
        { value: "cafe", label: "Cafe", count: 1 },
      ]}
      homeArea={{ label: "Ghent", lat: 51.05, lon: 3.72 }}
      prefsLoaded
      withDistance={2}
      missingDistance={2}
      onChange={onChange}
    />,
  );

  const trigger = host.querySelector<HTMLButtonElement>("button")!;
  await act(async () => trigger.click());

  const popup = document.querySelector('[role="dialog"]')!;
  expect(popup.textContent).toContain("From Ghent.");
  expect(popup.textContent).toContain("Distance unavailable for 2 places.");
  expect(popup.textContent).toContain("Within 1 km");
  expect(popup.textContent).toContain("Within 5 km");
  expect([...popup.querySelectorAll("button")].some((b) => b.textContent === "Clear")).toBe(false);

  const bakeryRadio = [...popup.querySelectorAll("label")]
    .find((l) => l.textContent?.includes("Bakery"))!
    .querySelector<HTMLInputElement>("input")!;
  const within5Radio = [...popup.querySelectorAll("label")]
    .find((l) => l.textContent?.includes("Within 5 km"))!
    .querySelector<HTMLInputElement>("input")!;
  await act(async () => bakeryRadio.click());
  await act(async () => within5Radio.click());
  // Draft changes are not committed until Apply.
  expect(onChange).not.toHaveBeenCalled();

  const apply = [...popup.querySelectorAll("button")].find((b) => b.textContent === "Apply")!;
  await act(async () => apply.click());
  expect(onChange).toHaveBeenCalledWith({ category: "bakery", radiusKm: 5 });
  expect(geolocation.getCurrentPosition).not.toHaveBeenCalled();
  expect(geolocation.watchPosition).not.toHaveBeenCalled();
  await unmount();
});

test("picker explains when no home area is configured and hides radius choices", async () => {
  const { host, unmount } = await mount(
    <PlaceFiltersPicker
      value={{}}
      options={[{ value: "bakery", label: "Bakery", count: 2 }]}
      prefsLoaded
      withDistance={0}
      missingDistance={2}
      onChange={vi.fn()}
    />,
  );
  await act(async () => host.querySelector<HTMLButtonElement>("button")!.click());
  const popup = document.querySelector('[role="dialog"]')!;
  expect(popup.textContent).toContain("Set a home area to filter by distance.");
  expect(popup.querySelector('a[href="/settings#search"]')).not.toBeNull();
  expect(popup.textContent).not.toContain("Within 1 km");
  await unmount();
});

test("picker shows stale URL category so users can inspect and clear it", async () => {
  const onChange = vi.fn();
  const { host, unmount } = await mount(
    <PlaceFiltersPicker
      value={{ category: "pharmacy", radiusKm: 1 }}
      options={[{ value: "bakery", label: "Bakery", count: 2 }]}
      prefsLoaded
      withDistance={0}
      missingDistance={2}
      onChange={onChange}
    />,
  );
  const trigger = host.querySelector<HTMLButtonElement>("button")!;
  expect(trigger.textContent).toBe("Filters (2)");
  await act(async () => trigger.click());
  const popup = document.querySelector('[role="dialog"]')!;
  expect(popup.textContent).toContain("Pharmacy");
  expect(popup.textContent).toContain("Within 1 km");
  const clear = [...popup.querySelectorAll("button")].find((b) => b.textContent === "Clear")!;
  await act(async () => clear.click());
  expect(onChange).toHaveBeenCalledWith({});
  await unmount();
});

test("ActivePlaceFilters and PlaceFilterEmpty show counts, origin and clear actions", async () => {
  const onClearCategory = vi.fn();
  const onClearRadius = vi.fn();
  const onClearAll = vi.fn();
  const value: PlaceFilterState = { category: "fast_food", radiusKm: 5 };
  const homeArea = { label: "Ghent", lat: 51.05, lon: 3.72 };

  const active = await mount(
    <ActivePlaceFilters
      value={value}
      visibleCount={2}
      totalCount={5}
      homeArea={homeArea}
      withDistance={3}
      onClearCategory={onClearCategory}
      onClearRadius={onClearRadius}
      onClearAll={onClearAll}
    />,
  );
  expect(active.host.textContent).toContain("Showing 2 of 5 places");
  expect(active.host.textContent).toContain("Fast food");
  expect(active.host.textContent).toContain("Within 5 km of Ghent");
  await act(async () =>
    active.host
      .querySelector<HTMLButtonElement>('[aria-label="Remove category filter: Fast food"]')!
      .click(),
  );
  expect(onClearCategory).toHaveBeenCalledOnce();
  await active.unmount();

  const filtered = filterPlaces(
    [
      {
        id: "p1",
        kind: "place",
        title: "No Dist",
        url: "https://openstreetmap.org/node/1",
        host: "openstreetmap.org",
        displayUrl: "",
        snippet: "",
        sources: [],
        place: { lat: 51, lon: 3, category: "fast_food" },
      },
    ],
    value,
  );
  const empty = await mount(
    <PlaceFilterEmpty
      value={value}
      filtered={filtered}
      homeArea={homeArea}
      hasOpenAt
      onClearCategory={onClearCategory}
      onClearRadius={onClearRadius}
      onClearAll={onClearAll}
    />,
  );
  expect(empty.host.textContent).toContain("No places match your filters");
  expect(empty.host.textContent).toContain("1 place has no distance from Ghent.");
  const clearAll = [...empty.host.querySelectorAll("button")].find(
    (b) => b.textContent === "Clear all filters",
  )!;
  await act(async () => clearAll.click());
  expect(onClearAll).toHaveBeenCalledOnce();
  await empty.unmount();
});

test("MapResults resets hidden selection safely when filters narrow visible places", async () => {
  const mk = (id: string, category: string): Result => ({
    id,
    kind: "place",
    title: `Place ${id}`,
    url: `https://openstreetmap.org/node/${id}`,
    host: "openstreetmap.org",
    displayUrl: "",
    snippet: "",
    sources: [],
    place: { lat: 51.05, lon: 3.72, category },
  });
  const all = [mk("a", "bakery"), mk("b", "cafe")];

  function Harness() {
    const [onlyCafe, setOnlyCafe] = useState(false);
    const visible = onlyCafe ? [all[1]] : all;
    return (
      <>
        <button type="button" onClick={() => setOnlyCafe((v) => !v)}>
          Toggle
        </button>
        <MapResults results={visible} groups={null}>
          {visible.map((r) => (
            <PlaceItem key={r.id} result={r} newTab={false} />
          ))}
        </MapResults>
      </>
    );
  }

  const { host, unmount } = await mount(<Harness />);
  await act(async () =>
    host.querySelector<HTMLButtonElement>('[aria-label="Show Place a on map"]')!.click(),
  );
  expect(host.querySelector('[data-testid="mock-map"]')?.getAttribute("data-selected")).toBe("a");

  // Filter out selected place "a".
  const toggle = [...host.querySelectorAll("button")].find((b) => b.textContent === "Toggle")!;
  await act(async () => toggle.click());
  expect(host.querySelector('[data-testid="mock-map"]')?.getAttribute("data-selected")).toBe("");
  expect(host.querySelector('[data-pin="b"]')?.textContent).toBe("1:Place b");

  // Clearing filter brings "a" back unselected (stale selection was reset).
  await act(async () => toggle.click());
  expect(host.querySelector('[data-testid="mock-map"]')?.getAttribute("data-selected")).toBe("");
  expect(
    host.querySelector('[aria-label="Show Place a on map"]')?.getAttribute("aria-pressed"),
  ).toBe("false");
  await unmount();
});
