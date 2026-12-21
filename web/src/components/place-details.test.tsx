// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import type { Result } from "../gen/api";
import { setMapsTarget } from "../lib/device";
import { mapLinks } from "../lib/map-links";
import { hasNestedPopup, hasOpenModal, hasOpenOverlay } from "../lib/overlays";
import { MapResults } from "./map-results";
import { PlaceDetails } from "./place-details";
import { PlacesCard } from "./places-card";
import { PlaceItem } from "./places";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
}));

const mapMock = vi.hoisted(() => ({
  lastSelection: null as { id: string; recenter?: boolean } | null,
  onOpenDetails: undefined as ((id: string, origin: HTMLElement) => void) | undefined,
  onSelect: undefined as ((id: string) => void) | undefined,
}));

vi.mock("./place-map", () => ({
  default: ({
    results,
    selection,
    onSelect,
    onOpenDetails,
    detailsOpen,
  }: {
    results: Result[];
    selection: { id: string; recenter?: boolean } | null;
    onSelect: (id: string) => void;
    onOpenDetails?: (id: string, origin: HTMLElement) => void;
    detailsOpen?: boolean;
  }) => {
    mapMock.lastSelection = selection;
    mapMock.onSelect = onSelect;
    mapMock.onOpenDetails = onOpenDetails;
    const selected = results.find((r) => r.id === selection?.id);
    return (
      <div data-mock-map="">
        {selected && onOpenDetails && (
          <button
            type="button"
            aria-label={`Details for ${selected.title}`}
            aria-expanded={detailsOpen}
            onClick={(e) => onOpenDetails(selected.id, e.currentTarget)}
          >
            Map Details
          </button>
        )}
      </div>
    );
  },
}));

const fullPlace: Result = {
  id: "p1",
  kind: "place",
  title: "Mayana Bakery",
  url: "https://openstreetmap.org/node/1",
  host: "openstreetmap.org",
  displayUrl: "",
  snippet: "",
  sources: [],
  place: {
    lat: 51.0445594,
    lon: 3.7266116,
    category: "bakery",
    address: "Sint-Pietersnieuwstraat 99-101, Very Long Building Wing Name, 9000 Ghent, Belgium",
    openingHours: "Mo-Fr 08:00-18:00; Sa 09:00-13:00; Su off; PH off",
    phone: "+32 9 123 45 67",
    website: "https://mayana.example/",
    distanceM: 420,
  },
};

const rawHoursPlace: Result = {
  id: "p2",
  kind: "place",
  title: "Kultur Bakery",
  url: "https://openstreetmap.org/node/2",
  host: "openstreetmap.org",
  displayUrl: "",
  snippet: "",
  sources: [],
  place: {
    lat: 51.0523,
    lon: 3.7243186,
    category: "bakery",
    address: "Voldersstraat 8, 9000 Ghent, Belgium",
    openingHours: "Tu-Fr 08:30-18:00, Sa 08:00-18:00, Su 08:00-13:00",
  },
};

const barePlace: Result = {
  id: "p3",
  kind: "place",
  title: "Ghent",
  url: "https://openstreetmap.org/relation/1",
  host: "openstreetmap.org",
  displayUrl: "",
  snippet: "",
  sources: [],
  place: {
    lat: 51.0538286,
    lon: 3.7250121,
  },
};

function stubMatchMedia(desktop: boolean) {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: query.includes("1024px") ? desktop : false,
    media: query,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    addListener: vi.fn(),
    removeListener: vi.fn(),
    dispatchEvent: vi.fn(),
  }));
}

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  stubMatchMedia(true);
  Object.assign(HTMLDialogElement.prototype, {
    showModal(this: HTMLDialogElement) {
      this.open = true;
    },
    close(this: HTMLDialogElement) {
      this.open = false;
    },
  });
  Object.assign(HTMLElement.prototype, {
    scrollIntoView() {},
  });
  mapMock.lastSelection = null;
  mapMock.onOpenDetails = undefined;
  mapMock.onSelect = undefined;
});

afterEach(() => {
  localStorage.clear();
  document.body.style.overflow = "";
  document.body.replaceChildren();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

async function mount(ui: ReactNode) {
  const host = document.body.appendChild(document.createElement("div"));
  const root = createRoot(host);
  // Place rows carry a save toggle, which reads the query cache.
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const wrap = (node: ReactNode) => <QueryClientProvider client={qc}>{node}</QueryClientProvider>;
  await act(async () => root.render(wrap(ui)));
  return {
    host,
    rerender: (next: ReactNode) => act(async () => root.render(wrap(next))),
    unmount: () => act(async () => root.unmount()),
  };
}

test("PlaceDetails renders full details, weekly hours, distance, links and suppresses live PH claim", async () => {
  setMapsTarget("osm");
  const { host, unmount } = await mount(
    <PlaceDetails
      result={fullPlace}
      number={1}
      selected
      newTab
      onClose={() => {}}
      now={new Date("2026-11-20T12:00:00Z")}
      offset={60}
    />,
  );
  const dialog = host.querySelector('[role="dialog"]')!;
  expect(dialog.getAttribute("aria-modal")).toBe("false");
  expect(dialog.textContent).toContain("Mayana Bakery");
  expect(dialog.textContent).toContain("Bakery · 420 m");
  expect(dialog.textContent).toContain(fullPlace.place!.address!);
  // Public holiday rules can invert open/closed status, so never show a conflicting live claim.
  expect(dialog.textContent).not.toContain("Open · closes 18:00");
  expect(dialog.textContent).toContain("08:00–18:00");
  expect(dialog.textContent).toContain("Closed on public holidays");
  expect(dialog.textContent).toContain("Fri (today)");

  const titleLink = dialog.querySelector("h2 a") as HTMLAnchorElement;
  expect(titleLink.href).toBe(mapLinks(fullPlace.title, fullPlace.place!).osm);
  expect(titleLink.target).toBe("_blank");
  expect(dialog.querySelector('a[href="tel:+3291234567"]')).not.toBeNull();
  expect(dialog.querySelector('a[href="https://mayana.example/"]')).not.toBeNull();
  expect(dialog.querySelector("img, iframe")).toBeNull();
  // Focus lands on the Close button inside the dialog.
  expect(document.activeElement?.getAttribute("aria-label")).toBe("Close place details");
  await unmount();

  const regular = await mount(
    <PlaceDetails
      result={{
        ...fullPlace,
        place: { ...fullPlace.place!, openingHours: "Mo-Fr 08:00-18:00; Sa 09:00-13:00; Su off" },
      }}
      number={1}
      selected
      newTab={false}
      onClose={() => {}}
      now={new Date("2026-11-16T12:00:00Z")}
      offset={60}
    />,
  );
  expect(regular.host.textContent).toContain("Open · closes 18:00");
  expect(regular.host.textContent).toContain("Mon (today)");
  await regular.unmount();
});

test("PlaceDetails falls back to raw hours when parsing is uncertain and suppresses missing fields", async () => {
  const raw = await mount(
    <PlaceDetails
      result={rawHoursPlace}
      number={2}
      selected={false}
      newTab={false}
      onClose={() => {}}
    />,
  );
  const rawDialog = raw.host.querySelector('[role="dialog"]')!;
  expect(rawDialog.textContent).toContain(rawHoursPlace.place!.openingHours!);
  expect(rawDialog.textContent).not.toContain("Open ·");
  expect(rawDialog.textContent).not.toContain("Closed ·");
  expect(rawDialog.textContent).not.toContain("Phone");
  expect(rawDialog.textContent).not.toContain("Website");
  await raw.unmount();

  const bare = await mount(
    <PlaceDetails
      result={barePlace}
      number={3}
      selected={false}
      newTab={false}
      onClose={() => {}}
    />,
  );
  const bareDialog = bare.host.querySelector('[role="dialog"]')!;
  expect(bareDialog.textContent).toContain("Ghent");
  expect(bareDialog.textContent).not.toContain("Address");
  expect(bareDialog.textContent).not.toContain("Phone");
  expect(bareDialog.textContent).not.toContain("Website");
  expect(bareDialog.textContent).not.toContain("Hours");
  await bare.unmount();
});

test("PlaceDetails Escape yields to open menu and QR dialog before closing", async () => {
  const onClose = vi.fn();
  const { host, unmount } = await mount(
    <PlaceDetails result={fullPlace} number={1} selected newTab={false} onClose={onClose} />,
  );
  const trigger = [...host.querySelectorAll<HTMLButtonElement>("button")].find(
    (b) => b.textContent === "Open in…",
  )!;
  await act(async () => {
    trigger.focus();
    trigger.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }));
  });
  expect(document.querySelector('[role="menu"]')).not.toBeNull();
  await act(async () => {
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
  });
  expect(onClose).not.toHaveBeenCalled();

  const qrItem = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find(
    (el) => el.textContent === "Show directions QR",
  )!;
  await act(async () => qrItem.click());
  const qrDialog = document.querySelector("dialog")!;
  expect(qrDialog.open).toBe(true);
  await act(async () => {
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
  });
  expect(onClose).not.toHaveBeenCalled();

  // Closing the QR dialog returns focus to Open in… inside PlaceDetails.
  await act(async () => qrDialog.dispatchEvent(new Event("cancel", { cancelable: true })));
  expect(document.querySelector("dialog")).toBeNull();
  expect(document.activeElement).toBe(trigger);

  // Next Escape closes PlaceDetails itself.
  await act(async () => {
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
  });
  expect(onClose).toHaveBeenCalledTimes(1);
  await unmount();
});

test("desktop PlaceDetails ignores Escape from unrelated fields outside the panel", async () => {
  const onClose = vi.fn();
  const input = document.body.appendChild(document.createElement("input"));
  const { unmount } = await mount(
    <PlaceDetails result={fullPlace} number={1} selected newTab={false} onClose={onClose} />,
  );
  input.focus();
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
  });
  expect(onClose).not.toHaveBeenCalled();
  await unmount();
});

test("mobile sheet uses portal with aria-modal, inert background, overlay guards, scroll lock and backdrop close", async () => {
  stubMatchMedia(false);
  const bgSibling = document.body.appendChild(document.createElement("div"));
  const onClose = vi.fn();
  const { unmount } = await mount(
    <PlaceDetails result={fullPlace} number={1} selected newTab={false} onClose={onClose} />,
  );
  const sheet = document.body.querySelector('[role="dialog"]')!;
  expect(sheet.getAttribute("aria-modal")).toBe("true");
  expect(document.body.style.overflow).toBe("hidden");
  expect(bgSibling.inert).toBe(true);
  expect(hasOpenModal()).toBe(true);
  expect(hasOpenOverlay()).toBe(true);
  expect(hasNestedPopup()).toBe(false);

  const backdrop = document.body.querySelector<HTMLElement>("[data-place-details-backdrop]")!;
  await act(async () => backdrop.click());
  expect(onClose).toHaveBeenCalledTimes(1);
  await unmount();
  expect(document.body.style.overflow).toBe("");
  expect(bgSibling.inert).toBe(false);
  expect(hasOpenModal()).toBe(false);
  expect(hasOpenOverlay()).toBe(false);
});

test("MapResults opens details without recentering, restores focus on close, and clears stale selection and details", async () => {
  const render = (results: Result[]) => (
    <MapResults results={results} groups={null} newTab={false}>
      {results.map((r) => (
        <PlaceItem key={r.id} result={r} newTab={false} />
      ))}
    </MapResults>
  );
  const { host, rerender, unmount } = await mount(render([fullPlace, rawHoursPlace]));
  const rowDetails = host.querySelector<HTMLButtonElement>(
    'button[aria-label="Details for Mayana Bakery"]',
  )!;
  await act(async () => rowDetails.click());
  expect(mapMock.lastSelection).toEqual({ id: "p1", recenter: false });
  expect(host.querySelector('[data-place-details="p1"]')).not.toBeNull();
  expect(rowDetails.getAttribute("aria-expanded")).toBe("true");

  // Explicit close restores focus to the originating row Details button.
  await act(async () => {
    host.querySelector<HTMLButtonElement>('button[aria-label="Close place details"]')!.click();
  });
  expect(host.querySelector("[data-place-details]")).toBeNull();
  expect(document.activeElement).toBe(rowDetails);
  expect(mapMock.lastSelection?.id).toBe("p1");

  // Reopen, then remove the place (simulating a filter or new search).
  await act(async () => rowDetails.click());
  expect(host.querySelector('[data-place-details="p1"]')).not.toBeNull();
  const external = document.body.appendChild(document.createElement("button"));
  external.focus();
  await rerender(render([rawHoursPlace]));
  expect(host.querySelector("[data-place-details]")).toBeNull();
  expect(mapMock.lastSelection).toBeNull();
  // Does not steal focus when stale details auto-close.
  expect(document.activeElement).toBe(external);

  // Re-adding the place must not resurrect cleared selection or details.
  await rerender(render([fullPlace, rawHoursPlace]));
  expect(host.querySelector("[data-place-details]")).toBeNull();
  expect(mapMock.lastSelection).toBeNull();

  // Re-clicking an open Details button toggles it closed and keeps focus on the button.
  const freshRowDetails = host.querySelector<HTMLButtonElement>(
    'button[aria-label="Details for Mayana Bakery"]',
  )!;
  await act(async () => freshRowDetails.click());
  expect(host.querySelector('[data-place-details="p1"]')).not.toBeNull();
  await act(async () => freshRowDetails.click());
  expect(host.querySelector("[data-place-details]")).toBeNull();
  expect(document.activeElement).toBe(freshRowDetails);

  // Opening details for a place without coordinates keeps the previous pin selected.
  const noCoords: Result = {
    ...barePlace,
    id: "p-no-coords",
    title: "No coords",
    place: { lat: Number.NaN, lon: 3.72 },
  };
  await rerender(render([fullPlace, noCoords]));
  await act(async () => mapMock.onSelect?.("p1"));
  const noCoordsBtn = host.querySelector<HTMLButtonElement>(
    'button[aria-label="Details for No coords"]',
  )!;
  await act(async () => noCoordsBtn.click());
  expect(host.querySelector('[data-place-details="p-no-coords"]')).not.toBeNull();
  expect(mapMock.lastSelection?.id).toBe("p1");

  // Switching directly to another place resets copy status via key={detailsResult.id}.
  await rerender(render([fullPlace, rawHoursPlace]));
  const copyWrite = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", {
    value: { writeText: copyWrite },
    configurable: true,
  });
  await act(async () =>
    host
      .querySelector<HTMLButtonElement>('button[aria-label="Details for Mayana Bakery"]')!
      .click(),
  );
  const openIn = [
    ...host
      .querySelector('[data-place-details="p1"]')!
      .querySelectorAll<HTMLButtonElement>("button"),
  ].find((b) => b.textContent === "Open in…")!;
  await act(async () => {
    openIn.focus();
    openIn.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }));
  });
  await act(async () => {
    [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')]
      .find((el) => el.textContent === "Copy address")!
      .click();
  });
  expect(host.querySelector('[data-place-details="p1"]')?.textContent).toContain("Address copied");
  await act(async () =>
    host
      .querySelector<HTMLButtonElement>('button[aria-label="Details for Kultur Bakery"]')!
      .click(),
  );
  expect(host.querySelector('[data-place-details="p2"]')?.textContent).not.toContain(
    "Address copied",
  );
  delete (navigator as { clipboard?: unknown }).clipboard;

  // Selection without open details also clears when the place disappears.
  await act(async () => mapMock.onSelect?.("p1"));
  expect(mapMock.lastSelection?.id).toBe("p1");
  await rerender(render([rawHoursPlace]));
  expect(mapMock.lastSelection).toBeNull();
  await rerender(render([fullPlace, rawHoursPlace]));
  expect(mapMock.lastSelection).toBeNull();
  await unmount();
});

test("Web PlacesCard stays unchanged without a Details button", async () => {
  const single = await mount(
    <PlacesCard q="bakery" places={[fullPlace]} pending={false} newTab={false} />,
  );
  expect(single.host.textContent).not.toContain("Details");
  await single.unmount();

  const multi = await mount(
    <PlacesCard q="bakery" places={[fullPlace, rawHoursPlace]} pending={false} newTab={false} />,
  );
  expect(multi.host.textContent).not.toContain("Details");
  await multi.unmount();
});
