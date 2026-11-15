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
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("requestAnimationFrame", (callback: FrameRequestCallback) => callback(0));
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
    const send = async (input: HTMLInputElement, key: string) => {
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
    let input = container.querySelector("input")!;
    await act(async () => input.focus());
    for (const key of ["ArrowDown", "ArrowUp", "Escape", "Enter"]) {
      await send(input, key);
      expect(input.value).toBe("cats");
      expect(input.getAttribute("aria-expanded")).toBe("true");
      expect(document.activeElement).toBe(input);
    }
    expect(navigate).not.toHaveBeenCalled();
    await render("!w");
    input = container.querySelector("input")!;
    await act(async () => input.focus());
    await send(input, "Tab");
    expect(container.querySelector('[aria-label^="Bang active"]')).toBeNull();
    await act(async () => ref.current!.insertBang("w"));
    input.setSelectionRange(0, 0);
    await send(input, "Backspace");
    expect(container.querySelector('[aria-label^="Bang active"]')).not.toBeNull();
  },
);
