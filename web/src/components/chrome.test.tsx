// @vitest-environment jsdom
/// <reference types="node" />
import { readFileSync } from "node:fs";
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from "@tanstack/react-router";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import { BackLink } from "./chrome";

const styles = readFileSync("src/index.css", "utf8");

let root: Root;
let container: HTMLDivElement;

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
});

afterEach(() => {
  act(() => root.unmount());
  container.remove();
  vi.unstubAllGlobals();
});

function setup(initial: string) {
  const rootRoute = createRootRoute({ component: Outlet });
  const routes = [
    createRoute({ getParentRoute: () => rootRoute, path: "/", component: () => <p>home</p> }),
    createRoute({
      getParentRoute: () => rootRoute,
      path: "/search",
      component: () => <p>results</p>,
    }),
    createRoute({
      getParentRoute: () => rootRoute,
      path: "/settings",
      component: () => <BackLink label="Back" />,
    }),
  ];
  return createRouter({
    routeTree: rootRoute.addChildren(routes),
    history: createMemoryHistory({ initialEntries: [initial] }),
  });
}

async function clickBack() {
  await act(async () => {
    container.querySelector<HTMLAnchorElement>("a[aria-label=Back]")!.click();
  });
  // history.back() settles asynchronously.
  await act(async () => {});
}

test.each([
  {
    name: "returns to the search the user came from",
    from: "/search?q=rust",
    want: "/search?q=rust",
  },
  { name: "falls back to home when opened directly", from: null, want: "/" },
])("$name", async ({ from, want }) => {
  const router = setup(from ?? "/settings");
  await act(async () => root.render(<RouterProvider router={router} />));
  if (from) await act(() => router.navigate({ to: "/settings" }));
  expect(router.state.location.pathname).toBe("/settings");

  await clickBack();

  expect(router.state.location.href).toBe(want);
});

// WCAG contrast uses linear sRGB luminance, converted here from the actual tokens.
function luminance([lightness, chroma, hue]: number[]) {
  const a = chroma * Math.cos((hue * Math.PI) / 180);
  const b = chroma * Math.sin((hue * Math.PI) / 180);
  const l = (lightness + 0.3963377774 * a + 0.2158037573 * b) ** 3;
  const m = (lightness - 0.1055613458 * a - 0.0638541728 * b) ** 3;
  const s = (lightness - 0.0894841775 * a - 1.291485548 * b) ** 3;
  const rgb = [
    4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
    -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
    -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
  ];
  return rgb.reduce(
    (sum, value, i) => sum + Math.max(0, Math.min(1, value)) * [0.2126, 0.7152, 0.0722][i],
    0,
  );
}

test.each(["light", "dark", "black"])(
  "%s brand text and off switches meet contrast thresholds",
  (theme) => {
    const light = /:root\s*{([^}]+)}/.exec(styles)![1];
    const dark = /\.dark\s*{([^}]+)}/.exec(styles)![1];
    const black = /\.dark\.black\s*{([^}]+)}/.exec(styles)![1];
    const tokens = light + (theme !== "light" ? dark : "") + (theme === "black" ? black : "");
    const color = (name: string) => {
      const matches = [...tokens.matchAll(new RegExp(`--ze-${name}: oklch\\(([^)]+)\\)`, "g"))];
      return luminance(matches.at(-1)![1].split(" ").map(Number));
    };
    const contrast = (a: number, b: number) => (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
    expect(contrast(color("on-accent"), color("accent"))).toBeGreaterThanOrEqual(4.5);
    expect(contrast(color("muted"), color("surface"))).toBeGreaterThanOrEqual(3);
  },
);
