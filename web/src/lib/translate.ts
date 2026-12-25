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
  /^\s*(?:(?:please|(?:can|could|would) you|peux-tu|pouvez-vous|tu peux|vous pouvez|(?:kun|kan|wil) je|(?:kunt|kan|wilt) u|kannst du|k(?:ö|oe|o)nnen sie|k(?:ö|oe|o)nntest du)\s+(?:(?:please|me|bitte)\s+)?)?(?:translate|traduire|traduis|traduisez|traduit|vertaal|vertalen|(?:ü|ue|u)bersetz(?:en|e)?)(?:[\s:：]|(?=[「『\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Han}]))/iu;
const LANGUAGE_NAME =
  /english|french|dutch|german|spanish|italian|italien|italiaans|portuguese|japanese|anglais|fran[cç]ais|n[ée]erlandais|allemand|espagnol|portugais|japonais|engels|frans|nederlands|duits|spaans|portugees|japans|englisch|franz(?:ö|oe|o)sisch|niederl(?:ä|ae|a)ndisch|deutsch|spanisch|portugiesisch|japanisch|英語|フランス語|オランダ語|ドイツ語|スペイン語|イタリア語|ポルトガル語|日本語|英訳/i;

/**
 * Searches are cut to the server's limit, except what could be a translation
 * request: without its ending, the start of one looks like any other search and
 * would be sent to the search providers. The server decides about those, with
 * the same rule (translate.MayAsk).
 */
export function clipQuery(q: string): string {
  if (q.length <= MAX_QUERY) return q;
  const s = q.normalize("NFC");
  if (VERB.test(s) || LANGUAGE_NAME.test(s.slice(-60))) return q;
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
