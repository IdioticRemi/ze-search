import { queryOptions } from "@tanstack/react-query";
import { translateText } from "./api";

/** The languages the server accepts (internal/translate). */
export const TRANSLATION_LANGUAGES = [
  { value: "en", label: "English" },
  { value: "fr", label: "French" },
  { value: "nl", label: "Dutch" },
  { value: "de", label: "German" },
  { value: "es", label: "Spanish" },
  { value: "it", label: "Italian" },
  { value: "pt", label: "Portuguese" },
  { value: "ja", label: "Japanese" },
] as const;

export const translationLanguage = (code: string) =>
  TRANSLATION_LANGUAGES.find((l) => l.value === code)?.label ?? "Detected";

const MAX_QUERY = 512;
const VERB =
  /^\s*(?:(?:please|can you|could you|would you)\s.{0,20})?(?:translate|tradui|vertaal|vertalen|(?:ü|ue|u)bersetz)/i;
const ENDING =
  /\s(?:in|to|into|en|vers|au|naar|ins|auf|nach|im)\s(?:le |het |l['’])?(?:english|french|dutch|german|spanish|italian|portuguese|japanese|anglais|fran[cç]ais|n[ée]erlandais|allemand|espagnol|italien|portugais|japonais|engels|frans|nederlands|duits|spaans|italiaans|portugees|japans|[\p{L}]{4,14}isch(?:en?)?|deutsch(?:en?)?)(?:\s(?:vertalen|(?:ü|ue|u)bersetzen))?[\s?!.]*$/iu;

/**
 * Searches are cut to the server's limit, except long translation requests:
 * without its ending, the start of one would look like an ordinary search and
 * be sent to the search providers. The server refuses the whole one instead.
 */
export function clipQuery(q: string): string {
  if (q.length <= MAX_QUERY || VERB.test(q) || ENDING.test(q.slice(-60))) return q;
  return q.slice(0, MAX_QUERY);
}

/** Kept in memory only, for Back and Forward. Failures aren't kept. */
export const translationQuery = (p: { text: string; from: string; to: string }) =>
  queryOptions({
    queryKey: ["translate", p.text, p.from, p.to],
    queryFn: ({ signal }) => translateText(p, signal),
    staleTime: Infinity,
    gcTime: 10 * 60_000,
    retry: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });
