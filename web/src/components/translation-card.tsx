import { useQuery } from "@tanstack/react-query";
import { ArrowLeftRight, ArrowRight, Loader2 } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import type { TranslateAnswer, Translation } from "../gen/api";
import { aiStatusQuery } from "../lib/ai";
import { ApiError } from "../lib/api";
import { hasKanji, headword } from "../lib/japanese";
import { TRANSLATION_LANGUAGES, translationLanguage, translationQuery } from "../lib/translate";
import { JapaneseEntries } from "./japanese-card";
import { JapaneseText, ReadingsSwitch } from "./japanese-text";
import { CopyButton } from "./results";
import { Select } from "./select";
import { TranslationAI } from "./translation-ai";

const DETECT = { value: "auto", label: "Detect language" };

/** In the language that was asked for: a Japanese word's meanings, not the word. */
function translated(a: TranslateAnswer): string {
  if (a.engine !== "dictionary") return a.text;
  const [entry] = a.entries;
  return a.to === "ja" ? headword(entry) : entry.senses[0].meanings.join("; ");
}

/** One meaning without its notes, "cat (esp. the domestic cat)", can be looked up again. */
function toTranslateBack(a: TranslateAnswer): string {
  if (a.engine !== "dictionary" || a.to === "ja") return translated(a);
  const [meaning] = a.entries[0].senses[0].meanings;
  return meaning.replace(/\s*\([^()]*\)\s*/g, " ").trim() || meaning;
}

/** Loaded when a translation is shown. The text stays in memory. */
export default function TranslationCard({
  translation,
  focus = false,
}: {
  translation: Translation;
  /** Takes over the focus of the button that opened it. */
  focus?: boolean;
}) {
  const [request, setRequest] = useState({
    text: translation.text,
    from: translation.from,
    to: translation.to,
  });
  const { data, error, isFetching, refetch } = useQuery(translationQuery(request));
  // Only asks whether AI is configured.
  const ai = useQuery(aiStatusQuery).data?.enabled;
  const card = useRef<HTMLElement>(null);
  useEffect(() => {
    if (focus) card.current?.focus();
  }, [focus]);

  const from = data?.from ?? request.from;
  const kanji =
    (from === "ja" && hasKanji(request.text)) || (data?.to === "ja" && hasKanji(data.text));
  // Choosing the language of the other side trades places.
  const setFrom = (next: string) =>
    setRequest((r) => ({ ...r, from: next, to: next === r.to ? otherThan(next, from) : r.to }));
  const setTo = (next: string) =>
    setRequest((r) => ({ ...r, to: next, from: next === from ? otherThan(next, r.to) : r.from }));

  return (
    <section
      ref={card}
      tabIndex={-1}
      aria-label="Translation"
      className="rounded-xl border border-line bg-surface px-5 py-4 outline-none"
    >
      {translation.service ? (
        <div className="-mx-1 mb-3 flex flex-wrap items-center gap-1.5">
          <Select
            label="From"
            value={request.from}
            valueLabel={
              request.from === "auto" && from !== "auto"
                ? `${translationLanguage(from)} (detected)`
                : undefined
            }
            onChange={setFrom}
            items={[DETECT, ...TRANSLATION_LANGUAGES]}
            triggerClassName="max-w-full"
          />
          <button
            type="button"
            aria-label="Swap languages"
            title="Swap languages"
            // Not disabled: that would drop the focus on every swap.
            aria-disabled={!data || from === "auto"}
            onClick={() => {
              if (data && from !== "auto") {
                setRequest({ text: toTranslateBack(data), from: request.to, to: from });
              }
            }}
            className="grid size-9 place-items-center rounded-lg text-muted hover:bg-raised hover:text-fg aria-disabled:opacity-40 pointer-coarse:size-11"
          >
            <ArrowLeftRight aria-hidden className="size-4" />
          </button>
          <Select
            label="To"
            value={request.to}
            onChange={setTo}
            items={TRANSLATION_LANGUAGES}
            triggerClassName="max-w-full"
          />
        </div>
      ) : (
        <p className="mb-2 flex items-center gap-1.5 text-sm text-muted">
          {translationLanguage(from)}
          <ArrowRight role="img" aria-label="to" className="size-3.5" />
          {translationLanguage(request.to)}
        </p>
      )}

      <div className="mb-2 max-h-40 overflow-y-auto text-fg-soft">
        {from === "ja" ? (
          <JapaneseText key={request.text} text={request.text} />
        ) : (
          <p
            lang={from === "auto" ? undefined : from}
            className="[overflow-wrap:anywhere] whitespace-pre-wrap"
          >
            {request.text}
          </p>
        )}
      </div>
      {/* Always there, so that what appears in it is announced. */}
      <div role="status">
        {isFetching ? <Waiting /> : data ? <span className="sr-only">Translated</span> : null}
      </div>

      {data ? (
        <>
          <div className="flex items-start justify-between gap-3">
            <div className="min-w-0 flex-1">
              {data.engine === "dictionary" ? (
                <JapaneseEntries entries={data.entries} readingsSwitch={kanji || undefined} />
              ) : data.to === "ja" ? (
                <JapaneseText
                  key={data.text}
                  text={data.text}
                  className="text-[1.375rem] font-semibold text-fg"
                />
              ) : (
                <p
                  lang={data.to}
                  className="text-[1.375rem] leading-9 font-semibold [overflow-wrap:anywhere] whitespace-pre-wrap text-fg"
                >
                  {data.text}
                </p>
              )}
            </div>
            <CopyButton key={translated(data)} text={translated(data)} />
          </div>
          {data.engine === "service" && (
            <div className="mt-3 flex flex-wrap items-center justify-between gap-2">
              <p className="min-w-0 flex-1 basis-60 text-xs text-muted">
                Translated by this installation&apos;s translation service. Machine translations can
                be wrong.
              </p>
              {kanji && <ReadingsSwitch />}
            </div>
          )}
          {ai && (
            <TranslationAI
              key={JSON.stringify([request, data.from, translated(data)])}
              translation={{
                phrase: request.text,
                translation: translated(data),
                from,
                to: data.to,
              }}
              readingsSwitch={!kanji && !data.entries.some((e) => e.ruby.some((r) => r.reading))}
            />
          )}
        </>
      ) : isFetching ? (
        <div aria-hidden className="space-y-2.5 pt-2 pb-1">
          <div className="h-7 w-3/5 animate-pulse rounded bg-line" />
          <div className="h-7 w-2/5 animate-pulse rounded bg-line [animation-delay:200ms]" />
        </div>
      ) : (
        <div role="alert" className="flex flex-wrap items-center gap-x-4 gap-y-2">
          <p className="text-fg">
            {error instanceof ApiError ? error.message : "The translation couldn't be loaded."}
          </p>
          <button
            type="button"
            onClick={() => {
              card.current?.focus();
              void refetch();
            }}
            className="inline-flex h-9 items-center rounded-lg border border-line-strong px-3 text-sm font-medium text-fg hover:bg-raised pointer-coarse:min-h-11"
          >
            Try again
          </button>
        </div>
      )}
    </section>
  );
}

/** A service that has been idle loads its model first, which takes a while. */
const SLOW_MS = 2000;

function Waiting() {
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    const timer = setTimeout(() => setSlow(true), SLOW_MS);
    return () => clearTimeout(timer);
  }, []);
  return (
    <p className="flex items-center gap-2 py-1 text-sm text-fg-soft">
      <Loader2 aria-hidden className="size-4 shrink-0 animate-spin text-accent" />
      {slow
        ? "Translating… The translation service may be starting up, which can take a little while."
        : "Translating…"}
    </p>
  );
}

function otherThan(taken: string, preferred: string): string {
  if (preferred !== taken && preferred !== "auto") return preferred;
  return taken === "en" ? "ja" : "en";
}
