// @vitest-environment jsdom
import { notifyManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, createRef, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import type { AlertItem, AlertsStatus, Watch } from "../gen/api";
import { AlertsLink } from "../components/chrome";
import { WatchDialog } from "../components/watch-dialog";
import {
  createWatch,
  deleteWatch,
  getAlertsSummary,
  listAlertItems,
  listWatches,
  markAlertItemsRead,
  setWatchPaused,
} from "../lib/api";
import { authSessionQuery } from "../lib/auth";
import { readAlertsHints } from "../lib/device";
import { DEFAULT_PREFS, prefsQuery } from "../lib/queries";
import { AlertsPage } from "./alerts";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ children, to, ...props }: { children: ReactNode; to: string }) => {
    const { search: _search, ...rest } = props as Record<string, unknown>;
    return (
      <a href={to} {...rest}>
        {children}
      </a>
    );
  },
  useCanGoBack: () => false,
  useRouter: () => ({ history: { back: vi.fn() } }),
}));

const status: AlertsStatus = {
  available: true,
  frequency: "daily",
  maxWatches: 20,
  verticals: [
    {
      vertical: "web",
      available: true,
      providers: [{ type: "searxng", name: "SearXNG", privacyNote: "Your own instance." }],
      excluded: [{ type: "brave", name: "Brave Search", reason: "metered" }],
    },
    {
      vertical: "news",
      available: false,
      reason: "tab_disabled",
      providers: [],
      excluded: [],
    },
  ],
};

const watch: Watch = {
  id: 1,
  query: "rust async",
  vertical: "web",
  providers: ["searxng"],
  frequency: "daily",
  paused: false,
  status: "ok",
  lastCheckedAt: "2026-12-20T08:00:00Z",
  nextCheckAt: "2099-12-21T08:00:00Z",
  unread: 1,
  latestItemId: 11,
  items: 2,
  createdAt: "2026-12-19T08:00:00Z",
};

const items: AlertItem[] = [
  {
    id: 11,
    watchId: 1,
    query: "rust async",
    vertical: "web",
    title: "Brand new post",
    url: "https://new.example/post",
    host: "new.example",
    displayUrl: "new.example › post",
    snippet: "Fresh snippet",
    foundAt: "2026-12-20T08:00:00Z",
    read: false,
  },
  {
    id: 10,
    watchId: 1,
    query: "rust async",
    vertical: "web",
    title: "Older post",
    url: "https://old.example/post",
    host: "old.example",
    displayUrl: "old.example",
    snippet: "",
    foundAt: "2026-12-19T08:00:00Z",
    read: true,
  },
];

vi.mock("../lib/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/api")>()),
  getAuthSession: () => Promise.resolve({ authMode: "none", authenticated: true }),
  getAlertsStatus: vi.fn(() => Promise.resolve(status)),
  getAlertsSummary: vi.fn(() => Promise.resolve({ watches: 1, unread: 3 })),
  listWatches: vi.fn(() => Promise.resolve([watch])),
  listAlertItems: vi.fn(() => Promise.resolve({ items, unread: 1, latestId: 11 })),
  markAlertItemsRead: vi.fn(() => Promise.resolve({ watches: 1, unread: 0 })),
  setWatchPaused: vi.fn((id: number, paused: boolean) => Promise.resolve({ ...watch, id, paused })),
  deleteWatch: vi.fn(() => Promise.resolve()),
  checkWatchNow: vi.fn(() => Promise.resolve(watch)),
  createWatch: vi.fn((w: { query: string }) =>
    Promise.resolve({ ...watch, id: 2, query: w.query, status: "pending" }),
  ),
}));

let qc: QueryClient;
let root: Root;
let host: HTMLDivElement;

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  notifyManager.setScheduler(queueMicrotask);
  Object.assign(HTMLDialogElement.prototype, {
    showModal(this: HTMLDialogElement) {
      this.open = true;
    },
    close(this: HTMLDialogElement) {
      this.open = false;
    },
  });
  localStorage.clear();
  qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  qc.setQueryData(authSessionQuery.queryKey, { authMode: "none", authenticated: true });
  qc.setQueryData(prefsQuery.queryKey, DEFAULT_PREFS);
  host = document.body.appendChild(document.createElement("div"));
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  document.body.replaceChildren();
  // Also drops unused mockResolvedValueOnce values, so one failing test can't
  // leak its responses into the next.
  vi.resetAllMocks();
  vi.unstubAllGlobals();
});

async function render(ui: ReactNode) {
  await act(async () => root.render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>));
  await act(async () => {});
}

const byText = (text: string, sel = "button") =>
  [...document.querySelectorAll<HTMLElement>(sel)].find((el) => el.textContent?.includes(text));

test("inbox lists new links, marks them read and manages watches", async () => {
  await render(<AlertsPage />);
  expect(document.title).toBe("Alerts (1) – ze-search");
  expect(host.textContent).toContain("(1 unread)");
  const link = byText("Brand new post", "a") as HTMLAnchorElement;
  expect(link.href).toBe("https://new.example/post");
  expect(link.rel).toContain("noreferrer");
  expect(link.textContent).toContain("Unread:");
  expect(host.textContent).toContain("From “rust async”");
  // Listing a watch remembers that this profile has alerts (for the header badge).
  expect(readAlertsHints()).toEqual(["local"]);

  // Opening an item (here with a middle click) marks it read with a request
  // that survives leaving the page.
  await act(async () =>
    link.dispatchEvent(new MouseEvent("auxclick", { button: 1, bubbles: true })),
  );
  expect(markAlertItemsRead).toHaveBeenCalledWith({ ids: [11] }, true);

  await act(async () => byText("Mark read")!.click());
  expect(markAlertItemsRead).toHaveBeenCalledWith({ ids: [11] }, false);

  await act(async () => byText("Mark all read")!.click());
  expect(markAlertItemsRead).toHaveBeenCalledWith({ all: true }, false);

  await act(async () => byText("Pause")!.click());
  expect(setWatchPaused).toHaveBeenCalledWith(1, true);
  expect(host.textContent).toContain("Paused “rust async”.");

  await act(async () => byText("Delete")!.click());
  expect(deleteWatch).toHaveBeenCalledWith(1);
  expect(host.textContent).toContain("Deleted “rust async” and its links.");
});

test("older inbox items load in pages", async () => {
  vi.mocked(listAlertItems)
    .mockResolvedValueOnce({ items: [items[0]!], unread: 1, latestId: 11, more: true })
    .mockResolvedValueOnce({ items: [items[1]!], unread: 1, latestId: 11 });
  await render(<AlertsPage />);
  expect(byText("Older post", "a")).toBeUndefined();
  await act(async () => byText("Show older links")!.click());
  expect(listAlertItems).toHaveBeenLastCalledWith({ unread: false, before: 11 });
  const titles = [...document.querySelectorAll("li a")].map((a) => a.textContent);
  expect(titles.filter((t) => t?.includes("Brand new post"))).toHaveLength(1);
  expect(byText("Older post", "a")).toBeDefined();
  expect(byText("Show older links")).toBeUndefined();
});

test("reloads the inbox whenever a check finished between the two loads", async () => {
  // The inbox loaded before the run committed; the watch list after it.
  const behind = { items: [items[1]!], unread: 0, latestId: 10 };
  const caughtUp = { items: [{ ...items[0]!, read: false }, items[1]!], unread: 1, latestId: 11 };
  vi.mocked(listWatches)
    .mockResolvedValueOnce([watch])
    .mockResolvedValueOnce([watch])
    .mockResolvedValueOnce([{ ...watch, unread: 0 }])
    .mockResolvedValueOnce([watch])
    .mockResolvedValueOnce([watch]);
  vi.mocked(listAlertItems)
    .mockResolvedValueOnce(behind)
    .mockResolvedValueOnce(caughtUp)
    .mockResolvedValueOnce({ items: [items[1]!], unread: 0, latestId: 11 })
    .mockResolvedValueOnce(behind)
    .mockResolvedValueOnce(caughtUp);
  await render(<AlertsPage />);
  await act(async () => {});
  expect(listAlertItems).toHaveBeenCalledTimes(2);
  expect(byText("Brand new post", "a")).toBeDefined();

  // Read and in sync again; then the same race happens once more.
  await act(async () => qc.invalidateQueries({ queryKey: ["alerts"] }));
  await act(async () => {});
  await act(async () => qc.invalidateQueries({ queryKey: ["alerts"] }));
  await act(async () => {});
  expect(listAlertItems).toHaveBeenCalledTimes(5);
  expect(byText("Brand new post", "a")).toBeDefined();
});

test("reloads the inbox when a full watch added and pruned a link at once", async () => {
  // Same unread count on both sides, but the watch list knows a newer item.
  vi.mocked(listWatches)
    .mockResolvedValueOnce([{ ...watch, latestItemId: 12 }])
    .mockResolvedValueOnce([{ ...watch, latestItemId: 12 }]);
  vi.mocked(listAlertItems)
    .mockResolvedValueOnce({ items, unread: 1, latestId: 11 })
    .mockResolvedValueOnce({ items, unread: 1, latestId: 12 });
  await render(<AlertsPage />);
  await act(async () => {});
  expect(listAlertItems).toHaveBeenCalledTimes(2);
});

test("an unavailable watch never suggests deleting it before eligibility is known", async () => {
  const { getAlertsStatus } = await import("../lib/api");
  vi.mocked(getAlertsStatus).mockReturnValueOnce(new Promise(() => {}));
  vi.mocked(listWatches).mockResolvedValueOnce([
    { ...watch, status: "unavailable", providers: ["gone"] },
  ]);
  await render(<AlertsPage />);
  const line = document.querySelector('[data-testid="watch-status"]')!.textContent;
  expect(line).toContain("Couldn't run at the last check");
  expect(line).not.toContain("Delete it");
});

test("a failed status refresh doesn't keep advising deletion from stale data", async () => {
  const { getAlertsStatus } = await import("../lib/api");
  vi.mocked(listWatches).mockResolvedValue([
    { ...watch, status: "unavailable", providers: ["gone"] },
  ]);
  await render(<AlertsPage />);
  const line = () => document.querySelector('[data-testid="watch-status"]')!.textContent;
  expect(line()).toContain("Delete it");
  vi.mocked(getAlertsStatus).mockRejectedValueOnce(new Error("offline"));
  await act(async () => qc.invalidateQueries({ queryKey: ["alerts", "status"] }));
  await act(async () => {});
  expect(line()).not.toContain("Delete it");
});

test("explains when there is nothing to show", async () => {
  vi.mocked(listWatches).mockResolvedValueOnce([]);
  vi.mocked(listAlertItems).mockResolvedValueOnce({ items: [], unread: 0, latestId: 0 });
  await render(<AlertsPage />);
  expect(host.textContent).toContain("You're not watching any searches.");
  expect(host.textContent).toContain("choose Watch on the results");
  expect(readAlertsHints()).toEqual([]);
});

test("explains an installation that can't protect watched searches", async () => {
  const { getAlertsStatus } = await import("../lib/api");
  vi.mocked(getAlertsStatus).mockResolvedValueOnce({
    ...status,
    available: false,
    reason: "storage_unprotected",
  });
  await render(<AlertsPage />);
  expect(document.querySelector('[role="alert"]')?.textContent).toContain("ZE_SECRET_KEY");
});

test("watch dialog shows exactly what will happen before opting in", async () => {
  const trigger = createRef<HTMLElement>();
  const onClose = vi.fn();
  await render(
    <WatchDialog query="  rust   async " vertical="web" returnFocus={trigger} onClose={onClose} />,
  );
  const dialog = document.querySelector("dialog")!;
  expect(dialog.open).toBe(true);
  expect(dialog.querySelector('[data-testid="watch-query"]')!.textContent).toBe("rust async");
  expect(dialog.textContent).toContain("Once a day");
  expect(dialog.textContent).toContain("no email or notifications");
  expect(dialog.textContent).toContain("SearXNG");
  expect(dialog.textContent).toContain("Brave Search (charges per search)");
  expect(dialog.textContent).toContain("no paid providers are used");
  expect(dialog.textContent).toContain("The server stores no other searches you run");
  expect(createWatch).not.toHaveBeenCalled();

  await act(async () => byText("Watch daily")!.click());
  // The confirmation names the providers it showed.
  expect(createWatch).toHaveBeenCalledWith({
    query: "rust async",
    vertical: "web",
    confirm: true,
    providers: ["searxng"],
  });
  expect(dialog.textContent).toContain("Watching this search");
  expect(readAlertsHints()).toEqual(["local"]);
});

test("watch dialog refuses tabs where watches can't run", async () => {
  await render(
    <WatchDialog query="elections" vertical="news" returnFocus={createRef()} onClose={vi.fn()} />,
  );
  const confirm = byText("Watch daily") as HTMLButtonElement;
  expect(confirm.disabled).toBe(true);
  expect(document.querySelector('dialog [role="alert"]')?.textContent).toContain(
    "The News tab is turned off",
  );
});

test("header link never asks for alerts without a watch on this device", async () => {
  await render(<AlertsLink />);
  expect(getAlertsSummary).not.toHaveBeenCalled();
  expect(host.querySelector("a")!.getAttribute("aria-label")).toBe("Alerts");

  localStorage.setItem("ze.alerts.watching", JSON.stringify(["local"]));
  await act(async () => root.unmount());
  root = createRoot(host);
  await render(<AlertsLink />);
  expect(getAlertsSummary).toHaveBeenCalledTimes(1);
  expect(host.querySelector("a")!.getAttribute("aria-label")).toBe("Alerts, 3 unread");
});
