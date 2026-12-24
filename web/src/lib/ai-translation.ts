import { useEffect, useRef, useState } from "react";
import type {
  AIAnswerDelta,
  AIAnswerError,
  AITranslationMeta,
  AITranslationRequest,
} from "../gen/api";
import { ApiError, streamAITranslation } from "./api";
import { onAuthReset } from "./auth";

export type TranslationAction = "polite" | "casual" | "explain";
/** What is sent, besides the action. */
export type TranslationForAI = Omit<AITranslationRequest, "action">;

export type TranslationAnswer = {
  status: "streaming" | "done" | "stopped" | "error";
  text: string;
  meta?: AITranslationMeta;
  message?: string;
};

type Answers = Partial<Record<TranslationAction, TranslationAnswer>>;

/**
 * Asks the AI about one translation, only when `ask` is called, with one
 * request per call. Answers live in this component and nowhere else: unmount
 * it, or give it another key, when the translation changes.
 */
export function useAITranslation(translation: TranslationForAI, onSettled: () => void) {
  const [answers, setAnswers] = useState<Answers>({});
  const [shown, setShown] = useState<TranslationAction | null>(null);
  // Set synchronously, so two presses in one render can't both send.
  const flight = useRef<{ action: TranslationAction; ctrl: AbortController } | null>(null);

  const abort = () => {
    flight.current?.ctrl.abort();
    flight.current = null;
  };
  useEffect(() => {
    const unsubscribe = onAuthReset(() => {
      abort();
      setAnswers({});
      setShown(null);
    });
    return () => {
      unsubscribe();
      abort();
    };
  }, []);

  const ask = (action: TranslationAction) => {
    if (flight.current?.action === action) return;
    // An answer that is replaced while it streams is dropped.
    const dropped = flight.current?.action;
    abort();
    setShown(action);
    if (dropped) setAnswers((all) => ({ ...all, [dropped]: undefined }));
    if (answers[action]?.status === "done") return;

    const f = { action, ctrl: new AbortController() };
    flight.current = f;
    let answer: TranslationAnswer = { status: "streaming", text: "" };
    const update = (next: Partial<TranslationAnswer>) => {
      if (flight.current !== f) return; // stopped, replaced or signed out
      answer = { ...answer, ...next };
      if (answer.status !== "streaming") {
        abort();
        onSettled();
      }
      const now = answer;
      setAnswers((all) => ({ ...all, [action]: now }));
    };
    const fail = (message: string) => update({ status: "error", message });
    update({});
    streamAITranslation({ ...translation, action }, f.ctrl.signal, (e) => {
      try {
        if (e.event === "meta") update({ meta: JSON.parse(e.data) as AITranslationMeta });
        else if (e.event === "delta")
          update({ text: answer.text + (JSON.parse(e.data) as AIAnswerDelta).text });
        else if (e.event === "error") fail((JSON.parse(e.data) as AIAnswerError).message);
        else if (e.event === "done") {
          if (answer.text.trim()) update({ status: "done", text: answer.text.trim() });
          else fail("The AI gave an empty answer.");
        }
      } catch {
        fail("The AI answer couldn't be read.");
      }
    }).then(
      () => fail("The AI answer ended unexpectedly."),
      (err: unknown) =>
        fail(err instanceof ApiError ? err.message : "The AI answer couldn't be loaded."),
    );
  };

  return {
    shown,
    answer: shown ? answers[shown] : undefined,
    ask,
    stop: () => {
      const action = flight.current?.action;
      if (!action) return;
      abort();
      setAnswers((all) => ({ ...all, [action]: { ...all[action]!, status: "stopped" } }));
    },
  };
}
