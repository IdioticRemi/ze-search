// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, createRef } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import { DEFAULT_PREFS, prefsQuery } from "../lib/queries";
import { SearchBox, type SearchBoxHandle } from "./search-box";

const navigate = vi.hoisted(() => vi.fn());
vi.mock("@tanstack/react-router", () => ({ useNavigate: () => navigate }));
let qc: QueryClient;
let root: Root;
let container: HTMLDivElement;
let frames: FrameRequestCallback[];
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  frames = [];
  vi.stubGlobal("requestAnimationFrame", (callback: FrameRequestCallback) => frames.push(callback));
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  vi.stubGlobal("matchMedia", () => ({ matches: true }));
  navigate.mockClear();
  qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, favicons: false });
  container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  qc.clear();
  container.remove();
  vi.unstubAllGlobals();
});

test.each(["composing", "Safari 229"])(
  "%s keys leave IME candidates and the bang chip alone",
  async (mode) => {
    const ref = createRef<SearchBoxHandle>();
    qc.setQueryData(["suggest", "cats"], ["cats and dogs"]);
    qc.setQueryData(
      ["bangs", "suggest", "w"],
      [
        {
          trigger: "w",
          name: "Wikipedia",
          domain: "wikipedia.org",
          url: "https://wikipedia.org/{q}",
          source: "builtin",
        },
      ],
    );
    qc.setQueryData(["bangs", "lookup", "w"], {
      trigger: "w",
      name: "Wikipedia",
      domain: "wikipedia.org",
      url: "https://wikipedia.org/{q}",
      source: "builtin",
    });
    const render = (initial: string) =>
      act(async () =>
        root.render(
          <QueryClientProvider client={qc}>
            <SearchBox key={initial} initial={initial} ref={ref} />
          </QueryClientProvider>,
        ),
      );
    const send = async (input: HTMLTextAreaElement, key: string) => {
      const event = new KeyboardEvent("keydown", {
        key,
        bubbles: true,
        cancelable: true,
        isComposing: mode === "composing",
        keyCode: mode === "Safari 229" ? 229 : 0,
      });
      await act(async () => {
        input.dispatchEvent(event);
      });
      expect(event.defaultPrevented).toBe(false);
    };
    await render("cats");
    let input = container.querySelector("textarea")!;
    await act(async () => input.focus());
    for (const key of ["ArrowDown", "ArrowUp", "Escape", "Enter"]) {
      await send(input, key);
      expect(input.value).toBe("cats");
      expect(input.getAttribute("aria-expanded")).toBe("true");
      expect(document.activeElement).toBe(input);
    }
    expect(navigate).not.toHaveBeenCalled();
    await render("!w");
    input = container.querySelector("textarea")!;
    await act(async () => input.focus());
    await send(input, "Tab");
    expect(container.querySelector('[aria-label^="Bang active"]')).toBeNull();
    await act(async () => ref.current!.insertBang("w"));
    input.setSelectionRange(0, 0);
    await send(input, "Backspace");
    expect(container.querySelector('[aria-label^="Bang active"]')).not.toBeNull();
  },
);

test("Enter submits without a newline, pasted lines become spaces, and Backspace restores the bang", async () => {
  const ref = createRef<SearchBoxHandle>();
  qc.setQueryData(["bangs", "lookup", "w"], {
    trigger: "w",
    name: "Wikipedia",
    domain: "wikipedia.org",
    url: "https://wikipedia.org/{q}",
    source: "builtin",
  });
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <SearchBox initial="cats" ref={ref} />
      </QueryClientProvider>,
    ),
  );
  const input = container.querySelector("textarea")!;
  const enter = new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true });
  await act(async () => input.dispatchEvent(enter));
  expect(enter.defaultPrevented).toBe(true);
  expect(input.value).toBe("cats");
  expect(navigate).toHaveBeenCalledWith({ to: "/search", search: { q: "cats", type: undefined } });
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(
      input,
      "cats\nand\r\ndogs",
    );
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  expect(input.value).toBe("cats and dogs");
  await act(async () => ref.current!.insertBang("w"));
  expect(container.querySelector('[aria-label^="Bang active"]')).not.toBeNull();
  input.setSelectionRange(0, 0);
  const backspace = new KeyboardEvent("keydown", {
    key: "Backspace",
    bubbles: true,
    cancelable: true,
  });
  await act(async () => input.dispatchEvent(backspace));
  await act(async () => frames.splice(0).forEach((callback) => callback(0)));
  expect(backspace.defaultPrevented).toBe(true);
  expect(container.querySelector('[aria-label^="Bang active"]')).toBeNull();
  expect(input.value).toBe("!w cats and dogs");
  expect(input.selectionStart).toBe(2);
});
