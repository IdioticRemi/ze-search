// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import type { TranslateAnswer, Translation } from "../gen/api";
import { ApiError, translateText } from "../lib/api";
import TranslationCard from "./translation-card";

vi.mock("../lib/api", async (original) => ({
  ...(await original<typeof import("../lib/api")>()),
  translateText: vi.fn(),
}));

let root: Root;
let container: HTMLDivElement;
const ask = vi.mocked(translateText);

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  ask.mockReset();
  container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  vi.unstubAllGlobals();
});

const request: Translation = {
  text: "where is it",
  from: "en",
  to: "ja",
  held: true,
  service: true,
};
const answer = (over: Partial<TranslateAnswer>): TranslateAnswer => ({
  engine: "service",
  text: "どこですか",
  from: "en",
  to: "ja",
  entries: [],
  ...over,
});

async function render(translation = request) {
  await act(async () =>
    root.render(
      <QueryClientProvider client={new QueryClient()}>
        <TranslationCard translation={translation} />
      </QueryClientProvider>,
    ),
  );
}
const button = (name: string) =>
  [...container.querySelectorAll("button")].find(
    (b) => b.getAttribute("aria-label") === name || b.textContent === name,
  )!;
const lastAsked = () => ask.mock.lastCall![0];

test("a failure says why, and trying again can succeed", async () => {
  ask.mockRejectedValueOnce(new ApiError(502, "translate_unreachable", "It can't be reached."));
  await render();
  await vi.waitFor(() => expect(container.querySelector("[role=alert]")).not.toBeNull());
  expect(container.textContent).toContain("It can't be reached.");
  expect(ask).toHaveBeenCalledTimes(1);

  ask.mockResolvedValue(answer({ text: "<b>どこ</b>" }));
  await act(async () => button("Try again").click());
  await vi.waitFor(() => expect(container.textContent).toContain("<b>どこ</b>"));
  expect(container.querySelector("b")).toBeNull();
  expect(container.querySelector("[role=alert]")).toBeNull();
  expect(container.querySelector("p[lang=ja]")?.textContent).toBe("<b>どこ</b>");
});

test("swapping translates the translation back", async () => {
  ask.mockResolvedValue(answer({}));
  await render();
  await vi.waitFor(() => expect(container.textContent).toContain("どこですか"));
  await act(async () => button("Swap languages").click());
  expect(lastAsked()).toEqual({ text: "どこですか", from: "ja", to: "en" });
});

test("a detected language is named and can be swapped, an unknown one can't", async () => {
  ask.mockResolvedValue(answer({ from: "auto", text: "hello", to: "en" }));
  await render({ ...request, text: "hallo", from: "auto", to: "en" });
  await vi.waitFor(() => expect(container.textContent).toContain("hello"));
  await act(async () => button("Swap languages").click());
  expect(ask).toHaveBeenCalledTimes(1);

  await act(async () => root.render(null));
  ask.mockResolvedValue(answer({ from: "nl", text: "hello", to: "en" }));
  await render({ ...request, text: "hallo", from: "auto", to: "en" });
  await vi.waitFor(() => expect(container.textContent).toContain("Dutch (detected)"));
  await act(async () => button("Swap languages").click());
  expect(lastAsked()).toEqual({ text: "hello", from: "en", to: "nl" });
});

test("without a service, the dictionary's answer has no languages to choose", async () => {
  ask.mockResolvedValue(
    answer({
      engine: "dictionary",
      text: "",
      entries: [
        {
          kanji: "猫",
          kana: "ねこ",
          ruby: [{ text: "猫", reading: "ねこ" }],
          romaji: "neko",
          otherReadings: [],
          senses: [{ partsOfSpeech: ["noun"], meanings: ["cat"], notes: [] }],
        },
      ],
    }),
  );
  await render({ ...request, text: "cat", service: false });
  await vi.waitFor(() => expect(container.querySelector("h2")?.textContent).toBe("猫"));
  expect(container.textContent).toContain("JMdict");
  expect(container.querySelector("[role=combobox]")).toBeNull();
  expect(button("Swap languages")).toBeUndefined();
});
