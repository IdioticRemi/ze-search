import type { Definition } from "../../gen/api";

/** The server accepts this many characters; the longest dictionary entry has 71. */
const MAX_WORD = 80;

const BEFORE = [/^define(?:\s*:\s*|\s+)(.+)$/i, /^(?:the )?(?:definition|meaning) of\s+(.+)$/i];
// "meaning" ends many ordinary searches, so only a single word counts before it.
const AFTER = [/^(.+)\s+definition$/i, /^(\S+)\s+meaning$/i];
/** Things in their own right, not words to define: "high definition", "double meaning". */
const COMPOUNDS = new Set(["high", "ultra high", "standard", "double", "hidden"]);

/**
 * The word or phrase that a normalised query asks to define, or null. It only
 * reads the query's shape: "define function in python" yields a phrase that the
 * dictionary doesn't have, so it shows no card.
 */
export function defineQuery(q: string): string | null {
  let word: string | undefined;
  for (const re of BEFORE) word ??= re.exec(q)?.[1];
  if (word === undefined) {
    for (const re of AFTER) word ??= re.exec(q)?.[1];
    if (word === undefined || COMPOUNDS.has(word.toLowerCase())) return null;
  }
  word = word.replace(/^["“‘'](.+)["”’']$/, "$1").trim();
  return /\p{L}/u.test(word) && Array.from(word).length <= MAX_WORD ? word : null;
}

/** One line for screen readers: the first meaning. */
export function definitionSummary({ groups: [g] }: Definition): string {
  return `${g.word}, ${g.partOfSpeech}: ${g.senses[0].definition}`;
}
