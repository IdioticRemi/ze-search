// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import { useAIAnswer, useAIFollowUps, type AnswerState, type FollowUpTurn } from "../lib/ai";
import { AIAnswer } from "./ai-answer";
import type { AISource } from "../gen/api";

vi.mock("../lib/ai", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/ai")>()),
  useAIAnswer: vi.fn(),
  useAIFollowUps: vi.fn(),
}));
// The router's Link needs a router; the href it would build is what matters here.
vi.mock("@tanstack/react-router", () => ({
  Link: ({ to, search, ...props }: { to: string; search: Record<string, string> }) => (
    <a href={`${to}?${new URLSearchParams(search).toString()}`} {...props} />
  ),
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
type FollowUps = ReturnType<typeof useAIFollowUps>;
async function render(
  state: AnswerState,
  followUps: Partial<FollowUps> = {},
  { readPages = false, deepen = vi.fn() } = {},
) {
  vi.mocked(useAIAnswer).mockReturnValue({ state, retry: vi.fn(), stop: vi.fn(), deepen });
  vi.mocked(useAIFollowUps).mockReturnValue({
    turns: [],
    streaming: false,
    limitReached: false,
    ask: vi.fn(),
    retry: vi.fn(),
    stop: vi.fn(),
    ...followUps,
  });
  await act(async () =>
    root.render(
      <AIAnswer
        params={{ q: "question?" }}
        ready
        evidence="sources"
        favicons={false}
        newTab={false}
        model="test"
        readPages={readPages}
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
  if (count === 0) expect(footer.textContent).toBe("");
});

const field = () =>
  container.querySelector<HTMLInputElement>("input[placeholder='Ask a follow-up']");
const body = () => container.querySelector("section > div.relative")!;

test("the follow-up field appears only once the first answer is done, without taking focus", async () => {
  const states: AnswerState[] = [
    { status: "waiting" },
    { status: "streaming", meta, text: "Partial" },
    { status: "error", meta, text: "", message: "Failed." },
  ];
  const rows = () => [...container.querySelector("section")!.children].map((el) => el.className);
  let before: string[] = [];
  for (const state of states) {
    await render(state);
    expect(field()).toBeNull();
    before = rows();
  }
  // The row is reserved from the first render, so the field appearing moves nothing.
  await render({ status: "done", meta, text: "Done" });
  expect(field()).not.toBeNull();
  expect(rows()).toEqual(before);
  expect(document.activeElement).not.toBe(field());
});

test("sending a follow-up expands the panel and ignores blank or concurrent sends", async () => {
  const ask = vi.fn();
  await render({ status: "done", meta, text: "Done" }, { ask });
  expect(body().className).toContain("h-[10.5rem]");
  const input = field()!;
  const form = input.closest("form")!;
  await act(async () => form.requestSubmit());
  expect(ask).not.toHaveBeenCalled();
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(
      input,
      "And why?",
    );
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await act(async () => form.requestSubmit());
  expect(ask).toHaveBeenCalledWith("And why?");
  expect(body().className).toContain("min-h-[10.5rem]");
  expect(field()!.value).toBe("");

  const busyAsk = vi.fn();
  await render({ status: "done", meta, text: "Done" }, { ask: busyAsk, streaming: true });
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(
      field()!,
      "Again?",
    );
    field()!.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await act(async () => field()!.closest("form")!.requestSubmit());
  expect(busyAsk).not.toHaveBeenCalled();
});

test("a failed follow-up keeps earlier turns and offers Retry on that turn only", async () => {
  const retry = vi.fn();
  const turns: FollowUpTurn[] = [
    {
      question: "First follow-up?",
      status: "done",
      text: "Kept answer [2]",
      meta: { ...meta, sources },
    },
    {
      question: "Second follow-up?",
      status: "error",
      text: "",
      message: "The AI endpoint took too long to answer.",
    },
  ];
  await render({ status: "done", meta: { ...meta, sources }, text: "Done" }, { turns, retry });
  const text = container.textContent!;
  expect(text).toContain("Done");
  expect(text).toContain("First follow-up?");
  expect(text).toContain("Kept answer");
  expect(container.querySelector("section a[href='https://example.com/page-2']")).not.toBeNull();
  expect(container.querySelector("[role=alert]")!.textContent).toBe(
    "The AI endpoint took too long to answer.",
  );
  const retryButton = container.querySelector<HTMLButtonElement>(
    "button[aria-label='Try this follow-up again']",
  )!;
  await act(async () => retryButton.click());
  expect(retry).toHaveBeenCalledOnce();
  // "Search for this instead" runs the follow-up as a new search with AI.
  const links = [...container.querySelectorAll("a")].filter(
    (a) => a.textContent === "Search for this instead",
  );
  expect(links.map((a) => a.getAttribute("href"))).toEqual(["/search?q=First+follow-up%3F&ai=1"]);
});

test("changed sources are cited against the turn's own list", async () => {
  const updated = sources.map((s) => ({ ...s, url: s.url + "?new" }));
  await render(
    { status: "done", meta: { ...meta, sources }, text: "Done" },
    {
      turns: [
        { question: "Q?", status: "done", text: "See [1]", meta: { ...meta, sources: updated } },
      ],
    },
  );
  expect(container.textContent).toContain(
    "The search results changed. Citations below refer to the updated list.",
  );
  expect(container.querySelector("a[href='https://example.com/page-1?new']")).not.toBeNull();
});

test("the limit replaces the field, and Stop applies to a streaming follow-up", async () => {
  await render({ status: "done", meta, text: "Done" }, { limitReached: true });
  expect(field()).toBeNull();
  expect(container.textContent).toContain(
    "Follow-up limit reached. Start a new search to continue.",
  );

  const stop = vi.fn();
  await render(
    { status: "done", meta, text: "Done" },
    { streaming: true, stop, turns: [{ question: "Q?", status: "streaming", text: "Part" }] },
  );
  await act(async () =>
    container.querySelector<HTMLButtonElement>("button[aria-label='Stop generating']")!.click(),
  );
  expect(stop).toHaveBeenCalledOnce();
});

test("Go deeper: offered on a finished snippet answer when enabled, then reading, read marks and the fallback line", async () => {
  const deepen = vi.fn();
  const done = { status: "done" as const, meta: { ...meta, sources }, text: "Snippet answer" };
  const button = () =>
    [...container.querySelectorAll("button")].find((b) => b.textContent?.includes("Go deeper"));
  await render(done);
  expect(button()).toBeUndefined(); // setting off
  await render(done, {}, { readPages: true, deepen });
  await act(async () => button()!.click());
  expect(deepen).toHaveBeenCalledOnce();
  expect(document.activeElement).toBe(container.querySelector("section"));
  expect(body().className).toContain("min-h-[10.5rem]");
  for (const state of [
    { status: "streaming" as const, meta, text: "" },
    { ...done, read: [1] },
    { ...done, unreadable: true },
  ]) {
    await render(state, {}, { readPages: true });
    expect(button()).toBeUndefined();
  }
  await render(
    done,
    { turns: [{ question: "Q?", status: "done", text: "A" }] },
    { readPages: true },
  );
  expect(button()).toBeUndefined(); // the thread follows the snippet answer

  await render({ ...done, status: "streaming", text: "", reading: 3 }, {}, { readPages: true });
  expect(container.textContent).toContain("Reading 3 pages…");
  expect(container.querySelector("button[aria-label='Stop generating']")).not.toBeNull();

  await render({ ...done, text: "Deep answer [1]", read: [1, 3] }, {}, { readPages: true });
  const marked = [...container.querySelectorAll("footer a")]
    .filter((a) => a.textContent?.includes("(page read)"))
    .map((a) => a.getAttribute("href"));
  expect(marked).toEqual([sources[0].url, sources[2].url]);

  await render({ ...done, unreadable: true }, {}, { readPages: true });
  expect(container.textContent).toContain("Snippet answer");
  expect(container.textContent).toContain(
    "Couldn't read the pages. This answer is from search snippets.",
  );
});
