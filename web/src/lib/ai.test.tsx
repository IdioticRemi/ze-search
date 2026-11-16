// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, useEffect } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import type { Result } from "../gen/api";
import { aiEvidence, useAIAnswer, type AnswerState } from "./ai";

const result: Result = {
  id: "one",
  kind: "web",
  title: "Original title",
  url: "https://example.com/",
  host: "example.com",
  displayUrl: "example.com",
  snippet: "Original snippet",
  sources: [],
};

class Stream extends EventTarget {
  static instances: Stream[] = [];
  closed = false;
  constructor(_url: string) {
    super();
    Stream.instances.push(this);
  }
  close() {
    this.closed = true;
  }
  send(type: string, data?: unknown) {
    this.dispatchEvent(new MessageEvent(type, { data: JSON.stringify(data) }));
  }
}
let qc: QueryClient;
let root: Root;
let container: HTMLDivElement;
let state: AnswerState;
function Harness({ ready, evidence }: { ready: boolean; evidence: string }) {
  const answer = useAIAnswer({ q: "A question?" }, ready, "test", evidence).state;
  useEffect(() => {
    state = answer;
  }, [answer]);
  return null;
}
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("EventSource", Stream);
  Stream.instances = [];
  qc = new QueryClient();
  container = document.createElement("div");
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  qc.clear();
  vi.unstubAllGlobals();
});
async function render(ready: boolean, evidence: string, key = evidence) {
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <Harness key={key} ready={ready} evidence={evidence} />
      </QueryClientProvider>,
    ),
  );
}
async function finish() {
  await act(async () => {
    const stream = Stream.instances.at(-1)!;
    stream.send("meta", { model: "test", sources: [], cached: false });
    stream.send("delta", { text: "An answer" });
    stream.send("done", {});
  });
  expect(state.status).toBe("done");
}
test("cached answers wait for refreshed search evidence before replaying", async () => {
  await render(true, "original");
  await finish();
  await render(false, "original", "revisit");
  expect(state.status).toBe("waiting");
  await render(true, "original", "revisit");
  expect(state.status).toBe("done");
  expect(Stream.instances).toHaveLength(1);
});
test.each(["title", "url", "snippet"] as const)(
  "changed %s starts a new answer instead of replaying stale citations",
  async (field) => {
    await render(true, aiEvidence([result]));
    await finish();
    await render(true, aiEvidence([{ ...result, [field]: "Changed evidence" }]));
    expect(state.status).toBe("waiting");
    expect(Stream.instances).toHaveLength(2);
  },
);

test("AI evidence skips unreliable results before taking eight sources", () => {
  const results = Array.from({ length: 10 }, (_, i) => ({
    ...result,
    url: `https://site${i}.com`,
    title: `Result ${i}`,
    tags: i === 0 || i === 5 ? ["unreliable"] : ["paywall"],
  }));
  expect(JSON.parse(aiEvidence(results))).toEqual(
    results
      .filter((r) => !r.tags.includes("unreliable"))
      .slice(0, 8)
      .map(({ url, title, snippet }) => [url, title, snippet]),
  );
  expect(aiEvidence([{ ...result, tags: ["unreliable", "trusted"] }])).toBe("[]");
});
