// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, useEffect } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import type { AIFollowUpRequest, Result } from "../gen/api";
import type { SearchLanguage } from "./languages";
import { aiEvidence, invalidateResults, useAIAnswer, useAIFollowUps, type AnswerState } from "./ai";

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
  readonly url: string;
  constructor(url: string) {
    super();
    this.url = url;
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

test("AI evidence skips Brave-sourced results (including Brave-first merges) and keeps SearXNG-first merges", () => {
  const braveOnly: Result = {
    ...result,
    id: "brave-1",
    url: "https://brave-only.example/",
    title: "Brave Title",
    snippet: "Brave Snippet",
    sources: [{ provider: "brave" }],
  };
  const braveFirstMerged: Result = {
    ...result,
    id: "brave-first",
    url: "https://brave-first.example/",
    title: "Brave First Title",
    snippet: "Brave First Snippet",
    sources: [{ provider: "brave" }, { provider: "searxng", engines: ["google"] }],
  };
  const searxFirstMerged: Result = {
    ...result,
    id: "merged-1",
    url: "https://merged.example/",
    title: "Merged Title",
    snippet: "Merged Snippet",
    sources: [{ provider: "searxng", engines: ["google"] }, { provider: "brave" }],
  };
  const ev = aiEvidence([braveOnly, braveFirstMerged, searxFirstMerged]);
  expect(ev).not.toContain("Brave Title");
  expect(ev).not.toContain("Brave First Title");
  expect(ev).toContain("Merged Title");
});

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

// ---- follow-ups ----

type Call = {
  body: AIFollowUpRequest;
  signal: AbortSignal;
  send: (e: string, d: unknown) => void;
  close: () => void;
};
let calls: Call[];
let thread: ReturnType<typeof useAIFollowUps>;
let firstAnswer: ReturnType<typeof useAIAnswer>;
function ThreadHarness({ ready = true, lang }: { ready?: boolean; lang?: SearchLanguage }) {
  const a = useAIAnswer({ q: "A question?", time: "week", lang }, ready, "test", "ev");
  const t = useAIFollowUps({ q: "A question?", time: "week", lang }, "test", "ev", a.state);
  useEffect(() => {
    state = a.state;
    firstAnswer = a;
    thread = t;
  });
  return null;
}
function stubFetch() {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (_url: string, init: RequestInit) => {
      let ctrl!: ReadableStreamDefaultController<Uint8Array>;
      const body = new ReadableStream<Uint8Array>({ start: (c) => void (ctrl = c) });
      init.signal!.addEventListener("abort", () =>
        ctrl.error(new DOMException("Aborted", "AbortError")),
      );
      calls.push({
        body: JSON.parse(init.body as string) as AIFollowUpRequest,
        signal: init.signal!,
        send: (e, d) =>
          ctrl.enqueue(new TextEncoder().encode(`event: ${e}\ndata: ${JSON.stringify(d)}\n\n`)),
        close: () => ctrl.close(),
      });
      return new Response(body, { status: 200 });
    }),
  );
}
async function renderThread(key = "a", ready = true, lang?: SearchLanguage) {
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <ThreadHarness key={key} ready={ready} lang={lang} />
      </QueryClientProvider>,
    ),
  );
}
async function answerFollowUp(call: Call, text: string) {
  await act(async () => {
    call.send("meta", { model: "test", sources: [], cached: false });
    call.send("delta", { text });
    call.send("done", {});
    call.close();
  });
  await vi.waitFor(() => expect(thread.turns.at(-1)?.status).toBe("done"));
}

test("follow-ups send the whole thread, clip old answers and restore from memory", async () => {
  stubFetch();
  await renderThread();
  await act(async () => thread.ask("too early?"));
  expect(calls).toHaveLength(0);
  const long = "é".repeat(8100);
  await act(async () => {
    const s = Stream.instances.at(-1)!;
    s.send("meta", { model: "test", sources: [], cached: false });
    s.send("delta", { text: long });
    s.send("done", {});
  });
  await act(async () => thread.ask("  first?  "));
  await act(async () => thread.ask("double submit?"));
  expect(calls).toHaveLength(1);
  expect(calls[0].body).toEqual({
    q: "A question?",
    time: "week",
    messages: [
      { role: "assistant", content: "é".repeat(8000) },
      { role: "user", content: "first?" },
    ],
  });
  await answerFollowUp(calls[0], "One [1]");
  await act(async () => thread.ask("second?"));
  expect(calls[1].body.messages.slice(1)).toEqual([
    { role: "user", content: "first?" },
    { role: "assistant", content: "One [1]" },
    { role: "user", content: "second?" },
  ]);
  await answerFollowUp(calls[1], "Two");

  // Back to the same search: the thread comes back without any request.
  await renderThread("b");
  expect(thread.turns.map((t) => [t.question, t.text])).toEqual([
    ["first?", "One [1]"],
    ["second?", "Two"],
  ]);
  expect(calls).toHaveLength(2);
  expect(Stream.instances).toHaveLength(1);
  // If the first answer itself expired, it streams again: don't hang the old thread under it.
  const firstAnswer = qc
    .getQueryCache()
    .findAll({ queryKey: ["ai", "answer"] })
    .find((q) => q.queryKey.length === 5 && q.queryKey[4] === "ev")!;
  qc.removeQueries({ queryKey: firstAnswer.queryKey, exact: true });
  await renderThread("expired");
  expect(thread.turns).toEqual([]);
  // A new search (or any results invalidation) drops it.
  invalidateResults(qc);
  await renderThread("c");
  expect(thread.turns).toEqual([]);
});

test("Stop aborts the request; Retry resends the same thread; the limit is five", async () => {
  stubFetch();
  await renderThread();
  await finish();
  await act(async () => thread.ask("q1"));
  await act(async () => calls[0].send("delta", { text: "Part" }));
  await vi.waitFor(() => expect(thread.turns[0].text).toBe("Part"));
  await act(async () => thread.stop());
  expect(calls[0].signal.aborted).toBe(true);
  expect(thread.turns[0]).toMatchObject({ status: "error", message: "Stopped.", text: "Part" });
  await act(async () => thread.retry());
  expect(calls[1].body).toEqual(calls[0].body);
  await act(async () => {
    calls[1].send("error", { code: "ai_busy", message: "Too many AI requests right now." });
    calls[1].close();
  });
  await vi.waitFor(() => expect(thread.turns[0].message).toBe("Too many AI requests right now."));
  // A new question replaces the failed turn, so the thread still alternates.
  await act(async () => thread.ask("q1 again"));
  expect(calls[2].body.messages.map((m) => m.role)).toEqual(["assistant", "user"]);
  await answerFollowUp(calls[2], "a1");
  for (let i = 2; i <= 5; i++) {
    expect(thread.limitReached).toBe(false);
    await act(async () => thread.ask(`q${i}`));
    await answerFollowUp(calls.at(-1)!, `a${i}`);
  }
  expect(thread.limitReached).toBe(true);
  await act(async () => thread.ask("q6"));
  expect(calls).toHaveLength(7);
});

test("two sends in one batch start one request; leaving mid-answer keeps the question as stopped", async () => {
  stubFetch();
  await renderThread();
  await finish();
  await act(async () => {
    thread.ask("one?");
    thread.ask("two?");
  });
  expect(calls).toHaveLength(1);
  await act(async () => calls[0].send("delta", { text: "Part" }));
  await vi.waitFor(() => expect(thread.turns[0].text).toBe("Part"));
  await act(async () => root.render(<QueryClientProvider client={qc}>{null}</QueryClientProvider>));
  expect(calls[0].signal.aborted).toBe(true);
  await renderThread("back");
  expect(thread.turns).toEqual([
    expect.objectContaining({
      question: "one?",
      status: "error",
      message: "Stopped.",
      text: "Part",
    }),
  ]);
});

test("invalidation while the panel is open drops the thread and keeps late replies out of the cache", async () => {
  stubFetch();
  await renderThread();
  await finish();
  await act(async () => thread.ask("first?"));
  await answerFollowUp(calls[0], "One");
  await act(async () => thread.ask("second?"));
  await act(async () => invalidateResults(qc));
  expect(thread.turns).toEqual([]);
  expect(calls[1].signal.aborted).toBe(true);
  // The aborted request settles later; it must not write the old thread back.
  await act(async () => {
    await Promise.resolve();
  });
  expect(thread.turns).toEqual([]);
  // The open panel still observes its (now empty) entries; none may hold data.
  expect(
    qc
      .getQueryCache()
      .findAll({ queryKey: ["ai", "answer"] })
      .filter((q) => q.state.data !== undefined),
  ).toEqual([]);
});

test("an open thread survives cache garbage collection; an orphaned one never comes back", async () => {
  vi.useFakeTimers();
  try {
    stubFetch();
    await renderThread();
    await finish();
    await act(async () => thread.ask("first?"));
    await answerFollowUp(calls[0], "One");
    // Unobserved entries would be collected long before this.
    await act(async () => {
      vi.advanceTimersByTime(60 * 60_000);
    });
    expect(thread.turns.map((t) => t.text)).toEqual(["One"]);

    // Closed panel; the first answer expires before its thread.
    await act(async () =>
      root.render(<QueryClientProvider client={qc}>{null}</QueryClientProvider>),
    );
    const firstAnswer = qc
      .getQueryCache()
      .findAll({ queryKey: ["ai", "answer"] })
      .find((q) => q.queryKey.length === 5 && q.queryKey[4] === "ev")!;
    qc.removeQueries({ queryKey: firstAnswer.queryKey, exact: true });
    await renderThread("back");
    expect(thread.turns).toEqual([]);
    await finish(); // a regenerated answer
    await renderThread("again");
    expect(thread.turns).toEqual([]);
  } finally {
    vi.useRealTimers();
  }
});

test("after a successful Retry, a search refresh replays the answer and keeps its thread", async () => {
  stubFetch();
  await renderThread();
  await act(async () => {
    Stream.instances.at(-1)!.send("error", { code: "ai_busy", message: "Busy." });
  });
  expect(state.status).toBe("error");
  await act(async () => firstAnswer.retry());
  await finish();
  await act(async () => thread.ask("first?"));
  await answerFollowUp(calls[0], "One");
  const streams = Stream.instances.length;
  await renderThread("a", false);
  await renderThread("a", true);
  expect(Stream.instances).toHaveLength(streams);
  expect(state.status).toBe("done");
  expect(thread.turns.map((t) => t.text)).toEqual(["One"]);
});

// ---- Go deeper ----

let answer: ReturnType<typeof useAIAnswer>;
function DeepHarness({ ready = true }: { ready?: boolean }) {
  const a = useAIAnswer({ q: "A question?" }, ready, "test", "deep-ev");
  useEffect(() => {
    state = a.state;
    answer = a;
  });
  return null;
}
async function renderDeep(key = "a", ready = true) {
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <DeepHarness key={key} ready={ready} />
      </QueryClientProvider>,
    ),
  );
}
const snippet = {
  model: "test",
  sources: [{ n: 1, title: "A", url: "https://a/", host: "a" }],
  cached: false,
};
async function snippetAnswer() {
  await renderDeep();
  await act(async () => {
    const s = Stream.instances.at(-1)!;
    s.send("meta", snippet);
    s.send("delta", { text: "Snippet answer" });
    s.send("done", {});
  });
}

test("Go deeper streams a page-based answer that replaces the snippet answer in the cache", async () => {
  await snippetAnswer();
  await act(async () => {
    answer.deepen();
    answer.deepen(); // a double press makes one request
  });
  expect(Stream.instances).toHaveLength(2);
  const deep = Stream.instances[1];
  expect(deep.url).toContain("&deep=1");
  expect(state).toMatchObject({ status: "streaming", text: "", reading: 0 });
  await act(async () => {
    deep.send("meta", snippet);
    deep.send("status", { reading: 3 });
  });
  expect(state).toMatchObject({ reading: 3 });
  await act(async () => {
    deep.send("status", { read: [1, 3] });
    deep.send("delta", { text: "Deep answer" });
    deep.send("done", {});
  });
  expect(state).toMatchObject({ status: "done", text: "Deep answer", read: [1, 3] });
  await renderDeep("back");
  expect(state).toMatchObject({ status: "done", text: "Deep answer", read: [1, 3] });
  expect(Stream.instances).toHaveLength(2);
});

test("Go deeper keeps the snippet answer when no page could be read, or when stopped while reading", async () => {
  await snippetAnswer();
  await act(async () => answer.deepen());
  await act(async () => answer.stop());
  expect(Stream.instances[1].closed).toBe(true);
  expect(state).toMatchObject({ status: "done", text: "Snippet answer" });
  expect(state).not.toHaveProperty("unreadable");

  await act(async () => answer.deepen());
  await act(async () => {
    const deep = Stream.instances[2];
    deep.send("meta", snippet);
    deep.send("status", { reading: 3 });
    deep.send("status", { read: [] });
    deep.send("done", {});
  });
  expect(state).toMatchObject({ status: "done", text: "Snippet answer", unreadable: true });
  await act(async () => answer.deepen());
  expect(Stream.instances).toHaveLength(3);
});

test("a failed or stopped Go deeper keeps the snippet answer and can be pressed again", async () => {
  await snippetAnswer();
  await act(async () => answer.deepen());
  await act(async () => {
    const deep = Stream.instances[1];
    deep.send("meta", snippet);
    deep.send("status", { read: [1] });
    deep.send("error", { code: "ai_busy", message: "Too many AI requests right now." });
  });
  expect(state).toMatchObject({
    status: "done",
    text: "Snippet answer",
    deepError: "Too many AI requests right now.",
  });
  await act(async () => answer.deepen());
  await act(async () => {
    const deep = Stream.instances[2];
    deep.send("meta", snippet);
    deep.send("status", { read: [1] });
    deep.send("delta", { text: "Partial deep" });
  });
  await act(async () => answer.stop());
  expect(state).toEqual({ status: "done", meta: snippet, text: "Snippet answer" });
});

test("a background refresh after Go deeper replays the cache instead of reading pages again", async () => {
  await snippetAnswer();
  const refresh = async () => {
    await renderDeep("a", false);
    await renderDeep("a", true);
  };
  // After a finished deeper answer.
  await act(async () => answer.deepen());
  await act(async () => {
    const deep = Stream.instances[1];
    deep.send("meta", snippet);
    deep.send("status", { read: [1] });
    deep.send("delta", { text: "Deep answer" });
    deep.send("done", {});
  });
  await refresh();
  expect(Stream.instances).toHaveLength(2);
  expect(state).toMatchObject({ status: "done", text: "Deep answer", read: [1] });
});

test("a background refresh after a stopped Go deeper keeps the snippet answer", async () => {
  await snippetAnswer();
  await act(async () => answer.deepen());
  await act(async () => answer.stop());
  await renderDeep("a", false);
  await renderDeep("a", true);
  expect(Stream.instances).toHaveLength(2);
  expect(state).toMatchObject({ status: "done", text: "Snippet answer" });
});

test.each(["reading", "streaming"] as const)(
  "a background refresh while Go deeper is %s returns to the snippet answer without a new request",
  async (phase) => {
    await snippetAnswer();
    await act(async () => answer.deepen());
    const deep = Stream.instances[1];
    await act(async () => {
      deep.send("meta", snippet);
      deep.send("status", { reading: 1 });
      if (phase === "streaming") {
        deep.send("status", { read: [1] });
        deep.send("delta", { text: "Partial" });
      }
    });
    await renderDeep("a", false);
    expect(deep.closed).toBe(true);
    await renderDeep("a", true);
    expect(Stream.instances).toHaveLength(2);
    expect(state).toEqual({ status: "done", meta: snippet, text: "Snippet answer" });
  },
);

test("after a Retry, a refresh keeps a finished deeper answer and its read marks", async () => {
  await renderDeep();
  await act(async () => {
    Stream.instances.at(-1)!.send("error", { code: "ai_busy", message: "Busy." });
  });
  await act(async () => answer.retry());
  await act(async () => {
    const s = Stream.instances.at(-1)!;
    s.send("meta", snippet);
    s.send("delta", { text: "Snippet answer" });
    s.send("done", {});
  });
  await act(async () => answer.deepen());
  await act(async () => {
    const deep = Stream.instances.at(-1)!;
    deep.send("meta", snippet);
    deep.send("status", { read: [1] });
    deep.send("delta", { text: "Deep answer" });
    deep.send("done", {});
  });
  const streams = Stream.instances.length;
  await renderDeep("a", false);
  await renderDeep("a", true);
  expect(Stream.instances).toHaveLength(streams);
  expect(state).toMatchObject({ status: "done", text: "Deep answer", read: [1] });
});

test("Stop before a pending Go deeper starts keeps the snippet answer", async () => {
  await snippetAnswer();
  await renderDeep("a", false); // results refreshing: the deep request waits
  await act(async () => answer.deepen());
  await act(async () => answer.stop());
  expect(state).toEqual({ status: "done", meta: snippet, text: "Snippet answer" });
  await renderDeep("a", true);
  expect(Stream.instances).toHaveLength(1);
  expect(state).toEqual({ status: "done", meta: snippet, text: "Snippet answer" });
});

test("language override scopes AI answer streams and follow-up requests independently", async () => {
  stubFetch();
  await renderThread("nl", true, "nl");
  expect(new URL(Stream.instances[0].url, "http://localhost").searchParams.get("lang")).toBe("nl");
  await act(async () => {
    Stream.instances[0].send("meta", { model: "test", sources: [], cached: false });
    Stream.instances[0].send("delta", { text: "Dutch sources answer" });
    Stream.instances[0].send("done", {});
  });

  await act(async () => thread.ask("Follow-up?"));
  expect(calls).toHaveLength(1);
  expect(calls[0].body).toEqual({
    q: "A question?",
    time: "week",
    lang: "nl",
    messages: [
      { role: "assistant", content: "Dutch sources answer" },
      { role: "user", content: "Follow-up?" },
    ],
  });
  await answerFollowUp(calls[0], "Follow-up reply");

  // Switching to another language clears the active follow-up thread and uses a new stream.
  await renderThread("fr", true, "fr");
  expect(Stream.instances).toHaveLength(2);
  expect(new URL(Stream.instances[1].url, "http://localhost").searchParams.get("lang")).toBe("fr");
  expect(thread.turns).toEqual([]);
});
