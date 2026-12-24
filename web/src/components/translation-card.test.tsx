// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import type { TranslateAnswer, Translation } from "../gen/api";
import { ApiError, getAIStatus, streamAITranslation, translateText } from "../lib/api";
import { clearProfileClientState } from "../lib/auth";
import TranslationCard from "./translation-card";

vi.mock("../lib/api", async (original) => ({
  ...(await original<typeof import("../lib/api")>()),
  translateText: vi.fn(),
  getAIStatus: vi.fn(),
  streamAITranslation: vi.fn(),
}));

let root: Root;
let container: HTMLDivElement;
const ask = vi.mocked(translateText);
const askAI = vi.mocked(streamAITranslation);

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  ask.mockReset();
  askAI.mockReset();
  askAI.mockReturnValue(new Promise(() => {}));
  vi.mocked(getAIStatus).mockResolvedValue({ enabled: false, readPages: false });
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
    (b) => b.getAttribute("aria-label") === name || b.textContent?.trim() === name,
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

const aiOn = () => vi.mocked(getAIStatus).mockResolvedValue({ enabled: true, readPages: false });
/** Sends an event of the request that the nth press made. */
const send = (nth: number, event: string, data: unknown) =>
  act(async () => askAI.mock.calls[nth][2]({ event, data: JSON.stringify(data) }));
const aborted = (nth: number) => askAI.mock.calls[nth][1].aborted;

test("AI actions only show when AI is configured", async () => {
  ask.mockResolvedValue(answer({}));
  await render();
  await vi.waitFor(() => expect(container.textContent).toContain("どこですか"));
  expect(button("Polite")).toBeUndefined();
});

test("each action asks once, with four values, and plain text comes back", async () => {
  aiOn();
  ask.mockResolvedValue(answer({}));
  await render();
  await vi.waitFor(() => expect(button("Polite")).toBeDefined());
  expect(askAI).not.toHaveBeenCalled();

  await act(async () => {
    button("Polite").click();
    button("Polite").click();
  });
  expect(askAI).toHaveBeenCalledTimes(1);
  expect(askAI.mock.calls[0][0]).toEqual({
    action: "polite",
    phrase: "where is it",
    translation: "どこですか",
    from: "en",
    to: "ja",
  });
  await send(0, "meta", { model: "some-model", lang: "ja" });
  await send(0, "delta", { text: "<b>どこ" });
  await send(0, "delta", { text: "でしょうか</b>\n" });
  // A press right when it finishes doesn't ask again.
  await act(async () => {
    askAI.mock.calls[0][2]({ event: "done", data: "{}" });
    button("Polite").click();
  });
  expect(askAI).toHaveBeenCalledTimes(1);
  expect(container.textContent).toContain("Polite version by AIsome-model");
  expect(container.textContent).toContain("<b>どこでしょうか</b>");
  expect(container.textContent).toContain("どこですか");
  expect(container.querySelector("b")).toBeNull();

  // Another action, and back: the first answer is still there.
  await act(async () => button("Explain").click());
  await send(1, "meta", { model: "some-model", lang: "en" });
  await send(1, "delta", { text: "どこ means where." });
  await send(1, "done", {});
  expect(container.querySelector("p[lang=en] span[lang=ja]")?.textContent).toBe("どこ");
  await act(async () => button("Polite").click());
  expect(container.textContent).toContain("<b>どこでしょうか</b>");
  expect(askAI).toHaveBeenCalledTimes(2);
});

test("stopping, switching, swapping and signing out end the request", async () => {
  aiOn();
  ask.mockResolvedValue(answer({}));
  await render();
  await vi.waitFor(() => expect(button("Polite")).toBeDefined());

  await act(async () => button("Polite").click());
  await send(0, "meta", { model: "", lang: "ja" });
  await send(0, "delta", { text: "どちら" });
  await act(async () => button("Stop generating").click());
  expect(aborted(0)).toBe(true);
  await send(0, "delta", { text: "too-late" });
  expect(container.textContent).toContain("どちらStopped.");
  await act(async () => button("Ask again").click());
  expect(askAI).toHaveBeenCalledTimes(2);

  await act(async () => button("Casual").click());
  expect(aborted(1)).toBe(true);
  await send(1, "delta", { text: "too-late" });
  await send(2, "error", { code: "ai_failed", message: "Couldn't reach the AI endpoint." });
  expect(container.querySelector("[role=alert]")?.textContent).toBe(
    "Couldn't reach the AI endpoint.",
  );
  expect(container.textContent).not.toContain("too-late");

  await act(async () => button("Explain").click());
  await act(async () => button("Swap languages").click());
  await vi.waitFor(() => expect(ask).toHaveBeenCalledTimes(2));
  expect(aborted(3)).toBe(true);
  await vi.waitFor(() => expect(button("Explain")).toBeDefined());
  expect(button("Explain").getAttribute("aria-pressed")).toBe("false");
  expect(button("Stop generating")).toBeUndefined();

  await act(async () => button("Explain").click());
  await send(4, "delta", { text: "private" });
  await act(async () => clearProfileClientState(new QueryClient(), false));
  expect(aborted(4)).toBe(true);
  await send(4, "delta", { text: "private" });
  expect(container.textContent).not.toContain("private");
  expect(askAI).toHaveBeenCalledTimes(5);
});

test("a Japanese word is copied and sent as its meanings, and swapped as one of them", async () => {
  aiOn();
  const writeText = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal("navigator", { clipboard: { writeText } });
  ask.mockResolvedValue(
    answer({
      engine: "dictionary",
      text: "",
      from: "ja",
      to: "en",
      entries: [
        {
          kanji: "猫",
          kana: "ねこ",
          ruby: [{ text: "猫", reading: "ねこ" }],
          romaji: "neko",
          otherReadings: [],
          senses: [
            {
              partsOfSpeech: ["noun"],
              meanings: ["cat (esp. the domestic cat)", "feline"],
              notes: [],
            },
          ],
        },
      ],
    }),
  );
  await render({ ...request, text: "猫", from: "ja", to: "en" });
  await vi.waitFor(() => expect(button("Explain")).toBeDefined());
  await act(async () => button("Explain").click());
  expect(askAI.mock.calls[0][0]).toMatchObject({
    phrase: "猫",
    translation: "cat (esp. the domestic cat); feline",
  });

  await act(async () => button("Copy").click());
  expect(writeText).toHaveBeenCalledWith("cat (esp. the domestic cat); feline");
  await act(async () => button("Swap languages").click());
  expect(lastAsked()).toEqual({ text: "cat", from: "en", to: "ja" });
});
