import { useQueryClient } from "@tanstack/react-query";
import { ArrowLeft } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import type { Definition, DefinitionGroup } from "../gen/api";
import { definitionQuery } from "../lib/queries";

const SHOWN = 3;
const SOURCE = "https://github.com/globalwordnet/english-wordnet";

/**
 * A dictionary entry, which must have at least one group. Synonyms replace the
 * entry in place, without a new search. Set key to the word, so another word
 * starts afresh.
 *
 * compact is for the search box dropdown: no card of its own, and buttons are
 * left out of the tab order because focus leaving the input closes the list.
 */
export function DefinitionCard({
  definition,
  compact = false,
}: {
  definition: Definition;
  compact?: boolean;
}) {
  const qc = useQueryClient();
  const [synonym, setSynonym] = useState<Definition | null>(null);
  const shown = synonym ?? definition;
  const [failed, setFailed] = useState<string | null>(null);
  const requested = useRef<string | null>(null);
  const title = shown.groups[0].word;

  // The pressed button is gone once the entry changes: keep keyboard users
  // here, unless they moved on while it loaded.
  const heading = useRef<HTMLHeadingElement>(null);
  const previous = useRef(shown);
  useEffect(() => {
    const lost = document.activeElement === document.body;
    if (previous.current !== shown && !compact && lost) heading.current?.focus();
    previous.current = shown;
  }, [shown, compact]);

  // The current entry stays until the next one arrives, and if it doesn't.
  async function define(word: string) {
    requested.current = word;
    setFailed(null);
    try {
      const next = await qc.fetchQuery(definitionQuery(word));
      if (requested.current === word && next.groups.length > 0)
        setSynonym(next === definition ? null : next);
    } catch {
      if (requested.current === word) setFailed(word);
    }
  }

  function back() {
    requested.current = null;
    setFailed(null);
    setSynonym(null);
  }

  const tabIndex = compact ? -1 : undefined;
  return (
    <section
      aria-label="Definition"
      className={compact ? "" : "rounded-xl border border-line bg-surface px-5 py-4"}
    >
      {synonym !== null && (
        <button
          type="button"
          tabIndex={tabIndex}
          onClick={back}
          className="mb-1 -ml-1 inline-flex items-center gap-1 rounded px-1 text-sm text-fg-soft hover:text-fg pointer-coarse:min-h-11"
        >
          <ArrowLeft aria-hidden className="size-3.5" />
          Back to {definition.inflectedForm ?? definition.groups[0].word}
        </button>
      )}
      <h2
        ref={heading}
        tabIndex={-1}
        className={`font-semibold break-words text-fg outline-none ${compact ? "text-base" : "text-[1.625rem] leading-9"}`}
      >
        {title}
      </h2>
      {shown.inflectedForm && (
        <p className="text-sm text-muted">
          “{shown.inflectedForm}” is a form of {title}
        </p>
      )}
      {failed !== null && (
        <p role="alert" className="text-sm text-danger">
          Couldn&apos;t look up “{failed}”. Try again.
        </p>
      )}
      {shown.groups.map((g, i) => (
        <Group
          key={`${title}:${g.word}:${g.partOfSpeech}`}
          group={g}
          named={g.word !== (shown.groups[i - 1]?.word ?? title)}
          compact={compact}
          onDefine={(word) => void define(word)}
        />
      ))}
      <p className={`text-xs text-muted ${compact ? "mt-2" : "mt-3"}`}>
        English only ·{" "}
        {compact ? (
          "Open English WordNet"
        ) : (
          <a href={SOURCE} rel="noreferrer" className="hover:underline">
            Open English WordNet
          </a>
        )}
      </p>
    </section>
  );
}

function Group({
  group,
  named,
  compact,
  onDefine,
}: {
  group: DefinitionGroup;
  named: boolean;
  compact: boolean;
  onDefine: (word: string) => void;
}) {
  const [all, setAll] = useState(false);
  const { word, partOfSpeech, senses } = group;
  const tabIndex = compact ? -1 : undefined;
  return (
    <div className={compact ? "mt-1.5" : "mt-3"}>
      <h3 className="text-sm text-muted">
        {named && <span className="font-medium text-fg-soft">{word} · </span>}
        <span className="italic">{partOfSpeech}</span>
      </h3>
      <ol className="list-decimal pl-5 marker:text-sm marker:text-muted">
        {(all ? senses : senses.slice(0, SHOWN)).map((s, i) => (
          <li key={i} className={`break-words text-fg ${compact ? "text-sm" : "mt-1"}`}>
            {s.definition}
            {s.example && <p className="text-sm text-fg-soft">“{s.example}”</p>}
            {s.synonyms.length > 0 && (
              <p className="text-sm text-muted">
                Similar:{" "}
                {s.synonyms.slice(0, 6).map((w, j) => (
                  <span key={w}>
                    {j > 0 && ", "}
                    <button
                      type="button"
                      tabIndex={tabIndex}
                      onClick={() => onDefine(w)}
                      className="text-link hover:underline pointer-coarse:min-h-8"
                    >
                      {w}
                    </button>
                  </span>
                ))}
              </p>
            )}
          </li>
        ))}
      </ol>
      {senses.length > SHOWN && (
        <button
          type="button"
          tabIndex={tabIndex}
          aria-expanded={all}
          aria-label={`Show ${all ? "fewer" : "more"} meanings of ${word}, ${partOfSpeech}`}
          onClick={() => setAll(!all)}
          className="mt-1 text-sm font-medium text-link hover:underline pointer-coarse:min-h-11"
        >
          {all ? "Show less" : `Show more (${senses.length - SHOWN})`}
        </button>
      )}
    </div>
  );
}

/** For a word that isn't in the dictionary, which may well be another language. */
export function NoDefinition({ word }: { word: string }) {
  return (
    <p className="text-sm break-words text-muted">
      “{word}” isn&apos;t in the built-in dictionary, which is English only.
    </p>
  );
}
