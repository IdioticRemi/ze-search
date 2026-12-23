import { useCallback, useEffect, useRef, useState } from "react";
import { flushSync } from "react-dom";
import type { PeekArticle, Result } from "../gen/api";
import { ApiError, peekPage } from "./api";

type PeekStatus =
  | { kind: "idle" } // selected in the sheet, not requested
  | { kind: "loading" }
  | { kind: "ready"; article: PeekArticle }
  | { kind: "failed"; message: string; retry: boolean };

export type OpenPeek = { scope: string; result: Result; status: PeekStatus; turn: number };

export type Peek = {
  current: OpenPeek | null;
  /** Requests the result's text. The only thing that ever does. */
  load: (result: Result) => void;
  /** Shows a result without requesting anything. */
  select: (result: Result) => void;
  close: () => void;
};

/** Failures another press may fix. */
const RETRYABLE = new Set(["timeout", "busy", "unreachable", "site_error", "network", "internal"]);

function failure(error: unknown): PeekStatus {
  if (!(error instanceof ApiError)) {
    return { kind: "failed", message: "Couldn't read this page.", retry: true };
  }
  return { kind: "failed", message: error.message, retry: RETRYABLE.has(error.code) };
}

/** Peek state for one page of results; a new `scope` (search) closes it. */
export function usePeek(scope: string, enabled: boolean): Peek {
  const [state, setState] = useState<OpenPeek | null>(null);
  const request = useRef<AbortController | null>(null);
  const current = enabled && state?.scope === scope ? state : null;

  useEffect(
    () => () => {
      request.current?.abort();
      request.current = null;
      setState(null);
    },
    [scope, enabled],
  );

  const show = (result: Result, status: PeekStatus) => {
    request.current?.abort();
    request.current = null;
    setState((s) => ({ scope, result, status, turn: (s?.turn ?? 0) + 1 }));
  };

  const load = (result: Result) => {
    const same = current?.result.id === result.id ? current.status.kind : null;
    if (same === "loading") return; // one request per press, not per double click
    if (current && same === "ready") {
      setState({ ...current, turn: current.turn + 1 });
      return;
    }
    if (!result.peek) {
      const message = /^http:/i.test(result.url)
        ? "This site doesn't use a secure (https) connection, so ze-search won't read it for you."
        : "ze-search can't read this address.";
      show(result, { kind: "failed", message, retry: false });
      return;
    }
    show(result, { kind: "loading" });
    const controller = new AbortController();
    request.current = controller;
    const settle = (status: PeekStatus) => {
      if (request.current !== controller) return;
      request.current = null;
      setState((s) => s && { ...s, status });
    };
    peekPage(result.url, result.peek, controller.signal).then(
      (article) => settle({ kind: "ready", article }),
      (error: unknown) => settle(failure(error)),
    );
  };

  const close = useCallback(() => {
    const link = document.querySelector<HTMLElement>("[data-peeked] [data-result-link]");
    const onResult = document.activeElement?.closest("[data-result]");
    request.current?.abort();
    request.current = null;
    // Unmount first: the sheet makes the page behind it inert.
    flushSync(() => setState(null));
    if (!onResult) link?.focus();
  }, []);

  return { current, load, select: (result) => show(result, { kind: "idle" }), close };
}
