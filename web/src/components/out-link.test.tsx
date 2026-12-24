// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, test, vi } from "vite-plus/test";
import { FrontendsContext, useLoadedFrontends } from "../lib/frontends";
import { DEFAULT_PREFS, prefsQuery } from "../lib/queries";
import { OutLink } from "./out-link";

afterEach(() => vi.unstubAllGlobals());

function Page() {
  return (
    <FrontendsContext value={useLoadedFrontends()}>
      <OutLink url="https://site.example/a" newTab={false}>
        A
      </OutLink>
    </FrontendsContext>
  );
}

test("links wait for the rules, and never use those of the previous profile", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const qc = new QueryClient();
  const host = document.createElement("div");
  const root = createRoot(host);
  const href = () => host.querySelector("a")!.getAttribute("href");
  const settle = (change: () => void) =>
    act(async () => {
      change();
      await new Promise((r) => setTimeout(r, 5));
    });
  const load = (origin: string) =>
    qc.setQueryData(prefsQuery.queryKey, {
      ...DEFAULT_PREFS,
      frontends: [{ site: "site.example", origin }],
    });
  await settle(() =>
    root.render(
      <QueryClientProvider client={qc}>
        <Page />
      </QueryClientProvider>,
    ),
  );
  expect(href()).toBeNull();
  await settle(() => load("https://a.example"));
  expect(href()).toBe("https://a.example/a");
  await settle(() => qc.removeQueries({ queryKey: prefsQuery.queryKey }));
  expect(href()).toBeNull();
  await settle(() => load("https://b.example"));
  expect(href()).toBe("https://b.example/a");
  // Preferences that can't be loaded must not leave links dead.
  await settle(() => {
    qc.removeQueries({ queryKey: prefsQuery.queryKey });
    void qc
      .fetchQuery({ ...prefsQuery, queryFn: () => Promise.reject(new Error("down")), retry: false })
      .catch(() => {});
  });
  expect(href()).toBe("https://site.example/a");
  await settle(() => root.unmount());
});
