// @vitest-environment jsdom
import jsQR from "jsqr";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import type { Result } from "../gen/api";
import { setMapsTarget } from "../lib/device";
import { hasCoordinates, mapLinks } from "../lib/map-links";
import { OpenAtPicker } from "./open-at";
import { PlacesCard } from "./places-card";
import { HoursLine, PlaceItem } from "./places";

const qr = vi.hoisted(() => ({ fail: false }));
vi.mock("uqr", async (importOriginal) => {
  const mod = await importOriginal<typeof import("uqr")>();
  return {
    ...mod,
    encode: (...args: Parameters<typeof mod.encode>) => {
      if (qr.fail) throw new Error("encode failed");
      return mod.encode(...args);
    },
  };
});
vi.mock("@tanstack/react-router", () => ({
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
}));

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
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  // jsdom has no modal dialogs.
  Object.assign(HTMLDialogElement.prototype, {
    showModal(this: HTMLDialogElement) {
      this.open = true;
    },
    close(this: HTMLDialogElement) {
      this.open = false;
    },
  });
});
afterEach(() => {
  localStorage.clear();
  document.body.replaceChildren();
  qr.fail = false;
  delete (navigator as { clipboard?: unknown }).clipboard;
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

async function mount(ui: ReactNode) {
  const host = document.body.appendChild(document.createElement("div"));
  const root = createRoot(host);
  await act(async () => root.render(ui));
  return { host, unmount: () => act(async () => root.unmount()) };
}

async function openQr(scope: ParentNode) {
  const trigger = [...scope.querySelectorAll<HTMLButtonElement>("button")].find(
    (b) => b.textContent === "Open in…",
  )!;
  await act(async () => {
    trigger.focus();
    trigger.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }));
  });
  const item = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find(
    (i) => i.textContent === "Show directions QR",
  );
  if (item) await act(async () => item.click());
  return { trigger, item, dialog: document.querySelector("dialog") };
}

/** Rasterises the rendered SVG (quiet zone included) and reads it back with an
 * independent decoder, so the test proves what's drawn actually scans. */
function decodeRendered(dialog: Element) {
  const svg = dialog.querySelector("svg[role=img]")!;
  const size = Number(svg.getAttribute("viewBox")!.split(" ")[2]);
  const scale = 4;
  const width = size * scale;
  const px = new Uint8ClampedArray(width * width * 4).fill(255);
  const d = svg.querySelector("path")!.getAttribute("d")!;
  for (const [, x, y, w] of d.matchAll(/M(\d+) (\d+)h(\d+)v1H\d+z/g)) {
    for (let row = +y * scale; row < (+y + 1) * scale; row++) {
      for (let col = +x * scale; col < (+x + +w) * scale; col++) {
        px.fill(0, (row * width + col) * 4, (row * width + col) * 4 + 3);
      }
    }
  }
  return jsQR(px, width, width)?.data;
}

test.each(["device", "osm", "google", "apple"] as const)(
  "primary %s uses plain links, respects new-tab preference and keeps the QR on web directions",
  async (target) => {
    vi.spyOn(navigator, "userAgent", "get").mockReturnValue(
      target === "device" ? "Android" : "Desktop",
    );
    const fetchSpy = vi.fn();
    const geolocation = { getCurrentPosition: vi.fn(), watchPosition: vi.fn() };
    vi.stubGlobal("fetch", fetchSpy);
    vi.stubGlobal("navigator", Object.assign(Object.create(navigator), { geolocation }));
    setMapsTarget(target);
    const { host, unmount } = await mount(<PlaceItem result={result} newTab />);
    const links = mapLinks(result.title, result.place!);
    const link = host.querySelector<HTMLAnchorElement>("[data-result-link]")!;
    expect(link.href).toBe(links[target]);
    expect(link.target).toBe("_blank");
    expect(link.rel).toContain("noreferrer");
    const directions = [...host.querySelectorAll("a")].find((a) => a.textContent === "Directions");
    expect(directions?.getAttribute("href")).toBe(
      target === "device" ? links.device : links.directions,
    );
    expect(host.querySelector('a[href="tel:+3291234567"]')).not.toBeNull();
    expect(host.querySelector("img, iframe")).toBeNull();
    expect(host.textContent).toContain("Fast food");

    const { dialog } = await openQr(host);
    expect(dialog?.open).toBe(true);
    expect(decodeRendered(dialog!)).toBe(links.directions);
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(geolocation.getCurrentPosition).not.toHaveBeenCalled();
    expect(geolocation.watchPosition).not.toHaveBeenCalled();
    await unmount();
  },
);

test("directions QR dialog closes to the menu trigger and copies only on request", async () => {
  const writeText = vi.fn().mockResolvedValueOnce(undefined).mockRejectedValueOnce(new Error());
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
  const { host, unmount } = await mount(<PlaceItem result={result} newTab={false} />);
  const url = mapLinks(result.title, result.place!).directions;

  const { trigger, dialog } = await openQr(host);
  expect(dialog?.getAttribute("aria-labelledby")).toBeTruthy();
  expect(document.getElementById(dialog!.getAttribute("aria-labelledby")!)?.textContent).toBe(
    "Directions on your phone",
  );
  expect(dialog!.textContent).toContain(result.title);
  expect(dialog!.textContent).toContain("Scan to open Google Maps directions");
  expect(dialog!.querySelector("svg[role=img]")?.getAttribute("aria-label")).toBeTruthy();
  // Four light modules on every side.
  const size = Number(dialog!.querySelector("svg")!.getAttribute("viewBox")!.split(" ")[2]);
  for (const [, x, y, w] of dialog!
    .querySelector("path")!
    .getAttribute("d")!
    .matchAll(/M(\d+) (\d+)h(\d+)/g)) {
    expect(+x).toBeGreaterThanOrEqual(4);
    expect(+y).toBeGreaterThanOrEqual(4);
    expect(+x + +w).toBeLessThanOrEqual(size - 4);
    expect(+y).toBeLessThan(size - 4);
  }
  const fallback = dialog!.querySelector<HTMLAnchorElement>(`a[href="${url}"]`)!;
  expect(fallback.textContent).toBe(url);
  expect(fallback.rel).toContain("noreferrer");
  expect(writeText).not.toHaveBeenCalled();

  const button = (label: string) =>
    [...dialog!.querySelectorAll<HTMLButtonElement>("button")].find(
      (b) => b.textContent === label || b.getAttribute("aria-label") === label,
    )!;
  await act(async () => button("Copy directions link").click());
  expect(writeText).toHaveBeenLastCalledWith(url);
  expect(dialog!.querySelector('[role="status"]')?.textContent).toBe("Link copied");
  await act(async () => button("Copy directions link").click());
  expect(dialog!.querySelector('[role="status"]')?.textContent).toBe("Couldn't copy link");

  await act(async () => button("Close").click());
  expect(document.querySelector("dialog")).toBeNull();
  expect(document.activeElement).toBe(trigger);

  // Esc arrives as the dialog's cancel event.
  const reopened = await openQr(host);
  await act(async () => {
    reopened.dialog!.dispatchEvent(new Event("cancel", { cancelable: true }));
  });
  expect(document.querySelector("dialog")).toBeNull();
  expect(document.activeElement).toBe(trigger);

  // A native close that skips cancel (e.g. back gesture without user activation)
  // still resets state, so the action can open the dialog again.
  const native = await openQr(host);
  await act(async () => {
    native.dialog!.open = false;
    native.dialog!.dispatchEvent(new Event("close"));
  });
  expect(document.querySelector("dialog")).toBeNull();
  expect(document.activeElement).toBe(trigger);
  expect((await openQr(host)).dialog?.open).toBe(true);
  await unmount();
});

test("directions QR keeps the link and copy usable when generation fails", async () => {
  qr.fail = true;
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
  const { host, unmount } = await mount(<PlaceItem result={result} newTab={false} />);
  const url = mapLinks(result.title, result.place!).directions;
  const { dialog } = await openQr(host);
  expect(dialog!.querySelector("svg[role=img]")).toBeNull();
  // Nothing to scan, so the dialog describes the failure instead.
  expect(dialog!.textContent).not.toContain("Scan to open");
  expect(document.getElementById(dialog!.getAttribute("aria-describedby")!)?.textContent).toContain(
    "Couldn't create the QR code",
  );
  expect(dialog!.querySelector(`a[href="${url}"]`)).not.toBeNull();
  const copy = [...dialog!.querySelectorAll("button")].find(
    (b) => b.textContent === "Copy directions link",
  )!;
  await act(async () => copy.click());
  expect(writeText).toHaveBeenCalledWith(url);
  expect(dialog!.querySelector('[role="status"]')?.textContent).toBe("Link copied");
  await unmount();

  // No clipboard API at all still reports the failure.
  Object.defineProperty(navigator, "clipboard", { value: undefined, configurable: true });
  const bare = await mount(<PlaceItem result={result} newTab={false} />);
  const reopened = await openQr(bare.host);
  await act(async () =>
    [...reopened.dialog!.querySelectorAll("button")]
      .find((b) => b.textContent === "Copy directions link")!
      .click(),
  );
  expect(reopened.dialog!.querySelector('[role="status"]')?.textContent).toBe("Couldn't copy link");
  await bare.unmount();
});

test("places card: single place shares the QR action, the compact list does not", async () => {
  const second: Result = {
    ...result,
    id: "p2",
    title: "Harbour",
    place: { lat: -33.8567844, lon: 0 },
  };
  const card = (places: Result[]) => (
    <PlacesCard q="shop" places={places} pending={false} newTab={false} />
  );
  const single = await mount(card([second]));
  const { dialog } = await openQr(single.host);
  expect(dialog!.textContent).toContain("Harbour");
  expect(decodeRendered(dialog!)).toBe(
    "https://www.google.com/maps/dir/?api=1&destination=-33.8567844,0.0000000",
  );
  await single.unmount();

  const multi = await mount(card([result, second]));
  expect([...multi.host.querySelectorAll("button")].map((b) => b.textContent)).not.toContain(
    "Open in…",
  );
  await multi.unmount();
});

test("directions QR shows each place's own destination and needs coordinates", async () => {
  const other: Result = { ...result, id: "p2", title: "Other", place: { lat: 0, lon: -0.1275 } };
  const { host, unmount } = await mount(
    <>
      <PlaceItem result={result} newTab={false} />
      <PlaceItem result={other} newTab={false} />
    </>,
  );
  const [first, second] = host.querySelectorAll("article");
  let { dialog } = await openQr(first);
  expect(decodeRendered(dialog!)).toBe(mapLinks(result.title, result.place!).directions);
  await act(async () => dialog!.dispatchEvent(new Event("cancel", { cancelable: true })));
  ({ dialog } = await openQr(second));
  expect(dialog!.textContent).toContain("Other");
  expect(decodeRendered(dialog!)).toBe(
    "https://www.google.com/maps/dir/?api=1&destination=0.0000000,-0.1275000",
  );
  await act(async () => dialog!.dispatchEvent(new Event("cancel", { cancelable: true })));
  await unmount();

  const invalid = await mount(
    <PlaceItem result={{ ...result, place: { lat: Number.NaN, lon: 3 } }} newTab={false} />,
  );
  const { item } = await openQr(invalid.host);
  expect(item).toBeUndefined();
  expect(document.querySelector('[role="menu"]')?.textContent).toContain("Copy address");
  await invalid.unmount();
});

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
  // Directions carry only coordinates: no name, address or query.
  expect(mapLinks(result.title, { lat: -33.8567844, lon: 151.2152967 }).directions).toBe(
    "https://www.google.com/maps/dir/?api=1&destination=-33.8567844,151.2152967",
  );
  expect(mapLinks(result.title, { lat: 0, lon: 0 }).directions).toBe(
    "https://www.google.com/maps/dir/?api=1&destination=0.0000000,0.0000000",
  );
  expect(links.directions).not.toContain("Shop");
});

test.each([
  [0, 0, true],
  [-90, 180, true],
  [90.1, 0, false],
  [0, -180.5, false],
  [Number.NaN, 3, false],
  [3, Number.POSITIVE_INFINITY, false],
])("hasCoordinates(%s, %s) is %s", (lat, lon, ok) => {
  expect(hasCoordinates({ lat, lon })).toBe(ok);
});

test("Open at picker prefills the device clock, applies on Apply and discards on Esc", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date(2026, 10, 16, 9, 5));
  const onChange = vi.fn();
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  const draw = (value?: string) =>
    act(async () => root.render(<OpenAtPicker value={value} onChange={onChange} />));
  const trigger = () => host.querySelector("button")!;
  const date = () => document.querySelector<HTMLInputElement>('input[type="date"]');
  const button = (label: string) =>
    [...document.querySelectorAll("button")].find((b) => b.textContent === label);
  try {
    await draw();
    expect(trigger().textContent).toBe("Open at…");
    await act(async () => trigger().click());
    expect(date()?.value).toBe("2026-11-16");
    expect(document.body.textContent).toContain("Use the date and local time at the place.");
    expect(document.querySelector('[aria-label="Hour"]')?.textContent).toContain("09");
    expect(document.querySelector('[aria-label="Minute"]')?.textContent).toContain("05");
    expect(button("Clear")).toBeUndefined();
    await act(async () => button("Apply")!.click());
    expect(onChange).toHaveBeenLastCalledWith("2026-11-16T09:05");

    await draw("2028-02-29T19:30");
    expect(trigger().textContent).toBe("Open Tue 29 Feb 2028, 19:30");
    await act(async () => trigger().click());
    expect(date()?.value).toBe("2028-02-29");
    await act(async () => {
      const input = date()!;
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(
        input,
        "2028-03-01",
      );
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(date()?.value).toBe("2028-03-01");
    await act(async () =>
      date()!.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })),
    );
    await act(async () => trigger().click());
    expect(date()?.value).toBe("2028-02-29");
    // Back changes the applied value under the open form: close instead of keeping the old draft.
    await draw("2028-02-29T20:00");
    expect(date()).toBeNull();
    await act(async () => trigger().click());
    expect(document.querySelector('[aria-label="Hour"]')?.textContent).toContain("20");
    await act(async () => button("Clear")!.click());
    expect(onChange).toHaveBeenLastCalledWith(undefined);
    expect(onChange).toHaveBeenCalledTimes(2);
  } finally {
    vi.useRealTimers();
    await act(async () => root.unmount());
    host.remove();
  }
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
