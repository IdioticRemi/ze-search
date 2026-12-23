import { boundPaste, cleanPaste, type CleanedPaste } from "./clean-paste";
import { looksSensitiveQuery } from "./sensitive";

/**
 * A pasted error or credential. While any piece of it is in the search box,
 * the text isn't used for suggestions or lookups. Kept in memory only.
 */
export type HeldPaste = {
  /** The paste as the box shows it, or null when it's too large to compare. */
  text: string | null;
  /** The cleaner search on offer; null once declined, or when there is none. */
  offer: CleanedPaste | null;
};

const MAX_COMPARED = 16_000;
/** Shorter pieces are too common to say anything about the paste. */
const PIECE = 6;

/** What to hold back after a paste, or null for ordinary text. `earlier` is still in the box. */
export function pasteToHold(
  paste: { text: string; before?: string; after?: string },
  earlier: HeldPaste | null,
): HeldPaste | null {
  const offer = cleanPaste(paste.text, paste.before, paste.after);
  if (!offer && !looksSensitiveQuery(boundPaste(paste.text))) return null;
  const parts = earlier ? [earlier.text, paste.text] : [paste.text];
  const whole = parts.every((t) => t !== null) ? parts.join("\n") : null;
  const text = whole !== null && whole.length <= MAX_COMPARED ? whole : null;
  return { text: text?.replace(/[\r\n]+/g, " ") ?? null, offer };
}

/** Whether `value` still contains a piece of the held paste. */
export function stillHolds(held: HeldPaste, value: string): boolean {
  if (value.trim().length < PIECE) return false;
  if (held.text === null || value.length > MAX_COMPARED) return true;
  for (let i = 0; i + PIECE <= value.length; i++) {
    if (held.text.includes(value.slice(i, i + PIECE))) return true;
  }
  return false;
}

/** How much text one change put into the box. */
export function insertedLength(before: string, after: string): number {
  const shorter = Math.min(before.length, after.length);
  let start = 0;
  while (start < shorter && before[start] === after[start]) start++;
  let end = 0;
  while (end < shorter - start && before.at(-1 - end) === after.at(-1 - end)) end++;
  return after.length - start - end;
}
