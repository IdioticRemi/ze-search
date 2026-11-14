import { queryOptions } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import type { AIAnswerDelta, AIAnswerError, AIAnswerMeta } from "../gen/api";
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

// Finished answers for this tab, so back/forward re-renders instantly
// without a new request (the server also caches for 30 minutes).
const finished = new Map<string, AnswerState>();

/**
 * Streams an AI answer over server-sent events once `enabled` is true.
 * `restart` re-runs it (retry). Closing/unmounting cancels the upstream call.
 */
export function useAIAnswer(params: SearchParams, enabled: boolean) {
  // Callers key the component by query, so `key` is stable for its lifetime.
  const key = aiAnswerURL(params);
  const [state, setState] = useState<AnswerState>(() => finished.get(key) ?? { status: "waiting" });
  const [attempt, setAttempt] = useState(0);
  const sourceRef = useRef<EventSource | null>(null);

  useEffect(() => {
    if (!enabled) return;
    if (attempt === 0 && finished.has(key)) return; // initial state already holds it
    const es = new EventSource(key);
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
      finished.set(key, done);
      setState(done);
    });
    es.addEventListener("error", (e) => {
      // Both server "error" events (with data) and transport errors land here.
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
  }, [key, enabled, attempt]);

  return {
    state,
    retry: () => {
      finished.delete(key);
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
