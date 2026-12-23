import { queryOptions } from "@tanstack/react-query";
import { lookupJapanese } from "./api";

const SCRIPT = /[\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Han}]/u;
const ROMAJI =
  /^(?=.{5})(?:(?:[kgsztdbpc](?=[kgsztdbpc]))?(?:[kgnhbpmrzjst]y|sh|ch|ts|[kgsztdnhbpmrywjfv])?[aiueoāīūēōâîûêô]|n'?|m(?=[bp]))+$/i;

/**
 * Whether a query is worth asking the server about, to spare every other
 * search a request. The server has the actual rules (internal/japanese), so
 * this only has to let through everything that they accept.
 */
export function mayAskForJapanese(q: string): boolean {
  const s = q.trim().replace(/[\s?!.？！。]+$/, "");
  if (!s || s.startsWith("!") || q.length > 400) return false;
  const words = /\s/.test(s);
  if (words) return /\b(?:japanese|english)\b/i.test(s);
  return SCRIPT.test(s) || ROMAJI.test(s.replace(/^["'“‘]|["'”’]$/g, ""));
}

/** Answered from the server's local dictionary. Failures aren't kept. */
export const japaneseQuery = (text: string) =>
  queryOptions({
    queryKey: ["japanese", text],
    queryFn: ({ signal }) => lookupJapanese(text, signal),
    staleTime: 10 * 60_000,
    retry: false,
  });
