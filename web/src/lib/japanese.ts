import { queryOptions } from "@tanstack/react-query";
import type { JapaneseEntry } from "../gen/api";
import { getReadings, lookupJapanese } from "./api";

const SCRIPT = /[\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Han}]/u;
// Each position can match in one way only, so long input can't backtrack: this
// runs while rendering.
const ROMAJI =
  /^(?=.{5})(?:(?:([kgsztdbpcfhjvmrwy])(?=\1)|t(?=ch))?(?:[kgnhbpmrzjstc]y|dz|sh|ch|ts|[kgsztdnhbpmrywjfv])?[aiueoāīūēōâîûêô]|n(?![aiueoāīūēōâîûêôy])'?|m(?=[bp]))+$/i;
const QUOTES = /^["'“”‘’「」『』]+|["'“”‘’「」『』]+$/g;

/**
 * Whether a query is worth asking the server about, to spare every other
 * search a request. The server has the actual rules (internal/japanese), so
 * this only has to let through everything that they accept.
 */
export function mayAskForJapanese(q: string): boolean {
  if (q.length > 400) return false;
  const s = q
    .normalize("NFC")
    .trim()
    .replace(/[\s?!.？！。]+$/, "")
    .replace(QUOTES, "")
    .trim();
  if (!s || s.startsWith("!")) return false;
  const words = /\s/.test(s);
  if (words) {
    return (
      /\b(?:japanese|english)\b|日本語|英語|英訳/i.test(s) ||
      (/\btranslate\b/i.test(s) && SCRIPT.test(s))
    );
  }
  return SCRIPT.test(s) || ROMAJI.test(s);
}

/** How a word is normally written. */
export const headword = (e: JapaneseEntry) => (e.kanji && !e.usuallyKana ? e.kanji : e.kana);

/**
 * Answered from the server's local dictionary. Failures aren't kept, and
 * neither is finding nothing: the dictionary may still be downloading.
 */
export const japaneseQuery = (text: string) =>
  queryOptions({
    queryKey: ["japanese", text],
    queryFn: ({ signal }) => lookupJapanese(text, signal),
    staleTime: (query) => (query.state.data?.entries.length ? 10 * 60_000 : 0),
    retry: false,
  });

const KANJI = /[\p{Script=Han}〆]/u;
/** The server's limit for a text to analyse (japanese.MaxReadings). */
const MAX_READINGS = 4000;

export const hasKanji = (text: string) => KANJI.test(text);
export const mayHaveReadings = (text: string) => hasKanji(text) && text.length <= MAX_READINGS;

/**
 * How the kanji in a text are read. Only ask while readings are shown: the
 * server loads a dictionary for this. Kept in memory only, and not at all when
 * the server has no such dictionary (yet).
 */
export const readingsQuery = (text: string) =>
  queryOptions({
    queryKey: ["japanese", "readings", text],
    queryFn: ({ signal }) => getReadings(text, signal),
    staleTime: (query) => (query.state.data?.available ? Infinity : 0),
    gcTime: 10 * 60_000,
    retry: false,
    refetchOnWindowFocus: false,
  });
