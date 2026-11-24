export const LANGUAGES = [
  { value: "auto", label: "Automatic" },
  { value: "all", label: "All languages" },
  { value: "en", label: "English" },
  { value: "fr", label: "Français" },
  { value: "nl", label: "Nederlands" },
  { value: "de", label: "Deutsch" },
  { value: "es", label: "Español" },
  { value: "it", label: "Italiano" },
  { value: "pt", label: "Português" },
  { value: "ja", label: "日本語" },
] as const;

export type SearchLanguage = (typeof LANGUAGES)[number]["value"];

export const DEFAULT_LANGUAGE_VALUE = "default" as const;

const SEARCH_LANGUAGE_SET: ReadonlySet<string> = new Set(LANGUAGES.map((l) => l.value));

export function isSearchLanguage(value: unknown): value is SearchLanguage {
  return typeof value === "string" && SEARCH_LANGUAGE_SET.has(value);
}

export function languageLabel(code: string): string {
  return LANGUAGES.find((l) => l.value === code)?.label ?? code;
}
