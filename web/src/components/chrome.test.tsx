// @vitest-environment jsdom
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
