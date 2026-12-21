import {
  infiniteQueryOptions,
  queryOptions,
  useQuery,
  type QueryClient,
} from "@tanstack/react-query";
import { useSyncExternalStore } from "react";
import type { AlertsStatus, AlertVertical, Watch } from "../gen/api";
import {
  getActiveProfileHeader,
  getAlertsStatus,
  getAlertsSummary,
  listAlertItems,
  listWatches,
} from "./api";
import { readAlertsHints, writeAlertsHints } from "./device";

export const ALERTS_KEY = ["alerts"] as const;

export const alertsStatusQuery = queryOptions({
  queryKey: [...ALERTS_KEY, "status"],
  queryFn: getAlertsStatus,
  staleTime: 60_000,
});

/** A watch the worker is about to run (just created, resumed or "Check now"),
 * judged by the server clock so a skewed device clock can't fake it. */
export function isChecking(w: Watch): boolean {
  if (w.paused) return false;
  return w.status === "pending" || !!w.due;
}

/** Watches refresh quickly only while one is about to run, otherwise on focus. */
export const watchesQuery = queryOptions({
  queryKey: [...ALERTS_KEY, "watches"],
  queryFn: listWatches,
  staleTime: 15_000,
  refetchInterval: (q) => (q.state.data?.some((w) => isChecking(w)) ? 2_000 : false),
});

/** Inbox items, newest first, in pages ("Show older" loads the next one). */
export const alertItemsQuery = (unreadOnly: boolean) =>
  infiniteQueryOptions({
    queryKey: [...ALERTS_KEY, "items", unreadOnly ? "unread" : "all"],
    queryFn: ({ pageParam }) => listAlertItems({ unread: unreadOnly, before: pageParam }),
    initialPageParam: 0,
    getNextPageParam: (last) => (last.more ? last.items.at(-1)?.id : undefined),
    staleTime: 15_000,
  });

export const alertsSummaryQuery = queryOptions({
  queryKey: [...ALERTS_KEY, "summary"],
  queryFn: getAlertsSummary,
  staleTime: 60_000,
});

export function invalidateAlerts(qc: QueryClient) {
  void qc.invalidateQueries({ queryKey: ALERTS_KEY });
}

// ---- device hint: does this profile have watches? ----
//
// The header only asks for an unread count when this device has seen the
// profile create or list a watch, so people who never watch anything make no
// alerts requests at all. The hint is a non-secret profile handle (or "local"
// in single-user mode), never a query.

const hintListeners = new Set<() => void>();

function scope(): string {
  return getActiveProfileHeader() ?? "local";
}

export function setWatchingHint(watching: boolean) {
  const s = scope();
  const hints = readAlertsHints();
  if (hints.includes(s) === watching) return;
  writeAlertsHints(watching ? [...hints, s] : hints.filter((h) => h !== s));
  for (const fn of hintListeners) fn();
}

export function useWatchingHint(): boolean {
  return useSyncExternalStore(
    (cb) => {
      hintListeners.add(cb);
      return () => hintListeners.delete(cb);
    },
    () => readAlertsHints().includes(scope()),
    () => false,
  );
}

/** Unread count for the header badge, or null when the profile isn't watching anything here. */
export function useUnreadAlerts(): number | null {
  const hint = useWatchingHint();
  const q = useQuery({ ...alertsSummaryQuery, enabled: hint });
  if (!hint || !q.data) return null;
  return q.data.unread;
}

// ---- copy ----

export function verticalLabel(v: string): string {
  return v === "news" ? "News" : "Web";
}

export function alertVertical(status: AlertsStatus | undefined, v: string) {
  return status?.verticals.find((x) => x.vertical === v);
}

/** Why watches can't run (installation-wide or for one tab), in plain words. */
export function unavailableReason(status: AlertsStatus, av?: AlertVertical): string | null {
  if (!status.available) {
    return "Alerts are off on this installation because watched searches can't be stored encrypted. The operator needs to set ZE_SECRET_KEY.";
  }
  switch (av?.reason) {
    case "tab_disabled":
      return `The ${verticalLabel(av.vertical)} tab is turned off on this installation.`;
    case "no_eligible_providers":
      return `No provider here can run watches on ${verticalLabel(av.vertical)}. Watches only use free, primary providers whose terms allow keeping results.`;
    case "no_providers":
      return `No search provider is configured for ${verticalLabel(av.vertical)}.`;
    case undefined:
    case "":
      return null;
    default:
      return "Watches can't run on this tab right now.";
  }
}

export const EXCLUDED_REASON: Record<string, string> = {
  metered: "charges per search",
  fallback: "only used as a fallback",
  retention: "terms don't allow keeping results",
};
