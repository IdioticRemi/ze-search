// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import type { JapaneseStatus } from "../gen/api";
import { JapaneseSection } from "./japanese-section";

let root: Root;
let container: HTMLDivElement;

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  vi.unstubAllGlobals();
});

async function render(status: JapaneseStatus, next = status) {
  const api = {
    queryKey: ["test"],
    get: vi.fn(() => Promise.resolve(status)),
    put: vi.fn(() => Promise.resolve(next)),
  };
  await act(async () =>
    root.render(
      <QueryClientProvider client={new QueryClient()}>
        <JapaneseSection api={api} />
      </QueryClientProvider>,
    ),
  );
  await vi.waitFor(() => expect(container.querySelector("[role=switch]")).not.toBeNull());
  return api;
}

const installed = {
  enabled: true,
  updating: false,
  installed: true,
  date: "2026-12-21",
  words: 219544,
  sizeBytes: 17251256,
  readings: true,
};

test("off: says what turning it on does, and nothing about a dictionary", async () => {
  await render({ enabled: false, updating: false, installed: false, readings: false });
  expect(container.textContent).toContain("GitHub sees this server's address");
  expect(container.querySelector("[role=status]")).toBeNull();
});

test("a failed update keeps the previous copy and can be retried", async () => {
  const api = await render({ ...installed, problem: "network" }, installed);
  expect(container.textContent).toContain("Couldn't download the dictionary from GitHub.");
  expect(container.textContent).toContain("Lookups keep using the previous copy.");
  const retry = [...container.querySelectorAll("button")].find(
    (b) => b.textContent === "Try again",
  );
  await act(async () => retry!.click());
  expect(api.put.mock.calls[0]).toEqual([{ enabled: true }, expect.anything()]);
  await vi.waitFor(() => expect(container.textContent).toContain("Check for updates"));
  expect(container.textContent).not.toContain("Couldn't download");
  expect(container.textContent).toContain("219,544 words, dictionary of 2026-12-21");
});

test("the first download shows progress without a second button", async () => {
  await render({ enabled: true, updating: true, installed: false, readings: false });
  expect(container.textContent).toContain("Downloading the dictionary…");
  expect(container.textContent).not.toContain("Check for updates");
});

test("a failed download of the readings leaves lookups alone and can be retried", async () => {
  const api = await render({ ...installed, readings: false, readingsProblem: "network" });
  expect(container.textContent).toContain("Readings above kanji: Couldn't download");
  expect(container.textContent).toContain("219,544 words");
  const retry = [...container.querySelectorAll("button")].find(
    (b) => b.textContent === "Try again",
  )!;
  await act(async () => retry.click());
  expect(api.put).toHaveBeenCalledTimes(1);
});
