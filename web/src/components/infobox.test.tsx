// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import type { Infobox } from "../gen/api";
import { InfoboxCard } from "./results";

vi.mock("@tanstack/react-router", () => ({ Link: () => null }));

let container: HTMLElement;
let root: Root;
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  container = document.body.appendChild(document.createElement("div"));
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  vi.unstubAllGlobals();
});

const plain: Infobox = { title: "Cairo", content: "Capital of Egypt" };
const image = "/img?m=t&u=x&s=y";
const facts = Array.from({ length: 8 }, (_, i) => ({ label: `L${i}`, value: `V${i}` }));

const show = (box: Infobox, compact = false) =>
  act(async () => root.render(<InfoboxCard box={box} newTab={false} compact={compact} />));
const count = (sel: string) => container.querySelectorAll(sel).length;

test.each([false, true])(
  "without a photo or facts nothing is added (compact %s)",
  async (compact) => {
    await show(plain, compact);
    expect([count("img"), count("dl"), count("button")]).toEqual([0, 0, 0]);
  },
);

test("photo only: linked to its page, or unlinked without one", async () => {
  await show({ ...plain, image, url: "https://en.wikipedia.org/wiki/Cairo" });
  expect(container.querySelector("a:has(img)")?.getAttribute("href")).toBe(
    "https://en.wikipedia.org/wiki/Cairo",
  );
  await show({ ...plain, image });
  expect([count("img"), count("a"), count("dl")]).toEqual([1, 0, 0]);
});

test("facts only: compact cards hide them until expanded", async () => {
  await show({ ...plain, facts: facts.slice(0, 6) });
  expect([count("dt"), count("button"), count("img")]).toEqual([6, 0, 0]);
  await show({ ...plain, facts: facts.slice(0, 6) }, true);
  expect(count("dt")).toBe(0);
  await act(async () => container.querySelector("button")!.click());
  expect(count("dt")).toBe(6);
});

test("a broken photo is removed along with its link", async () => {
  await show({ ...plain, image, url: "https://en.wikipedia.org/wiki/Cairo" });
  await act(async () => container.querySelector("img")!.dispatchEvent(new Event("error")));
  expect([count("img"), count("a")]).toEqual([0, 0]);
  expect(container.textContent).toContain("Capital of Egypt");
});
