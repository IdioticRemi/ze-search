// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, test, vi } from "vite-plus/test";
import type { Result } from "../gen/api";
import { setMapsTarget } from "../lib/device";
import { mapLinks } from "../lib/map-links";
import { HoursLine, PlaceItem } from "./places";

const result: Result = {
  id: "p1",
  kind: "place",
  title: "Shop (Central)",
  url: "https://openstreetmap.org/node/1",
  host: "openstreetmap.org",
  displayUrl: "",
  snippet: "",
  sources: [],
  place: {
    lat: 51.05,
    lon: 3.72,
    address: "Main Street 9, Ghent",
    category: "fast_food",
    openingHours: "Mo 07:00-18:00",
    phone: "+32 (9) 123-45-67",
    website: "https://example.com/",
  },
};
afterEach(() => {
  localStorage.clear();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

test.each(["device", "osm", "google", "apple"] as const)(
  "primary %s uses plain links and respects new-tab preference",
  async (target) => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    vi.spyOn(navigator, "userAgent", "get").mockReturnValue(
      target === "device" ? "Android" : "Desktop",
    );
    setMapsTarget(target);
    const host = document.createElement("div");
    const root = createRoot(host);
    await act(async () => root.render(<PlaceItem result={result} newTab />));
    const link = host.querySelector<HTMLAnchorElement>("[data-result-link]")!;
    expect(link.href).toBe(mapLinks(result.title, result.place!)[target]);
    expect(link.target).toBe("_blank");
    expect(link.rel).toContain("noreferrer");
    expect(host.querySelector('a[href="tel:+3291234567"]')).not.toBeNull();
    expect(host.querySelector("img, iframe")).toBeNull();
    expect(host.textContent).toContain("Fast food");
    await act(async () => root.unmount());
  },
);

test("map links encode labels, use decimal dots and Google business search", () => {
  const links = mapLinks(result.title, result.place!);
  expect(links.device).toBe("geo:51.0500000,3.7200000?q=51.0500000,3.7200000(Shop%20Central)");
  expect(links.osm).toBe(
    "https://www.openstreetmap.org/?mlat=51.0500000&mlon=3.7200000#map=18/51.0500000/3.7200000",
  );
  expect(new URL(links.google).searchParams.get("query")).toBe(
    "Shop (Central), Main Street 9, Ghent",
  );
  expect(new URL(links.apple).searchParams.get("q")).toBe(result.title);
  expect(new URL(links.directions).searchParams.get("destination")).toBe("51.0500000,3.7200000");
  expect(new URL(mapLinks("", result.place!).google).searchParams.get("query")).toBe(
    "51.0500000,3.7200000",
  );
});

test.each([
  [3.72, "Open · closes 18:00"],
  [120, "Mon 07:00–18:00"],
] as const)("hours at longitude %s remain truthful", async (lon, text) => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const host = document.createElement("div");
  const root = createRoot(host);
  await act(async () =>
    root.render(
      <HoursLine
        place={{ ...result.place!, lon }}
        now={new Date("2026-11-16T12:00:00Z")}
        offset={60}
      />,
    ),
  );
  expect(host.textContent).toBe(text);
  await act(async () => root.unmount());
});
