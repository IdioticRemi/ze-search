// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import { useAIAnswer, type AnswerState } from "../lib/ai";
import { AIAnswer } from "./ai-answer";
import type { AISource } from "../gen/api";

vi.mock("../lib/ai", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/ai")>()),
  useAIAnswer: vi.fn(),
}));
let root: Root;
let container: HTMLDivElement;
let contentHeight: number;
let resize: () => void;
const meta = { model: "a-very-long-model-name", sources: [], cached: false };
const sources: AISource[] = Array.from({ length: 8 }, (_, i) => ({
  n: i + 1,
  title: `Source ${i + 1}`,
  url: `https://example.com/page-${i + 1}`,
  host: i === 2 ? "a-very-long-hostname.example.com" : "example.com",
}));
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
  document.body.append(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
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

test.each([4, 8])("%i sources disclose the remaining numbered pages on demand", async (count) => {
  await render({
    status: "done",
    meta: { ...meta, sources: sources.slice(0, count) },
    text: "An answer [8]",
  });
  const footer = container.querySelector("footer")!;
  const toggle = footer.querySelector("button")!;
  expect(toggle).not.toBeNull();
  expect(toggle.textContent).toContain(`and ${count - 3} other source${count === 4 ? "" : "s"}`);
  expect(toggle.getAttribute("aria-expanded")).toBe("false");
  const overflow = container.querySelector<HTMLElement>(
    `[id="${toggle.getAttribute("aria-controls")}"]`,
  )!;
  expect(overflow.hidden).toBe(true);
  expect(
    [...footer.querySelectorAll("a")].filter((link) => !link.closest("[hidden]")),
  ).toHaveLength(3);
  expect([...overflow.querySelectorAll("a")].map((link) => link.getAttribute("href"))).toEqual(
    sources.slice(3, count).map((source) => source.url),
  );
  expect([...footer.querySelectorAll("a, button")].map((element) => element.tagName)).toEqual([
    "A",
    "A",
    "A",
    "BUTTON",
    ...Array(count - 3).fill("A"),
  ]);
  // Same host, separate pages: preserve citation numbers and destinations.
  expect(
    [...footer.querySelectorAll("a")].map((link) => link.textContent?.match(/^\d+/)?.[0]),
  ).toEqual(sources.slice(0, count).map((source) => String(source.n)));
  expect([...footer.querySelectorAll("a")].map((link) => link.getAttribute("href"))).toEqual(
    sources.slice(0, count).map((source) => source.url),
  );
  toggle.focus();
  await act(async () => toggle.click());
  expect(document.activeElement).toBe(toggle);
  expect(toggle.getAttribute("aria-expanded")).toBe("true");
  expect(toggle.textContent).toContain("Show fewer sources");
  expect(overflow.hidden).toBe(false);
  await act(async () => toggle.click());
  expect(overflow.hidden).toBe(true);
  expect(toggle.getAttribute("aria-expanded")).toBe("false");
});

test.each([0, 1, 3])("%i sources need no disclosure button", async (count) => {
  await render(
    count === 0
      ? { status: "waiting" }
      : {
          status: "done",
          meta: { ...meta, sources: sources.slice(0, count) },
          text: "An answer",
        },
  );
  const footer = container.querySelector("footer")!;
  expect(footer.querySelector("button")).toBeNull();
  expect(footer.querySelectorAll("a")).toHaveLength(count);
  if (count === 0) expect(footer.textContent).toContain("Sources appear here");
});
