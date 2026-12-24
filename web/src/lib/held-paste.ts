import { boundPaste, cleanPaste, looksPrivate, type CleanedPaste } from "./clean-paste";
import { looksSensitiveQuery, sensitiveParts } from "./sensitive";

/**
 * A pasted error, credential or other private-looking text. While any piece of it is in the search box,
 * the text isn't used for suggestions or lookups. Kept in memory only.
 */
export type HeldPaste = {
  /** Every short piece of the paste as the box shows it, or null when it's too large. */
  pieces: ReadonlySet<string> | null;
  /** The cleaner search on offer; null once declined, or when there is none. */
  offer: CleanedPaste | null;
};

export type Insertion = { text: string; before: string; after: string };

const MAX_COMPARED = 16_000;
/** Shorter pieces are too common to say anything about the paste. */
const PIECE = 6;
/** For credentials, which can be shorter than that. */
const SHORT_PIECE = 3;

function piecesOf(text: string, size: number): Set<string> | null {
  if (text.length > MAX_COMPARED) return null;
  const shown = text.replace(/[\r\n]+/g, " ");
  const pieces = new Set<string>();
  for (let i = 0; i + size <= shown.length; i++) pieces.add(shown.slice(i, i + size));
  return pieces;
}

/** What to hold back after a paste, or null for ordinary text. `earlier` is still in the box. */
export function pasteToHold(paste: Insertion, earlier: HeldPaste | null): HeldPaste | null {
  // "!gh Error: ..." is a bang and an error.
  const bang = /^\s*![^\s!]{1,64}\s+/.exec(paste.text)?.[0] ?? "";
  const offer = cleanPaste(paste.text.slice(bang.length), paste.before + bang, paste.after);
  // The words around it can show that it's a credential: "password: " and then a paste.
  const { before, after } = paste;
  const bounded = boundPaste(paste.text);
  const inPlace = `${before.slice(-MAX_COMPARED)}${bounded}${after.slice(0, MAX_COMPARED)}`;
  const secret = looksSensitiveQuery(bounded) || looksSensitiveQuery(inPlace);
  const own = sensitiveParts(bounded).join("\n");
  if (!offer && !secret && !looksPrivate(paste.text)) return null;
  const pieces = piecesOf(paste.text, PIECE);
  if (pieces && secret) {
    for (const piece of piecesOf(own || paste.text, SHORT_PIECE) ?? []) pieces.add(piece);
  }
  if (!earlier || !pieces) return { pieces, offer };
  const both = earlier.pieces && new Set([...earlier.pieces, ...pieces]);
  return { pieces: both && both.size <= 2 * MAX_COMPARED ? both : null, offer };
}

/** Whether `value` still contains a piece of the held paste. */
export function stillHolds(held: HeldPaste, value: string): boolean {
  if (held.pieces === null) return value.trim().length >= PIECE;
  if (value.length > MAX_COMPARED) return true;
  for (let i = 0; i + SHORT_PIECE <= value.length; i++) {
    if (held.pieces.has(value.slice(i, i + PIECE))) return true;
    if (held.pieces.has(value.slice(i, i + SHORT_PIECE))) return true;
  }
  return false;
}

/** Whether undo brought the held paste back into `value`. */
export const returnedIn = (held: HeldPaste, value: string) =>
  held.pieces === null ? value.length > MAX_COMPARED : stillHolds(held, value);

/** What one edit put into the box. The caret is left right after it. */
export function insertion(previous: string, value: string, caret: number): Insertion {
  const shorter = Math.min(previous.length, value.length);
  let end = 0;
  const maxEnd = Math.min(shorter, value.length - caret);
  while (end < maxEnd && previous.at(-1 - end) === value.at(-1 - end)) end++;
  let start = 0;
  while (start < shorter - end && previous[start] === value[start]) start++;
  const stop = value.length - end;
  return {
    text: value.slice(start, stop),
    before: value.slice(0, start),
    after: value.slice(stop),
  };
}
