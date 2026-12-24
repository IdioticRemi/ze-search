import { useState } from "react";
import type { JapaneseEntry } from "../gen/api";
import { useReadings } from "../lib/device";
import { headword } from "../lib/japanese";
import { ReadingsSwitch, Ruby } from "./japanese-text";

const SHOWN = 2;
const JMDICT = "https://www.edrdg.org/wiki/index.php/JMdict-EDICT_Dictionary_Project";
const LICENCE = "https://www.edrdg.org/edrdg/licence.html";

/** JMdict's licence asks for this wherever its words are shown. */
export function JMdictCredit() {
  return (
    <>
      <a href={JMDICT} rel="noreferrer" className="underline underline-offset-2 hover:text-fg">
        JMdict
      </a>{" "}
      by the EDRDG,{" "}
      <a href={LICENCE} rel="noreferrer" className="underline underline-offset-2 hover:text-fg">
        CC BY-SA 4.0
      </a>
    </>
  );
}

const JAPANESE =
  /([\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Han}][\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Han}ー々]*)/u;

/** Other text that quotes Japanese words, which need their own language and font. */
export function Mixed({ text }: { text: string }) {
  return text.split(JAPANESE).map((part, i) =>
    i % 2 ? (
      <span key={i} lang="ja">
        {part}
      </span>
    ) : (
      part
    ),
  );
}

/** Dictionary entries, of which there must be at least one. Set key to the query. */
export function JapaneseCard({ entries }: { entries: JapaneseEntry[] }) {
  return (
    <section
      aria-label="Japanese dictionary"
      className="rounded-xl border border-line bg-surface px-5 py-4"
    >
      <JapaneseEntries entries={entries} />
    </section>
  );
}

/**
 * The entries and their credit, for use in any card. The switch for readings
 * shows when a word has any, unless readingsSwitch decides.
 */
export function JapaneseEntries({
  entries,
  readingsSwitch = entries.some((e) => e.ruby.some((r) => r.reading)),
}: {
  entries: JapaneseEntry[];
  readingsSwitch?: boolean;
}) {
  const [all, setAll] = useState(false);
  const more = entries.length - SHOWN;
  return (
    <>
      <div className="space-y-4">
        {(all ? entries : entries.slice(0, SHOWN)).map((e, i) => (
          <Entry key={i} entry={e} />
        ))}
      </div>
      {more > 0 && (
        <button
          type="button"
          aria-expanded={all}
          onClick={() => setAll(!all)}
          className="mt-2 text-sm font-medium text-link hover:underline pointer-coarse:min-h-11"
        >
          {all ? "Show fewer words" : `Show ${more} more ${more === 1 ? "word" : "words"}`}
        </button>
      )}
      <div className="mt-3 flex flex-wrap items-center justify-between gap-2">
        <p className="text-xs text-muted">
          <JMdictCredit />
        </p>
        {readingsSwitch && <ReadingsSwitch />}
      </div>
    </>
  );
}

function Entry({ entry: e }: { entry: JapaneseEntry }) {
  const word = headword(e);
  const readings = useReadings();
  return (
    <div>
      <div className="flex flex-wrap items-baseline gap-x-3">
        <h2
          lang="ja"
          aria-label={word}
          data-readings={readings}
          className={`text-[1.625rem] font-semibold break-words text-fg ${word === e.kana ? "leading-10" : "ja-readings"}`}
        >
          <Ruby parts={e.ruby} shown={readings !== "off"} />
        </h2>
        <p className="min-w-0 break-words text-fg-soft">
          {word !== e.kana && (
            <>
              <span lang="ja">{e.kana}</span>
              <span aria-hidden> · </span>
            </>
          )}
          <span lang="ja-Latn">{e.romaji}</span>
        </p>
      </div>
      {e.usuallyKana && (
        <p className="text-sm text-muted">
          Usually in kana. In kanji: <span lang="ja">{e.kanji}</span>
        </p>
      )}
      {e.otherReadings.length > 0 && (
        <p className="text-sm text-muted">
          Also read <span lang="ja">{e.otherReadings.join("、")}</span>
        </p>
      )}
      <ol className="mt-1 list-decimal pl-5 marker:text-sm marker:text-muted">
        {e.senses.map((s, i) => {
          const pos = s.partsOfSpeech.join(", ");
          return (
            <li key={i} className="mt-1 break-words text-fg">
              {pos !== "" && pos !== e.senses[i - 1]?.partsOfSpeech.join(", ") && (
                <span className="block text-sm text-muted italic">{pos}</span>
              )}
              <Mixed text={s.meanings.join("; ")} />
              {s.notes.length > 0 && (
                <span className="block text-sm text-fg-soft">
                  <Mixed text={s.notes.join(" · ")} />
                </span>
              )}
            </li>
          );
        })}
      </ol>
    </div>
  );
}
