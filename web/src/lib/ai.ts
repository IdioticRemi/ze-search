import { queryOptions, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import type { AIAnswerDelta, AIAnswerError, AIAnswerMeta, Result } from "../gen/api";
import { aiAnswerURL, getAIConfig, type SearchParams } from "./api";

export const aiConfigQuery = queryOptions({
  queryKey: ["ai", "config"],
  queryFn: getAIConfig,
  staleTime: 5 * 60_000,
});

/** Kagi-style trigger: a query ending in "?" is a question for the AI. */
export const isQuestion = (q: string) => q.trim().endsWith("?");

export type AnswerState =
  | { status: "waiting" }
  | { status: "streaming"; meta: AIAnswerMeta; text: string }
  | { status: "done"; meta: AIAnswerMeta; text: string }
  | { status: "error"; meta?: AIAnswerMeta; text: string; message: string };

// Match the server's first eight sources, including evidence that can change
// without changing the result URLs. This stays only in the in-memory cache.
export const aiEvidence = (results: Result[]) =>
  JSON.stringify(
    results
      .filter((r) => !r.tags?.includes("unreliable"))
      .slice(0, 8)
      .map(({ url, title, snippet }) => [url, title, snippet]),
  );

// Finished answers live in the query cache (bounded by gcTime, keyed by URL,
// model and evidence) so back/forward re-renders instantly. They are dropped together
// with search results whenever settings change: see invalidateResults.
const answerKey = (url: string, model: string, evidence: string | undefined) =>
  ["ai", "answer", url, model, evidence] as const;

/** Drops cached search results and AI answers (prefs, rules, providers or AI config changed). */
export function invalidateResults(qc: QueryClient) {
  qc.removeQueries({ queryKey: ["search"], type: "inactive" });
  void qc.invalidateQueries({ queryKey: ["search"], type: "active" });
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

  useEffect(() => {
    if (!enabled || evidence === undefined) return;
    const cached = attempt === 0 ? qc.getQueryData<AnswerState>(cacheKey) : undefined;
    if (cached) {
      setState(cached);
      return;
    }
    const es = new EventSource(url);
    sourceRef.current = es;
    let meta: AIAnswerMeta | undefined;
    let text = "";
    let settled = false;

    es.addEventListener("meta", (e) => {
      meta = JSON.parse((e as MessageEvent<string>).data) as AIAnswerMeta;
      setState({ status: "streaming", meta, text });
    });
    es.addEventListener("delta", (e) => {
      text += (JSON.parse((e as MessageEvent<string>).data) as AIAnswerDelta).text;
      if (meta) setState({ status: "streaming", meta, text });
    });
    es.addEventListener("done", () => {
      settled = true;
      es.close();
      if (!meta) return;
      const done: AnswerState = { status: "done", meta, text };
      qc.setQueryData(cacheKey, done);
      setState(done);
    });
    // The server's "error" event and the browser's transport error share
    // this event name; the former carries JSON data, the latter none.
    es.addEventListener("error", (e) => {
      if (settled) return;
      settled = true;
      es.close();
      let message = "The AI answer couldn't be loaded.";
      const data = (e as MessageEvent<string>).data;
      if (typeof data === "string" && data) {
        try {
          message = (JSON.parse(data) as AIAnswerError).message;
        } catch {
          // keep the generic message
        }
      }
      setState({ status: "error", meta, text, message });
    });
    return () => {
      es.close();
      sourceRef.current = null;
    };
    // cacheKey is derived entirely from url, model and evidence.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [url, model, evidence, enabled, attempt, qc]);

  return {
    state,
    retry: () => {
      qc.removeQueries({ queryKey: cacheKey, exact: true });
      setState({ status: "waiting" });
      setAttempt((a) => a + 1);
    },
    stop: () => {
      sourceRef.current?.close();
      sourceRef.current = null;
      setState((s) =>
        s.status === "streaming"
          ? { status: "error", meta: s.meta, text: s.text, message: "Stopped." }
          : s,
      );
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
