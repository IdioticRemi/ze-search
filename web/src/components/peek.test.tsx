// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import type { PeekArticle, PeekBlock, Result } from "../gen/api";
import { ApiError, peekPage } from "../lib/api";
import { usePeek } from "../lib/peek";
import { PeekPanel, PeekText } from "./peek";

vi.mock("../lib/api", async (original) => ({
  ...(await original<typeof import("../lib/api")>()),
  peekPage: vi.fn(),
}));

const result = (id: string, extra: Partial<Result> = {}): Result => ({
  id,
  kind: "web",
  title: `Title ${id}`,
  url: `https://${id}.example/`,
  host: `${id}.example`,
  displayUrl: `${id}.example`,
  snippet: "",
  sources: [],
  peek: `sig-${id}`,
  ...extra,
});
const article = (text: string): PeekArticle => ({
  host: "a.example",
  truncated: false,
  blocks: [{ kind: "paragraph", spans: [{ text }] }],
});
const results = [result("a"), result("b"), result("c", { url: "http://c.example/", peek: "" })];

function Harness({ scope = "one", enabled = true }: { scope?: string; enabled?: boolean }) {
  const peek = usePeek(scope, enabled);
  return (
    <>
      {results.map((r) => (
        <article key={r.id} data-result data-peeked={peek.current?.result.id === r.id || undefined}>
          <a href={r.url} data-result-link>
            {r.title}
          </a>
          <button type="button" data-row={r.id} onClick={() => peek.load(r)}>
            Peek
          </button>
        </article>
      ))}
      <PeekPanel peek={peek} results={results} newTab={false} />
    </>
  );
}

let root: Root;
let container: HTMLElement;
beforeEach(() => {
  container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
});
afterEach(() => {
  act(() => root.unmount());
  container.remove();
  vi.mocked(peekPage).mockReset();
});

const render = (props: { scope?: string; enabled?: boolean } = {}) =>
  act(async () => root.render(<Harness {...props} />));
const press = (id: string) =>
  act(async () => container.querySelector<HTMLElement>(`[data-row=${id}]`)!.click());
const panel = () => container.querySelector("[data-peek-panel]");

test("nothing is requested until a press, and each press asks once", async () => {
  vi.mocked(peekPage).mockReturnValue(new Promise(() => {}));
  await render();
  container.querySelector<HTMLElement>("[data-row=a]")!.focus();
  expect(peekPage).not.toHaveBeenCalled();
  await press("a");
  await press("a"); // still loading: a double click is one press
  expect(peekPage).toHaveBeenCalledTimes(1);
  expect(peekPage).toHaveBeenCalledWith("https://a.example/", "sig-a", expect.any(AbortSignal));
  expect(document.activeElement?.textContent).toBe("Title a");
});

test("moving on cancels the first page, and its late answer is ignored", async () => {
  const answers: ((a: PeekArticle) => void)[] = [];
  vi.mocked(peekPage).mockImplementation(() => new Promise((done) => answers.push(done)));
  await render();
  await press("a");
  await press("b");
  expect(vi.mocked(peekPage).mock.calls[0][2].aborted).toBe(true);
  await act(async () => answers[1](article("Text of b")));
  await act(async () => answers[0](article("Text of a")));
  expect(panel()?.textContent).toContain("Text of b");
  expect(panel()?.textContent).not.toContain("Text of a");
});

test("a timeout offers another press, a refusal doesn't", async () => {
  vi.mocked(peekPage).mockRejectedValueOnce(new ApiError(422, "timeout", "Too slow."));
  await render();
  await press("a");
  expect(panel()?.querySelector("[role=alert]")?.textContent).toContain("Too slow.");
  expect(peekPage).toHaveBeenCalledTimes(1); // no automatic retry
  vi.mocked(peekPage).mockResolvedValueOnce(article("It worked"));
  const retry = [...panel()!.querySelectorAll("button")].find(
    (b) => b.textContent?.trim() === "Try again",
  );
  await act(async () => retry!.click());
  expect(panel()?.textContent).toContain("It worked");

  vi.mocked(peekPage).mockRejectedValueOnce(new ApiError(422, "site_refused", "Refused."));
  await press("b");
  expect(panel()?.textContent).toContain("Refused.");
  expect(panel()?.textContent).not.toContain("Try again");
});

test("a plain-http result is explained without a request", async () => {
  await render();
  await press("c");
  expect(panel()?.textContent).toContain("doesn't use a secure (https) connection");
  expect(peekPage).not.toHaveBeenCalled();
});

test("Escape closes the panel and returns to the result; a new search closes it too", async () => {
  vi.mocked(peekPage).mockResolvedValue(article("Text"));
  await render();
  await press("b");
  await act(async () =>
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })),
  );
  expect(panel()).toBeNull();
  expect(document.activeElement?.textContent).toBe("Title b");

  await press("a");
  await render({ scope: "two" });
  expect(panel()).toBeNull();
  await press("a");
  await render({ scope: "two", enabled: false });
  expect(panel()).toBeNull();
});

test("page text never becomes markup, and unsafe links are plain text", async () => {
  const hostile: PeekBlock[] = [
    { kind: "heading", level: 1, spans: [{ text: "<img src=x onerror=alert(1)>" }] },
    {
      kind: "paragraph",
      spans: [
        { text: "<script>alert(1)</script>" },
        { text: "bad", href: "javascript:alert(1)" },
        { text: "data", href: "data:text/html,x" },
        { text: "good", href: "https://ok.example/" },
      ],
    },
    { kind: "item", level: 1, number: 2, spans: [{ text: "one" }] },
    { kind: "item", level: 9, spans: [{ text: "deep" }] },
    { kind: "code", spans: [{ text: "a\n  b" }] },
    { kind: "quote", spans: [{ text: "quoted" }] },
  ];
  await act(async () => root.render(<PeekText blocks={hostile} newTab={false} />));
  expect(container.querySelector("script, img")).toBeNull();
  expect([...container.querySelectorAll("a")].map((a) => a.getAttribute("href"))).toEqual([
    "https://ok.example/",
  ]);
  expect(container.querySelector("a")?.getAttribute("rel")).toBe("noreferrer");
  expect(container.querySelector("h3")?.textContent).toContain("onerror");
  expect(container.querySelectorAll("li")).toHaveLength(2);
  expect(container.querySelector("pre")?.textContent).toBe("a\n  b");
});
