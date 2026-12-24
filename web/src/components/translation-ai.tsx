import { RotateCw, Sparkles, Square } from "lucide-react";
import { useRef } from "react";
import {
  useAITranslation,
  type TranslationAction,
  type TranslationAnswer,
  type TranslationForAI,
} from "../lib/ai-translation";
import { hasKanji } from "../lib/japanese";
import { Mixed } from "./japanese-card";
import { JapaneseText, ReadingsSwitch } from "./japanese-text";
import { CopyButton } from "./results";

const ACTIONS: { value: TranslationAction; label: string; title: string }[] = [
  { value: "polite", label: "Polite", title: "Polite version" },
  { value: "casual", label: "Casual", title: "Casual version" },
  { value: "explain", label: "Explain", title: "Explanation" },
];

/** Set key to the translation, so that another one starts without answers. */
export function TranslationAI({
  translation,
  readingsSwitch,
}: {
  translation: TranslationForAI;
  /** Whether to add a switch for readings: the card may have one already. */
  readingsSwitch: boolean;
}) {
  const box = useRef<HTMLDivElement>(null);
  const stopButton = useRef<HTMLButtonElement>(null);
  const focusBox = () => box.current?.focus({ preventScroll: true });
  const { shown, answer, ask, stop } = useAITranslation(translation, () => {
    // Stop is about to disappear. Don't drop the focus with it.
    if (stopButton.current && stopButton.current === document.activeElement) focusBox();
  });
  const title = ACTIONS.find((a) => a.value === shown)?.title;
  const streaming = answer?.status === "streaming";

  return (
    <div className="mt-3 border-t border-line pt-3">
      <div role="group" aria-label="Ask AI" className="flex flex-wrap items-center gap-2">
        <Sparkles aria-hidden className="size-4 shrink-0 text-accent" />
        {ACTIONS.map((a) => (
          <button
            key={a.value}
            type="button"
            aria-pressed={shown === a.value}
            onClick={() => ask(a.value)}
            className="inline-flex h-8 items-center rounded-lg border border-line px-2.5 text-sm text-fg-soft hover:bg-raised hover:text-fg aria-pressed:border-link/40 aria-pressed:bg-link/8 aria-pressed:text-link pointer-coarse:min-h-11"
          >
            {a.label}
          </button>
        ))}
      </div>
      <p role="status" className="sr-only">
        {streaming
          ? "The AI is answering…"
          : answer?.status === "done"
            ? "AI answer ready."
            : answer?.status === "stopped"
              ? "Stopped."
              : ""}
      </p>
      {shown && answer && (
        <div
          ref={box}
          tabIndex={-1}
          role="group"
          aria-label={`${title} by AI`}
          aria-busy={streaming}
          className="mt-3 outline-none"
        >
          <div className="flex min-h-8 items-center gap-2 text-[0.8125rem] pointer-coarse:min-h-11">
            <span className="shrink-0 font-medium text-fg">{title} by AI</span>
            {answer.meta?.model && (
              <span className="min-w-0 truncate font-mono text-[0.75rem] text-muted">
                {answer.meta.model}
              </span>
            )}
            <span className="ml-auto shrink-0">
              {streaming ? (
                <button
                  ref={stopButton}
                  type="button"
                  aria-label="Stop generating"
                  onClick={() => {
                    focusBox();
                    stop();
                  }}
                  className="-mr-2 inline-flex h-8 items-center gap-1.5 rounded-lg px-2.5 text-sm text-fg-soft hover:bg-raised hover:text-fg pointer-coarse:min-h-11"
                >
                  <Square aria-hidden className="size-3 fill-current" /> Stop
                </button>
              ) : (
                answer.status === "done" && <CopyButton key={answer.text} text={answer.text} />
              )}
            </span>
          </div>
          <Output explain={shown === "explain"} answer={answer} />
          {(answer.status === "stopped" || answer.status === "error") && (
            <div className="mt-1 flex flex-wrap items-center gap-x-3">
              {answer.status === "stopped" ? (
                <p className="text-sm text-muted">Stopped.</p>
              ) : (
                <p role="alert" className="min-w-0 text-sm [overflow-wrap:anywhere] text-danger">
                  {answer.message}
                </p>
              )}
              <button
                type="button"
                onClick={() => {
                  focusBox();
                  ask(shown);
                }}
                className="inline-flex h-8 items-center gap-1.5 rounded-lg px-2 text-sm text-fg-soft hover:bg-raised hover:text-fg pointer-coarse:min-h-11"
              >
                <RotateCw aria-hidden className="size-3.5" /> Ask again
              </button>
            </div>
          )}
          <div className="mt-2 flex flex-wrap items-center justify-between gap-2">
            <p className="text-xs text-muted">AI can be wrong.</p>
            {readingsSwitch && answer.meta?.lang === "ja" && hasKanji(answer.text) && (
              <ReadingsSwitch />
            )}
          </div>
        </div>
      )}
    </div>
  );
}

/** Plain text in every case: what the AI writes is never markup. */
function Output({ explain, answer }: { explain: boolean; answer: TranslationAnswer }) {
  const { text, meta, status } = answer;
  if (!text) {
    return status === "streaming" ? <p className="text-sm text-muted">Thinking…</p> : null;
  }
  const wrap = "[overflow-wrap:anywhere] whitespace-pre-wrap";
  const lang = meta?.lang || undefined;
  if (explain) {
    return (
      <p lang={lang} className={`${wrap} leading-relaxed text-fg-soft`}>
        {lang === "ja" ? text : <Mixed text={text} />}
      </p>
    );
  }
  const large = "text-lg font-medium text-fg";
  if (lang !== "ja") {
    return (
      <p lang={lang} className={`${wrap} ${large}`}>
        {text}
      </p>
    );
  }
  // Readings are asked from the server for a whole text, so only once it is
  // complete. Until then the lines are as high as they will be.
  return status === "done" ? (
    <JapaneseText key={text} text={text} className={large} />
  ) : (
    <p lang="ja" className={`ja-readings ${wrap} ${large}`}>
      {text}
    </p>
  );
}
