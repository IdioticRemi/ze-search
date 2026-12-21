// @vitest-environment jsdom
import { notifyManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import { authSessionQuery } from "../lib/auth";
import {
  clearInMemorySearchHistory,
  getHistoryState,
  recordSearchHistory,
  setSearchHistoryEnabled,
} from "../lib/history";
import { HistorySection } from "./history-section";

const PROF_A = "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa";
const PROF_B = "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb";

let qc: QueryClient;
let root: Root;
let container: HTMLDivElement;

beforeEach(() => {
  localStorage.clear();
  clearInMemorySearchHistory();
  notifyManager.setScheduler(queueMicrotask);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
});

afterEach(async () => {
  await act(async () => root.unmount());
  qc.clear();
  container.remove();
  localStorage.clear();
  clearInMemorySearchHistory();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  notifyManager.setScheduler((cb) => setTimeout(cb, 0));
});

async function render(keyMode: boolean, profileId?: string) {
  qc.setQueryData(
    authSessionQuery.queryKey,
    keyMode
      ? { authMode: "key", authenticated: true, profileId }
      : { authMode: "none", authenticated: true },
  );
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <HistorySection key={profileId ?? "none"} keyMode={keyMode} />
      </QueryClientProvider>,
    ),
  );
}

test("explains retention and shared-device visibility before enabling, then allows remove, clear, and purge", async () => {
  await render(false);
  const toggle = () =>
    container.querySelector<HTMLButtonElement>(
      '[role="switch"][aria-label="Save recent searches on this device"]',
    )!;
  expect(toggle().getAttribute("aria-checked")).toBe("false");

  // First click opens disclosure instead of enabling immediately.
  await act(async () => toggle().click());
  expect(toggle().getAttribute("aria-checked")).toBe("false");
  const notice = container.querySelector('[aria-label="Local search history notice"]')!;
  expect(notice.textContent).toContain("50 submitted search terms for 30 days");
  expect(notice.textContent).toContain("Shared devices");

  // Cancel keeps it off.
  await act(async () =>
    [...container.querySelectorAll("button")].find((b) => b.textContent === "Cancel")!.click(),
  );
  expect(getHistoryState("none").enabled).toBe(false);

  // Confirm enables.
  await act(async () => toggle().click());
  await act(async () =>
    [...container.querySelectorAll("button")]
      .find((b) => b.textContent === "Enable on this device")!
      .click(),
  );
  expect(toggle().getAttribute("aria-checked")).toBe("true");
  expect(container.textContent).toContain("No saved searches yet.");

  await act(async () => {
    recordSearchHistory("none", "rust axum");
    recordSearchHistory("none", "sqlite wal");
  });
  expect(container.textContent).toContain("2 of 50 saved");

  await act(async () =>
    container
      .querySelector<HTMLButtonElement>('[aria-label="Remove rust axum from history"]')!
      .click(),
  );
  expect(container.textContent).toContain("1 of 50 saved");
  expect(container.textContent).not.toContain("rust axum");

  await act(async () =>
    [...container.querySelectorAll("button")].find((b) => b.textContent === "Clear all")!.click(),
  );
  expect(container.textContent).toContain("0 of 50 saved");

  // Disabling immediately purges.
  await act(async () => {
    recordSearchHistory("none", "gone on disable");
  });
  await act(async () => toggle().click());
  expect(toggle().getAttribute("aria-checked")).toBe("false");
  expect(getHistoryState("none").enabled).toBe(false);
  expect(localStorage.length).toBe(0);
});

test("storage failure on enable fails closed and shows an alert", async () => {
  await render(true, PROF_A);
  const toggle = container.querySelector<HTMLButtonElement>('[role="switch"]')!;
  await act(async () => toggle.click());
  expect(container.textContent).toContain("Profile lifecycle");

  const setSpy = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new Error("denied");
  });
  await act(async () =>
    [...container.querySelectorAll("button")]
      .find((b) => b.textContent === "Enable on this device")!
      .click(),
  );
  setSpy.mockRestore();
  expect(toggle.getAttribute("aria-checked")).toBe("false");
  expect(container.querySelector('[role="alert"]')?.textContent).toContain(
    "Browser storage is unavailable",
  );
});

test("switching profiles isolates entries completely", async () => {
  setSearchHistoryEnabled(PROF_A, true);
  recordSearchHistory(PROF_A, "profile a secret");

  await render(true, PROF_A);
  expect(container.textContent).toContain("profile a secret");

  await render(true, PROF_B);
  expect(container.textContent).not.toContain("profile a secret");
  expect(container.querySelector('[role="switch"]')?.getAttribute("aria-checked")).toBe("false");
});

test("failed remove, clear, and disable report errors honestly without hiding readable data", async () => {
  setSearchHistoryEnabled("none", true);
  recordSearchHistory("none", "first item");
  recordSearchHistory("none", "second item");
  await render(false);

  const setSpy = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new Error("quota");
  });
  const removeSpy = vi.spyOn(Storage.prototype, "removeItem").mockImplementation(() => {
    throw new Error("denied");
  });

  // Failed remove.
  await act(async () =>
    container
      .querySelector<HTMLButtonElement>('[aria-label="Remove first item from history"]')!
      .click(),
  );
  expect(container.querySelector('[role="alert"]')?.textContent).toContain(
    "Could not remove this entry",
  );
  expect(container.textContent).not.toContain("Entry removed");
  expect(container.textContent).toContain("first item");
  expect(container.textContent).toContain("2 of 50 saved");

  // Failed clear all.
  await act(async () =>
    [...container.querySelectorAll("button")].find((b) => b.textContent === "Clear all")!.click(),
  );
  expect(container.querySelector('[role="alert"]')?.textContent).toContain(
    "Could not clear saved history",
  );
  expect(container.textContent).not.toContain("History cleared");
  expect(container.textContent).toContain("first item");

  // Failed disable.
  const toggle = container.querySelector<HTMLButtonElement>('[role="switch"]')!;
  await act(async () => toggle.click());
  expect(container.querySelector('[role="alert"]')?.textContent).toContain(
    "Could not remove saved history",
  );
  expect(container.textContent).not.toContain("Turned off and cleared");
  expect(toggle.getAttribute("aria-checked")).toBe("true");
  expect(container.textContent).toContain("second item");

  // When removeItem works on Clear all fallback, report honestly that history was cleared and turned off.
  removeSpy.mockRestore();
  await act(async () =>
    [...container.querySelectorAll("button")].find((b) => b.textContent === "Clear all")!.click(),
  );
  setSpy.mockRestore();
  expect(container.textContent).toContain("History cleared and turned off");
  expect(container.querySelector('[role="switch"]')?.getAttribute("aria-checked")).toBe("false");
  expect(localStorage.length).toBe(0);
});
