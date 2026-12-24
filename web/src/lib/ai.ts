import {
  queryOptions,
  skipToken,
  useQuery,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import type {
  AIAnswerDelta,
  AIAnswerError,
  AIAnswerMeta,
  AIAnswerStatus,
  AITurn,
  Result,
} from "../gen/api";
import {
  aiAnswerURL,
  ApiError,
  getActiveProfileHeader,
  getAIConfig,
  getAIStatus,
  getAuthEpoch,
  streamAIAnswer,
  streamAIFollowUp,
  type SearchParams,
} from "./api";
import { onAuthReset } from "./auth";

export const aiConfigQuery = queryOptions({
  queryKey: ["ai", "config"],
  queryFn: getAIConfig,
  staleTime: 5 * 60_000,
});

export const aiStatusQuery = queryOptions({
  queryKey: ["ai", "status"],
  queryFn: getAIStatus,
  staleTime: 5 * 60_000,
});

/** Kagi-style trigger: a query ending in "?" is a question for the AI. */
export const isQuestion = (q: string) => q.trim().endsWith("?");

/**
 * "Go deeper" progress: reading is set while pages are read (0 until the
 * server says how many), read lists the source numbers that were read, and
 * unreadable marks a snippet answer whose pages couldn't be read, and
 * deepError a snippet answer kept after Go deeper failed.
 */
export type PagesState = {
  reading?: number;
  read?: number[];
  unreadable?: boolean;
  deepError?: string;
};

export type AnswerState =
  | { status: "waiting" }
  | ({ status: "streaming"; meta: AIAnswerMeta; text: string } & PagesState)
  | ({ status: "done"; meta: AIAnswerMeta; text: string } & PagesState)
  | { status: "error"; meta?: AIAnswerMeta; text: string; message: string };

type DoneState = Extract<AnswerState, { status: "done" }>;

// Fingerprint the top eight AI-eligible results so cached answers stay fresh
// without keeping Brave-sourced titles/snippets in client cache keys. Matches
// server Service.AIAllowed (which inspects Sources[0], the snippet owner).
export const aiEvidence = (results: Result[]) =>
  JSON.stringify(
    results
      .filter((r) => !r.tags?.includes("unreliable") && r.sources[0]?.provider !== "brave")
      .slice(0, 8)
      .map(({ url, title, snippet }) => [url, title, snippet]),
  );

// Finished answers live in the query cache (bounded by gcTime, keyed by URL,
// model and evidence) so back/forward re-renders instantly. They are dropped together
// with search results whenever settings change: see invalidateResults.
const answerKey = (url: string, model: string, evidence: string | undefined) =>
  ["ai", "answer", url, model, evidence] as const;

/** Drops cached search results, paywall checks and AI answers (prefs, rules, providers or AI config changed). */
export function invalidateResults(qc: QueryClient) {
  qc.removeQueries({ queryKey: ["search"], type: "inactive" });
  void qc.invalidateQueries({ queryKey: ["search"], type: "active" });
  qc.removeQueries({ queryKey: ["paywall-checks"] });
  qc.removeQueries({ queryKey: ["ai", "answer"] });
}

/**
 * Streams an AI answer over server-sent events once `enabled` is true.
 * Closing/unmounting cancels the upstream call. Never auto-reconnects:
 * the stream is closed on done, on server "error" events and on transport
 * errors alike, so a failure costs exactly one upstream request.
 */
export function useAIAnswer(
  params: SearchParams,
  enabled: boolean,
  model: string,
  evidence: string | undefined,
) {
  const qc = useQueryClient();
  // Callers key the component by query, so these are stable for its lifetime.
  const url = aiAnswerURL(params);
  const cacheKey = answerKey(url, model, evidence);
  const [state, setState] = useState<AnswerState>(
    () => (enabled ? qc.getQueryData<AnswerState>(cacheKey) : undefined) ?? { status: "waiting" },
  );
  const [attempt, setAttempt] = useState(0);
  const sourceRef = useRef<EventSource | null>(null);
  // "Go deeper" re-asks with deep=1; the snippet answer is kept to fall back to.
  const [deepRun, setDeepRun] = useState(0);
  const deepFrom = useRef<DoneState | null>(null);
  // The snippet answer while a deep request is in flight, for Stop.
  const deepActive = useRef<DoneState | null>(null);

  useEffect(() => {
    if (!enabled || evidence === undefined) return;
    // A press of Go deeper is consumed as soon as its request starts: any
    // re-run (a background search refresh toggling `enabled`) replays the
    // cache instead of reading the pages again.
    const from = deepFrom.current;
    deepFrom.current = null;
    // Retry removes the cached answer itself, so `attempt` only has to
    // re-run this effect: later re-runs still replay.
    const cached = !from ? qc.getQueryData<AnswerState>(cacheKey) : undefined;
    if (cached) {
      setState(cached);
      return;
    }
    const targetURL = from ? `${url}&deep=1` : url;
    const epoch = getAuthEpoch();
    deepActive.current = from;
    let meta: AIAnswerMeta | undefined = from?.meta;
    let text = "";
    let pages: PagesState = from ? { reading: 0 } : {};
    let settled = false;
    const show = () => {
      if (meta) setState({ status: "streaming", meta, text, ...pages });
    };
    const handleEvent = (eventName: string, raw: string) => {
      if (settled) return;
      try {
        if (eventName === "meta") {
          meta = JSON.parse(raw) as AIAnswerMeta;
          show();
        } else if (eventName === "status") {
          const st = JSON.parse(raw) as AIAnswerStatus;
          pages = st.read
            ? st.read.length
              ? { read: st.read }
              : { unreadable: true }
            : { reading: st.reading ?? 0 };
          show();
        } else if (eventName === "delta") {
          text += (JSON.parse(raw) as AIAnswerDelta).text;
          show();
        } else if (eventName === "done") {
          settled = true;
          deepActive.current = null;
          deepFrom.current = null;
          closeStream();
          if (!meta || epoch !== getAuthEpoch()) return;
          const done: AnswerState =
            from && pages.unreadable
              ? { ...from, unreadable: true }
              : { status: "done", meta, text, ...pages };
          qc.setQueryData(cacheKey, done);
          setState(done);
        } else if (eventName === "error") {
          settled = true;
          deepActive.current = null;
          deepFrom.current = null;
          closeStream();
          let message = "The AI answer couldn't be loaded.";
          if (raw) {
            try {
              message = (JSON.parse(raw) as AIAnswerError).message;
            } catch {
              // keep the generic message
            }
          }
          setState(
            from ? { ...from, deepError: message } : { status: "error", meta, text, message },
          );
        }
      } catch {
        settled = true;
        deepActive.current = null;
        deepFrom.current = null;
        closeStream();
        const message = "The AI answer couldn't be read.";
        setState(from ? { ...from, deepError: message } : { status: "error", meta, text, message });
      }
    };

    let closeStream: () => void;
    if (getActiveProfileHeader() !== null) {
      // Key mode: use fetch+SSE so X-Ze-Profile is sent and 401/409 stale-tab
      // responses trigger auth invalidation immediately.
      const ac = new AbortController();
      closeStream = () => ac.abort();
      sourceRef.current = { close: closeStream } as EventSource;
      void streamAIAnswer(targetURL, ac.signal, (ev) => handleEvent(ev.event, ev.data))
        .then(() => {
          // Handle unexpected clean EOF without a terminal done/error event.
          if (settled || ac.signal.aborted) return;
          settled = true;
          deepActive.current = null;
          deepFrom.current = null;
          const message = "The AI answer ended unexpectedly.";
          setState(
            from ? { ...from, deepError: message } : { status: "error", meta, text, message },
          );
        })
        .catch((err: unknown) => {
          if (settled || ac.signal.aborted) return;
          settled = true;
          deepActive.current = null;
          deepFrom.current = null;
          const message =
            err instanceof ApiError ? err.message : "The AI answer couldn't be loaded.";
          setState(
            from ? { ...from, deepError: message } : { status: "error", meta, text, message },
          );
        });
    } else {
      const es = new EventSource(targetURL);
      closeStream = () => es.close();
      sourceRef.current = es;
      es.addEventListener("meta", (e) => handleEvent("meta", (e as MessageEvent<string>).data));
      es.addEventListener("status", (e) => handleEvent("status", (e as MessageEvent<string>).data));
      es.addEventListener("delta", (e) => handleEvent("delta", (e as MessageEvent<string>).data));
      es.addEventListener("done", () => handleEvent("done", ""));
      es.addEventListener("error", (e) => {
        const data = (e as MessageEvent<string>).data;
        handleEvent("error", typeof data === "string" ? data : "");
      });
    }

    const unsubAuth = onAuthReset(() => {
      settled = true;
      deepActive.current = null;
      deepFrom.current = null;
      closeStream();
      sourceRef.current = null;
      setState({ status: "waiting" });
    });
    return () => {
      unsubAuth();
      closeStream();
      sourceRef.current = null;
      // Interrupted mid-way (not by Stop): go back to the snippet answer.
      if (from && !settled && deepActive.current === from) {
        deepActive.current = null;
        setState(from);
      }
    };
    // cacheKey is derived entirely from url, model and evidence.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [url, model, evidence, enabled, attempt, deepRun, qc]);

  return {
    state,
    retry: () => {
      deepFrom.current = null; // only the first answer fails into an error state
      qc.removeQueries({ queryKey: cacheKey, exact: true });
      setState({ status: "waiting" });
      setAttempt((a) => a + 1);
    },
    stop: () => {
      sourceRef.current?.close();
      sourceRef.current = null;
      // Stopping Go deeper, at any point, goes back to the snippet answer
      // rather than leaving a partial deeper one.
      // Pressed while the request hadn't started yet (results refreshing):
      // the pending press holds the snippet answer.
      const from = deepActive.current ?? deepFrom.current;
      deepActive.current = null;
      deepFrom.current = null;
      setState((s) =>
        s.status !== "streaming"
          ? s
          : from
            ? from
            : { status: "error", meta: s.meta, text: s.text, message: "Stopped." },
      );
    },
    /** "Go deeper": re-answer from the top pages' text. Ignored unless a snippet answer is done. */
    deepen: () => {
      if (state.status !== "done" || state.read || state.unreadable) return;
      const { deepError: _, ...snippet } = state;
      deepFrom.current = snippet;
      setState({ status: "streaming", meta: state.meta, text: "", reading: 0 });
      setDeepRun((n) => n + 1);
    },
  };
}

// ---- follow-ups ----

export const MAX_FOLLOWUPS = 5;
export const MAX_QUESTION_CHARS = 500;
/** The server rejects longer assistant turns; earlier answers are clipped to fit. */
const MAX_ASSISTANT_CHARS = 8000;

export type FollowUpTurn = {
  question: string;
  status: "streaming" | "done" | "error";
  text: string;
  /** Sources the server rebuilt for this turn; they differ from the first answer's after a cache expiry. */
  meta?: AIAnswerMeta;
  message?: string;
};

const clipChars = (s: string, n: number) => {
  const chars = Array.from(s); // code points, as the server counts them
  return chars.length > n ? chars.slice(0, n).join("") : s;
};

/** True when a turn's sources no longer match the first answer's numbering. */
export const sourcesChanged = (a: AIAnswerMeta | undefined, b: AIAnswerMeta | undefined) =>
  !!a &&
  !!b &&
  JSON.stringify(a.sources.map((s) => [s.url, s.title])) !==
    JSON.stringify(b.sources.map((s) => [s.url, s.title]));

/**
 * A follow-up thread on top of a finished first answer. The thread exists
 * only in browser memory: the TanStack Query cache next to the first answer
 * (so Back/Forward restore it, and invalidateResults drops it) and nowhere
 * else. Each question POSTs the whole thread; the server keeps nothing.
 * Like the first answer, a failed or stopped turn is never retried on its own.
 */
export function useAIFollowUps(
  params: SearchParams,
  model: string,
  evidence: string | undefined,
  first: AnswerState,
) {
  const qc = useQueryClient();
  // Callers key the component by query, model and evidence, so this is stable.
  const firstKey = answerKey(aiAnswerURL(params), model, evidence);
  const key = [...firstKey, "thread"] as const;
  // A thread only belongs under the answer it followed: if that answer
  // expired from the cache, it will stream again and may differ.
  const [turns, setTurns] = useState<FollowUpTurn[]>(() =>
    qc.getQueryData(firstKey) ? (qc.getQueryData<FollowUpTurn[]>(key) ?? []) : [],
  );
  // Observe both entries while the panel is open: unobserved entries are
  // garbage-collected (30 minutes after they were created), which would
  // look like an invalidation and wipe a thread still on screen. Once the
  // panel closes, both get the same fresh lifetime.
  useQuery({ queryKey: firstKey, queryFn: skipToken });
  useQuery({ queryKey: key, queryFn: skipToken });
  const save = (all: FollowUpTurn[]) => qc.setQueryData(key, all);
  // The request in flight, set synchronously so two sends in one render
  // can't both start (React state would only catch the second after a commit).
  const flight = useRef<{ ctrl: AbortController; base: FollowUpTurn[]; turn: FollowUpTurn } | null>(
    null,
  );
  // Bumped when the cache drops this answer (settings changed, results
  // invalidated): late callbacks of an older thread must not write it back.
  const generation = useRef(0);
  const keyHash = JSON.stringify(key);
  const firstHash = JSON.stringify(firstKey);
  useEffect(() => {
    // A thread whose answer expired is an orphan: that answer will stream
    // again and may differ, so the old thread must never come back.
    if (!qc.getQueryData(firstKey)) qc.removeQueries({ queryKey: key, exact: true });
    const reset = () => {
      generation.current++;
      flight.current?.ctrl.abort();
      flight.current = null;
      setTurns([]);
    };
    const unsubscribe = qc.getQueryCache().subscribe((e) => {
      if (e.type !== "removed") return;
      const h = JSON.stringify(e.query.queryKey);
      if (h === firstHash) qc.removeQueries({ queryKey: key, exact: true });
      if (h === keyHash || h === firstHash) reset();
    });
    const unsubAuth = onAuthReset(reset);
    return () => {
      unsubAuth();
      unsubscribe();
      // Leaving mid-answer (a result clicked, Back): keep the question,
      // marked as stopped, so Back shows where the thread ended.
      const f = flight.current;
      flight.current = null;
      if (!f) return;
      f.ctrl.abort();
      qc.setQueryData(key, [...f.base, { ...f.turn, status: "error", message: "Stopped." }]);
    };
    // key and firstKey are derived from keyHash and firstHash.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [qc, keyHash, firstHash]);

  const streaming = turns.at(-1)?.status === "streaming";

  const run = (base: FollowUpTurn[], question: string) => {
    if (first.status !== "done" || flight.current) return;
    const messages: AITurn[] = [
      { role: "assistant", content: clipChars(first.text, MAX_ASSISTANT_CHARS) },
    ];
    for (const t of base) {
      messages.push(
        { role: "user", content: t.question },
        { role: "assistant", content: clipChars(t.text, MAX_ASSISTANT_CHARS) },
      );
    }
    messages.push({ role: "user", content: question });

    const ctrl = new AbortController();
    const gen = generation.current;
    const f = { ctrl, base, turn: { question, status: "streaming", text: "" } as FollowUpTurn };
    flight.current = f;
    const live = () => !ctrl.signal.aborted && gen === generation.current;
    const update = (next: FollowUpTurn) => {
      f.turn = next;
      const all = [...base, next];
      if (next.status !== "streaming") {
        if (flight.current === f) flight.current = null;
        save(all);
      }
      setTurns(all);
    };
    const fail = (message: string) => update({ ...f.turn, status: "error", message });
    update(f.turn);
    streamAIFollowUp(
      {
        q: params.q,
        time: params.time ?? "",
        lens: params.lens,
        lang: params.lang,
        omit: params.omit,
        web: params.web === "1" || undefined,
        messages,
      },
      ctrl.signal,
      (e) => {
        // After Stop or a reset, this turn is settled and a newer one may be running.
        if (!live() || f.turn.status !== "streaming") return;
        try {
          if (e.event === "meta") update({ ...f.turn, meta: JSON.parse(e.data) as AIAnswerMeta });
          else if (e.event === "delta")
            update({ ...f.turn, text: f.turn.text + (JSON.parse(e.data) as AIAnswerDelta).text });
          else if (e.event === "done") update({ ...f.turn, status: "done" });
          else if (e.event === "error") fail((JSON.parse(e.data) as AIAnswerError).message);
        } catch {
          fail("The AI answer couldn't be read.");
        }
      },
    ).then(
      () => {
        if (live() && f.turn.status === "streaming") fail("The AI answer couldn't be loaded.");
      },
      (err: unknown) => {
        if (!live() || f.turn.status !== "streaming") return;
        fail(err instanceof ApiError ? err.message : "The AI answer couldn't be loaded.");
      },
    );
  };

  const last = turns.at(-1);
  // A failed last turn is replaced by the next question, so the thread
  // the server sees always alternates.
  const settled = last?.status === "error" ? turns.slice(0, -1) : turns;
  return {
    turns,
    streaming,
    limitReached: settled.length >= MAX_FOLLOWUPS,
    ask: (question: string) => {
      const q = question.trim();
      if (!q || streaming || first.status !== "done" || settled.length >= MAX_FOLLOWUPS) return;
      run(settled, clipChars(q, MAX_QUESTION_CHARS));
    },
    retry: () => {
      if (last?.status === "error") run(settled, last.question);
    },
    stop: () => {
      const f = flight.current;
      if (!f) return;
      flight.current = null;
      f.ctrl.abort();
      const stopped: FollowUpTurn[] = [
        ...f.base,
        { ...f.turn, status: "error", message: "Stopped." },
      ];
      save(stopped);
      setTurns(stopped);
    },
  };
}

// ---- tiny, safe markdown (no HTML): paragraphs, lists, **bold**, *em*, `code`, [n] ----

export type Inline =
  | { t: "text"; v: string }
  | { t: "b"; v: string }
  | { t: "i"; v: string }
  | { t: "code"; v: string }
  | { t: "cite"; n: number };

export type Block = { t: "p"; parts: Inline[] } | { t: "ul" | "ol"; items: Inline[][] };

export function parseInline(s: string, maxCite: number): Inline[] {
  const out: Inline[] = [];
  const re = /\*\*([^*]+)\*\*|`([^`]+)`|\[(\d{1,2})\]|(?<![*\w])\*([^*\n]+)\*(?![*\w])/g;
  let last = 0;
  for (let m = re.exec(s); m; m = re.exec(s)) {
    if (m.index > last) out.push({ t: "text", v: s.slice(last, m.index) });
    if (m[1] !== undefined) out.push({ t: "b", v: m[1] });
    else if (m[2] !== undefined) out.push({ t: "code", v: m[2] });
    else if (m[3] !== undefined) {
      const n = Number(m[3]);
      // Only cite sources that exist; drop hallucinated numbers.
      if (n >= 1 && n <= maxCite) out.push({ t: "cite", n });
    } else if (m[4] !== undefined) out.push({ t: "i", v: m[4] });
    last = re.lastIndex;
  }
  if (last < s.length) out.push({ t: "text", v: s.slice(last) });
  return out;
}

export function parseMarkdown(src: string, maxCite: number): Block[] {
  const blocks: Block[] = [];
  let para: string[] = [];
  let list: { t: "ul" | "ol"; items: string[] } | null = null;
  const flushPara = () => {
    if (para.length) blocks.push({ t: "p", parts: parseInline(para.join(" "), maxCite) });
    para = [];
  };
  const flushList = () => {
    if (list) blocks.push({ t: list.t, items: list.items.map((i) => parseInline(i, maxCite)) });
    list = null;
  };
  for (const raw of src.split("\n")) {
    const line = raw.trim().replace(/^#{1,6}\s+/, ""); // headings → plain text
    const ul = /^[-*•]\s+(.*)$/.exec(line);
    const ol = /^\d+[.)]\s+(.*)$/.exec(line);
    if (ul || ol) {
      flushPara();
      const kind = ul ? "ul" : "ol";
      if (!list || list.t !== kind) {
        flushList();
        list = { t: kind, items: [] };
      }
      list.items.push((ul ?? ol)![1]);
    } else if (line === "") {
      flushPara();
      flushList();
    } else if (list && /^\s{2,}/.test(raw)) {
      list.items[list.items.length - 1] += " " + line; // continuation of a list item
    } else {
      flushList();
      para.push(line);
    }
  }
  flushPara();
  flushList();
  return blocks;
}
