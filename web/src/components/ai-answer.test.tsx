// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import { useAIAnswer, type AnswerState } from "../lib/ai";
import { AIAnswer } from "./ai-answer";

vi.mock("../lib/ai", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/ai")>()),
  useAIAnswer: vi.fn(),
}));
let root: Root;
let container: HTMLDivElement;
let contentHeight: number;
let resize: () => void;
const meta = { model: "a-very-long-model-name", sources: [], cached: false };
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal(
    "ResizeObserver",
    class {
      constructor(callback: () => void) {
        resize = callback;
      }
      observe() {}
      disconnect() {}
    },
  );
  contentHeight = 100;
  vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockImplementation(() => contentHeight);
  vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(168);
  container = document.createElement("div");
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});
async function render(state: AnswerState) {
  vi.mocked(useAIAnswer).mockReturnValue({ state, retry: vi.fn(), stop: vi.fn() });
  await act(async () =>
    root.render(
      <AIAnswer
        params={{ q: "question?" }}
        ready
        evidence="sources"
        favicons={false}
        newTab={false}
        model="test"
      />,
    ),
  );
}
test("a wrapping error exposes Show more even if the partial answer did not change", async () => {
  await render({ status: "streaming", meta, text: "A partial answer" });
  expect(container.textContent).not.toContain("Show more");
  contentHeight = 220;
  await render({
    status: "error",
    meta,
    text: "A partial answer",
    message: "The AI endpoint reported an error while answering.",
  });
  expect(container.textContent).toContain("Show more");
});
test("resizing rechecks whether the completed answer fits", async () => {
  await render({ status: "done", meta, text: "An answer that wraps on smaller screens" });
  expect(container.textContent).not.toContain("Show more");
  contentHeight = 220;
  await act(async () => resize());
  expect(container.textContent).toContain("Show more");
  contentHeight = 100;
  await act(async () => resize());
  expect(container.textContent).not.toContain("Show more");
});
