import { queryOptions, useQueries, useQuery } from "@tanstack/react-query";
import type { Shortcut } from "../gen/api";
import { lookupBang } from "./api";
import { lensesQuery } from "./queries";

/** Limits enforced by the server. */
export const MAX_SHORTCUTS = 8;
export const MAX_SHORTCUT_LABEL = 40;

/** null when the bang doesn't exist (any more). */
export const bangLookupQuery = (trigger: string) =>
  queryOptions({
    queryKey: ["bangs", "lookup", trigger.toLowerCase()],
    queryFn: ({ signal }) => lookupBang(trigger, signal),
    staleTime: 10 * 60_000,
  });

export type ShortcutState = "loading" | "ready" | "missing";

/**
 * Whether each shortcut's bang or lens still exists. A failed check counts as
 * ready: only a definite answer may hide a shortcut.
 */
export function useShortcutStates(shortcuts: readonly Shortcut[]): ShortcutState[] {
  const triggers = [...new Set(shortcuts.flatMap((s) => (s.trigger ? [s.trigger] : [])))];
  const bangs = useQueries({ queries: triggers.map(bangLookupQuery) });
  const lenses = useQuery({ ...lensesQuery, enabled: shortcuts.some((s) => s.kind === "lens") });
  return shortcuts.map((s) => {
    if (s.kind === "link") return "ready";
    const check = s.kind === "lens" ? lenses : bangs[triggers.indexOf(s.trigger ?? "")];
    if (!check?.isSuccess) return check?.isPending && !check.failureCount ? "loading" : "ready";
    const found =
      s.kind === "lens" ? lenses.data?.some((lens) => lens.id === s.lensId) : check.data !== null;
    return found ? "ready" : "missing";
  });
}

const PRIVATE_SUFFIX =
  /\.(local|localhost|lan|home|internal|intranet|corp|private|test|home\.arpa)$/;

/**
 * Host to request a site icon for, or null when the icon fetcher could never
 * reach it (IP addresses, single-label names and private-use domains) or the
 * server refuses the link (credentials), which the editor shows until it does.
 */
export function iconHost(url: string): string | null {
  if (!URL.canParse(url)) return null;
  const { protocol, hostname } = new URL(url);
  const host = hostname.replace(/\.$/, "");
  if (protocol !== "http:" && protocol !== "https:") return null;
  // The parser drops an empty "@", which the server still refuses.
  if (/^[^/]*\/\/[^/?#]*@/.test(url)) return null;
  if (!host.includes(".") || /^[\d.]+$/.test(host) || PRIVATE_SUFFIX.test(host)) return null;
  return host;
}
