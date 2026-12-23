// @vitest-environment jsdom
import { notifyManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import type { Definition } from "../gen/api";
import { getDefinition } from "../lib/api";
import { DefinitionCard } from "./definition-card";

vi.mock("../lib/api", async (original) => ({
  ...(await original<typeof import("../lib/api")>()),
  getDefinition: vi.fn(),
}));

const sense = (definition: string, synonyms: string[] = []) => ({ definition, synonyms });
const run: Definition = {
  inflectedForm: "ran",
  groups: [
    {
      word: "run",
      partOfSpeech: "verb",
      senses: [sense("move fast", ["sprint"]), sense("flow"), sense("operate"), sense("extend")],
    },
    { word: "Run", partOfSpeech: "noun", senses: [sense("a river")] },
  ],
};
const sprint: Definition = {
  groups: [{ word: "sprint", partOfSpeech: "verb", senses: [sense("run very fast", ["run"])] }],
};

let root: Root;
let container: HTMLDivElement;
beforeEach(async () => {
  notifyManager.setScheduler(queueMicrotask);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.mocked(getDefinition).mockReset().mockResolvedValue(sprint);
  container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
  await act(async () =>
    root.render(
      <QueryClientProvider client={new QueryClient()}>
        <DefinitionCard definition={run} />
      </QueryClientProvider>,
    ),
  );
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  vi.unstubAllGlobals();
  notifyManager.setScheduler((callback) => setTimeout(callback, 0));
});

const text = () => container.textContent;
const press = (name: string) =>
  act(async () =>
    [...container.querySelectorAll("button")].find((b) => b.textContent === name)!.click(),
  );

test("groups meanings by part of speech and shows three until asked for more", async () => {
  expect([...container.querySelectorAll("h3")].map((h) => h.textContent)).toEqual([
    "verb",
    "Run · noun",
  ]);
  expect(text()).toContain("“ran” is a form of run");
  expect(text()).toContain("English only");
  expect(text()).not.toContain("extend");
  await press("Show more (1)");
  expect(text()).toContain("extend");
  await press("Show less");
  expect(text()).not.toContain("extend");
});

test("a synonym defines that word in place, and back returns", async () => {
  await press("sprint");
  expect(getDefinition).toHaveBeenCalledWith("sprint", expect.anything());
  expect(text()).toContain("run very fast");
  expect(document.activeElement?.textContent).toBe("sprint");
  await press("Back to run");
  expect(text()).toContain("move fast");
  expect(document.activeElement?.textContent).toBe("run");
});

test("a slow synonym doesn't take the focus from where the user went", async () => {
  let arrive: (d: Definition) => void;
  vi.mocked(getDefinition).mockReturnValueOnce(new Promise((resolve) => (arrive = resolve)));
  await press("sprint");
  const elsewhere = document.body.appendChild(document.createElement("input"));
  elsewhere.focus();
  await act(async () => arrive(sprint));
  expect(text()).toContain("run very fast");
  expect(document.activeElement).toBe(elsewhere);
  elsewhere.remove();
});

test("a failed lookup keeps the entry and can be retried", async () => {
  vi.mocked(getDefinition).mockRejectedValueOnce(new Error("offline"));
  await press("sprint");
  expect(container.querySelector('[role="alert"]')?.textContent).toContain("“sprint”");
  expect(text()).toContain("move fast");
  await press("sprint");
  expect(container.querySelector('[role="alert"]')).toBeNull();
  expect(text()).toContain("run very fast");
});
