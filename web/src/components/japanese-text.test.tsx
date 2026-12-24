// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import { getReadings } from "../lib/api";
import { setReadings } from "../lib/device";
import { JapaneseText, ReadingsSwitch } from "./japanese-text";

vi.mock("../lib/api", async (original) => ({
  ...(await original<typeof import("../lib/api")>()),
  getReadings: vi.fn(),
}));

let root: Root;
let container: HTMLDivElement;
const ask = vi.mocked(getReadings);
const words = {
  available: true,
  words: [
    { ruby: [{ text: "駅", reading: "えき" }], lookup: "駅" },
    { ruby: [{ text: "は" }] },
    { ruby: [{ text: "近", reading: "ちか" }, { text: "く" }], lookup: "近く" },
  ],
};

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  localStorage.clear();
  ask.mockReset();
  container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  localStorage.clear();
  vi.unstubAllGlobals();
});

async function render(text: string) {
  await act(async () =>
    root.render(
      <QueryClientProvider client={new QueryClient()}>
        <JapaneseText text={text} />
        <ReadingsSwitch />
      </QueryClientProvider>,
    ),
  );
}
const button = (name: string) =>
  [...container.querySelectorAll("button")].find((b) => b.textContent === name)!;

test("nothing is analysed while readings are off, or without kanji", async () => {
  await render("駅は近く");
  expect(container.querySelector("p")!.textContent).toBe("駅は近く");
  await act(async () => setReadings("above"));
  expect(ask).toHaveBeenCalledTimes(1);
  await render("ひらがな");
  expect(ask).toHaveBeenCalledTimes(1);
});

test("switching readings off ends a request for them", async () => {
  ask.mockReturnValue(new Promise(() => {}));
  setReadings("above");
  await render("駅は近く");
  const signal = ask.mock.lastCall![1]!;
  expect(signal.aborted).toBe(false);
  await act(async () => button("Readings").click());
  expect(signal.aborted).toBe(true);
});

test("the switch brings readings back where they were", async () => {
  ask.mockResolvedValue(words);
  setReadings("below");
  await render("駅は近く");
  await vi.waitFor(() => expect(container.querySelectorAll("rt")).toHaveLength(2));
  await act(async () => button("Readings").click());
  expect(container.querySelector("rt")).toBeNull();
  expect(button("Readings").getAttribute("aria-pressed")).toBe("false");
  await act(async () => button("Readings").click());
  await vi.waitFor(() => expect(container.querySelector("p")!.dataset.readings).toBe("below"));
  expect(container.querySelectorAll("rt")).toHaveLength(2);
});

test("a failure or a missing dictionary keeps the text, and trying again can succeed", async () => {
  setReadings("above");
  ask.mockRejectedValueOnce(new Error("offline"));
  await render("駅は近く");
  await vi.waitFor(() => expect(container.textContent).toContain("couldn't be loaded"));
  expect(container.querySelector("p")!.textContent).toBe("駅は近く");
  ask.mockResolvedValueOnce({ available: false, words: [] });
  await act(async () => button("Try again").click());
  await vi.waitFor(() => expect(container.textContent).toContain("need the Japanese dictionary"));
  ask.mockResolvedValueOnce(words);
  await act(async () => button("Try again").click());
  await vi.waitFor(() => expect(container.querySelectorAll("rt")).toHaveLength(2));
});
