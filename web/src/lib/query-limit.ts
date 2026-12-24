/** The server rejects longer queries (maxQueryLen in internal/server/handlers.go). */
export const MAX_QUERY_BYTES = 512;

const encoder = new TextEncoder();
const scratch = new Uint8Array(MAX_QUERY_BYTES);

/** The longest start of `text` the server accepts. Its cost doesn't grow with the text. */
export function fitQuery(text: string): string {
  return text.slice(0, encoder.encodeInto(text, scratch).read);
}

/** How many characters must go before the server accepts `text`; 0 when it fits. */
export function excessChars(text: string): number {
  return text.length - fitQuery(text).length;
}

export const tooLongText = (excess: number) =>
  `Too long to search. Remove at least ${excess.toLocaleString()} ${excess === 1 ? "character" : "characters"}.`;
