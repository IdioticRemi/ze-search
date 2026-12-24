import { useInfiniteQuery, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Bell, CircleAlert, Pause, Play, RefreshCw, Trash2 } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { SessionErrorScreen, SignInGate } from "../components/auth-views";
import { BackLink } from "../components/chrome";
import type { AlertItem, AlertReadInput, Watch } from "../gen/api";
import {
  ApiError,
  checkWatchNow,
  deleteWatch,
  markAlertItemsRead,
  setWatchPaused,
} from "../lib/api";
import {
  ALERTS_KEY,
  alertItemsQuery,
  alertsStatusQuery,
  alertVertical,
  invalidateAlerts,
  isChecking,
  setWatchingHint,
  unavailableReason,
  verticalLabel,
  watchesQuery,
} from "../lib/alerts";
import { useAuthSession, useProfileMutation } from "../lib/auth";
import { formatPublished } from "../lib/format";
import { OpensIn, OutLink } from "../components/out-link";
import { usePrefs } from "../lib/queries";

const button =
  "inline-flex min-h-11 items-center gap-1.5 rounded-lg border border-line px-3 text-sm text-fg-soft hover:border-line-strong hover:text-fg disabled:opacity-50 sm:min-h-9 pointer-coarse:min-h-11";

export function AlertsPage() {
  const {
    session,
    keyMode,
    modeKnown,
    authenticated,
    waitingForSession,
    error,
    isFetching,
    refetch,
  } = useAuthSession();
  if (waitingForSession) return <div className="min-h-dvh" />;
  if (!modeKnown) {
    return (
      <SessionErrorScreen error={error} retrying={isFetching} onRetry={() => void refetch()} />
    );
  }
  if (keyMode && !authenticated) return <SignInGate returnTo="/alerts" />;
  return <AlertsContent key={session?.profileId ?? "none"} />;
}

/** Wall clock for relative times, refreshed every 30 s (and on every render it causes). */
function useNow(): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 30_000);
    return () => clearInterval(t);
  }, []);
  return now;
}

/** Relative time that never says "just now" about the future. */
function when(iso: string, now: number): string {
  const t = Date.parse(iso);
  return t > now && t - now < 60_000 ? "in under a minute" : formatPublished(iso, now);
}

function AlertsContent() {
  const qc = useQueryClient();
  const tick = useNow();
  const watches = useQuery(watchesQuery);
  // Data newer than the last tick also advances the clock (e.g. right after "Check now").
  const now = Math.max(tick, watches.dataUpdatedAt);
  const status = useQuery(alertsStatusQuery);
  const [unreadOnly, setUnreadOnly] = useState(false);
  const checking = !!watches.data?.some((w) => isChecking(w));
  const items = useInfiniteQuery({
    ...alertItemsQuery(unreadOnly),
    // Follow the watch list: a run that just finished may have filed items.
    refetchInterval: checking ? 2_000 : false,
  });
  const unread = items.data?.pages[0]?.unread ?? 0;
  // The watch list and the inbox load independently, so a check can finish
  // between them. When they disagree (unread count, or newest item: a full
  // watch can add and prune one link at once), reload both once per
  // disagreement so the page never shows a finished check without its links.
  const fromWatches = watches.data
    ? `${watches.data.reduce((n, w) => n + w.unread, 0)}/${Math.max(0, ...watches.data.map((w) => w.latestItemId))}`
    : undefined;
  const fromInbox = `${unread}/${items.data?.pages[0]?.latestId ?? 0}`;
  const settled = !!items.data && !items.isFetching && !watches.isFetching;
  const resynced = useRef("");
  useEffect(() => {
    if (!settled || fromWatches === undefined) return;
    if (fromWatches === fromInbox) {
      resynced.current = ""; // in sync: the next disagreement reloads again
      return;
    }
    const key = `${fromWatches}:${fromInbox}`;
    if (resynced.current === key) return;
    resynced.current = key;
    void qc.invalidateQueries({ queryKey: [...ALERTS_KEY, "items"] });
    void qc.invalidateQueries({ queryKey: [...ALERTS_KEY, "watches"] });
    void qc.invalidateQueries({ queryKey: [...ALERTS_KEY, "summary"] });
  }, [settled, fromWatches, fromInbox, qc]);

  useEffect(() => {
    document.title = unread > 0 ? `Alerts (${unread}) – ze-search` : "Alerts – ze-search";
  }, [unread]);
  useEffect(() => {
    if (watches.data) setWatchingHint(watches.data.length > 0);
  }, [watches.data]);

  return (
    <div className="safe-area-x mx-auto max-w-[48rem] pt-4 pb-24 [--page-gutter:1rem] sm:[--page-gutter:1.5rem]">
      <header className="mb-6 flex items-center gap-3">
        <BackLink label="Back" />
        <h1 className="text-xl font-semibold tracking-tight">Alerts</h1>
      </header>
      {status.data && !status.data.available && (
        <p
          role="alert"
          className="mb-6 flex gap-2 rounded-xl border border-line bg-surface p-3 text-sm text-fg-soft"
        >
          <CircleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-danger" />
          {unavailableReason(status.data)}
        </p>
      )}
      <Inbox
        items={items.data?.pages.flatMap((p) => p.items)}
        more={items.hasNextPage}
        loadingMore={items.isFetchingNextPage}
        loadMore={() => void items.fetchNextPage()}
        unread={unread}
        loading={items.isPending}
        failed={items.isError}
        retry={() => void items.refetch()}
        unreadOnly={unreadOnly}
        setUnreadOnly={setUnreadOnly}
        hasWatches={!!watches.data?.length}
      />
      <Watches
        now={now}
        watches={watches.data}
        loading={watches.isPending}
        failed={watches.isError}
        retry={() => void watches.refetch()}
      />
      <section aria-labelledby="alerts-about" className="mt-10 space-y-2 text-sm text-muted">
        <h2 id="alerts-about" className="text-base font-semibold text-fg">
          About alerts
        </h2>
        <p>
          A watch exists only because you created it; the searches you run never become watches.
          Apart from watches, the server stores none of your searches (Search history, if you turn
          it on, stays in this browser).
        </p>
        <p>
          Each watch stores its search, the links it has already seen and the new links it found,
          encrypted with your profile. Deleting a watch deletes all of that. Alerts never leave
          ze-search: there is no email or push notification.
        </p>
      </section>
    </div>
  );
}

function Inbox({
  items,
  more,
  loadingMore,
  loadMore,
  unread,
  loading,
  failed,
  retry,
  unreadOnly,
  setUnreadOnly,
  hasWatches,
}: {
  items: AlertItem[] | undefined;
  more: boolean;
  loadingMore: boolean;
  loadMore: () => void;
  unread: number;
  loading: boolean;
  failed: boolean;
  retry: () => void;
  unreadOnly: boolean;
  setUnreadOnly: (v: boolean) => void;
  hasWatches: boolean;
}) {
  const qc = useQueryClient();
  const prefs = usePrefs();
  const read = useProfileMutation({
    mutationFn: ({ keepalive, ...input }: AlertReadInput & { keepalive?: boolean }) =>
      markAlertItemsRead(input, keepalive ?? false),
    onSuccess: () => invalidateAlerts(qc),
  });
  // Opening an item marks it read; keepalive survives a same-tab navigation.
  const opened = (it: AlertItem) => {
    if (!it.read) read.mutate({ ids: [it.id], keepalive: true });
  };
  return (
    <section aria-labelledby="inbox-h">
      <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
        <h2 id="inbox-h" className="text-base font-semibold">
          New links{" "}
          <span className="font-normal text-muted" data-testid="unread-count">
            {unread > 0 ? `(${unread} unread)` : ""}
          </span>
        </h2>
        <div className="flex flex-wrap items-center gap-2">
          <label className="inline-flex min-h-11 items-center gap-2 text-sm text-fg-soft sm:min-h-9">
            <input
              type="checkbox"
              checked={unreadOnly}
              onChange={(e) => setUnreadOnly(e.target.checked)}
              className="size-4 accent-(--color-control)"
            />
            Unread only
          </label>
          <button
            type="button"
            className={button}
            disabled={unread === 0 || read.isPending}
            onClick={() => read.mutate({ all: true })}
          >
            Mark all read
          </button>
        </div>
      </div>
      <div className="rounded-2xl border border-line bg-surface">
        {loading && (
          <p role="status" className="p-4 text-sm text-muted">
            Loading alerts…
          </p>
        )}
        {failed && (
          <p role="alert" className="p-4 text-sm text-danger">
            Couldn't load alerts.{" "}
            <button type="button" onClick={retry} className="min-h-11 text-link hover:underline">
              Try again
            </button>
          </p>
        )}
        {items && items.length === 0 && (
          <p className="p-4 text-sm text-muted">
            {!hasWatches
              ? "Nothing here yet. Search Web or News, then choose Watch on the results to get new links here."
              : unreadOnly
                ? "No unread links."
                : "No new links yet. The first check records what's there today; links found by later daily checks show up here."}
          </p>
        )}
        {!!items?.length && (
          <ul className="divide-y divide-line">
            {items.map((it) => (
              <li key={it.id} className="flex gap-3 p-4">
                <span
                  aria-hidden
                  className={`mt-2 size-2 shrink-0 rounded-full ${it.read ? "bg-transparent" : "bg-link"}`}
                />
                <div className="min-w-0 flex-1">
                  <OutLink
                    url={it.url}
                    newTab={prefs.openInNewTab}
                    onClick={() => opened(it)}
                    onAuxClick={(e) => {
                      if (e.button === 1) opened(it);
                    }}
                    className={`text-[1.02rem] break-words text-link hover:underline ${it.read ? "" : "font-medium"}`}
                  >
                    {!it.read && <span className="sr-only">Unread: </span>}
                    {it.title || it.displayUrl || it.url}
                  </OutLink>
                  <p className="mt-0.5 truncate text-xs text-muted">{it.displayUrl || it.host}</p>
                  <OpensIn url={it.url} className="mt-0.5 block text-xs" />
                  {it.snippet && (
                    <p className="mt-1 line-clamp-2 text-sm text-fg-soft">{it.snippet}</p>
                  )}
                  <p className="mt-1 text-xs text-muted">
                    From “{it.query}” · {verticalLabel(it.vertical)} · found{" "}
                    {formatPublished(it.foundAt)}
                  </p>
                </div>
                {!it.read && (
                  <button
                    type="button"
                    className={`${button} self-start`}
                    aria-label={`Mark “${it.title || it.url}” read`}
                    disabled={read.isPending}
                    onClick={() => read.mutate({ ids: [it.id] })}
                  >
                    Mark read
                  </button>
                )}
              </li>
            ))}
          </ul>
        )}
      </div>
      {more && (
        <button
          type="button"
          className={`${button} mt-3`}
          disabled={loadingMore}
          onClick={loadMore}
        >
          {loadingMore ? "Loading…" : "Show older links"}
        </button>
      )}
    </section>
  );
}

/** `runnable`: an approved provider is eligible again (null while unknown). */
function statusLine(
  w: Watch,
  unavailable: string | null,
  runnable: boolean | null,
  now: number,
): string {
  if (w.paused) return "Paused. Nothing is searched until you resume it.";
  if (isChecking(w)) return w.status === "pending" ? "Taking the first check…" : "Checking…";
  const last = w.lastCheckedAt ? `Checked ${formatPublished(w.lastCheckedAt, now)}` : "";
  const next = w.nextCheckAt ? `next check ${when(w.nextCheckAt, now)}` : "";
  const retry = w.nextCheckAt ? when(w.nextCheckAt, now) : "later";
  switch (w.status) {
    case "failed":
      return `${last ? `${last}: ` : ""}no provider answered. Trying again ${retry}. Links already seen are kept.`;
    case "partial":
      return `${last}: some sources didn't answer · ${next}`;
    case "unavailable":
      if (unavailable) return `Not running: ${unavailable}`;
      // The tab works again and an approved provider is back (or we don't
      // know yet): it just waits for its retry. Never advise deleting the
      // watch, and its links, without knowing.
      if (runnable !== false) return `Couldn't run at the last check · ${next}`;
      return "Not running: the providers you approved for this watch aren't available. Delete it and watch the search again to approve the current ones.";
    default:
      return [last, next].filter(Boolean).join(" · ");
  }
}

function Watches({
  now,
  watches,
  loading,
  failed,
  retry,
}: {
  now: number;
  watches: Watch[] | undefined;
  loading: boolean;
  failed: boolean;
  retry: () => void;
}) {
  const qc = useQueryClient();
  const status = useQuery(alertsStatusQuery);
  const [notice, setNotice] = useState("");
  const pause = useProfileMutation({
    mutationFn: ({ id, paused }: { id: number; paused: boolean }) => setWatchPaused(id, paused),
    onMutate: () => setNotice(""),
    onSuccess: (w) => {
      setNotice(w.paused ? `Paused “${w.query}”.` : `Resumed “${w.query}”.`);
      invalidateAlerts(qc);
    },
  });
  const check = useProfileMutation({
    mutationFn: (id: number) => checkWatchNow(id),
    onMutate: () => setNotice(""),
    onSuccess: (w) => {
      setNotice(`Checking “${w.query}”…`);
      invalidateAlerts(qc);
    },
  });
  const remove = useProfileMutation({
    mutationFn: ({ id }: { id: number; query: string }) => deleteWatch(id),
    onMutate: () => setNotice(""),
    onSuccess: (_d, { query }) => {
      setNotice(`Deleted “${query}” and its links.`);
      invalidateAlerts(qc);
    },
  });
  const busy = pause.isPending || check.isPending || remove.isPending;
  const error = [pause.error, check.error, remove.error].find(Boolean);

  return (
    <section aria-labelledby="watches-h" className="mt-10">
      <div className="mb-2 flex flex-wrap items-baseline justify-between gap-2">
        <h2 id="watches-h" className="text-base font-semibold">
          Watched searches
        </h2>
        <span role="status" className="text-sm text-muted">
          {notice}
        </span>
      </div>
      <div className="rounded-2xl border border-line bg-surface">
        {loading && (
          <p role="status" className="p-4 text-sm text-muted">
            Loading watches…
          </p>
        )}
        {failed && (
          <p role="alert" className="p-4 text-sm text-danger">
            Couldn't load watches.{" "}
            <button type="button" onClick={retry} className="min-h-11 text-link hover:underline">
              Try again
            </button>
          </p>
        )}
        {watches?.length === 0 && (
          <p className="flex items-start gap-2 p-4 text-sm text-muted">
            <Bell aria-hidden className="mt-0.5 size-4 shrink-0" />
            You're not watching any searches. Watches are checked once a day; create one from the
            Watch button on Web or News results.
          </p>
        )}
        {!!watches?.length && (
          <ul className="divide-y divide-line">
            {watches.map((w) => {
              const av = status.data ? alertVertical(status.data, w.vertical) : undefined;
              const reason = status.data ? unavailableReason(status.data, av) : null;
              // Unknown after a failed refresh too: cached eligibility may be stale.
              const runnable =
                av && !status.isError
                  ? av.providers.some((p) => w.providers.includes(p.type))
                  : null;
              const cooling = !!w.checkAvailableAt && Date.parse(w.checkAvailableAt) > now;
              return (
                <li key={w.id} className="flex flex-wrap items-start gap-3 p-4">
                  <div className="min-w-0 flex-1 basis-60">
                    <p className="flex flex-wrap items-center gap-2">
                      <Link
                        to="/search"
                        search={{ q: w.query, type: w.vertical === "news" ? "news" : undefined }}
                        className="font-medium break-words text-fg hover:underline"
                      >
                        {w.query}
                      </Link>
                      <span className="rounded-md border border-line px-1.5 text-xs text-muted">
                        {verticalLabel(w.vertical)} · daily
                      </span>
                      {w.unread > 0 && (
                        <span className="rounded-md bg-link/12 px-1.5 text-xs font-medium text-link">
                          {w.unread} new
                        </span>
                      )}
                    </p>
                    <p className="mt-1 text-sm text-muted" data-testid="watch-status">
                      {statusLine(w, reason, runnable, now)}
                    </p>
                  </div>
                  <div className="flex flex-wrap gap-2">
                    {!w.paused && (
                      <button
                        type="button"
                        className={button}
                        disabled={busy || cooling || isChecking(w)}
                        title={
                          cooling
                            ? `Checked recently; available ${when(w.checkAvailableAt ?? "", now)}`
                            : undefined
                        }
                        aria-label={`Check “${w.query}” now`}
                        onClick={() => check.mutate(w.id)}
                      >
                        <RefreshCw aria-hidden className="size-3.5" />
                        Check now
                      </button>
                    )}
                    <button
                      type="button"
                      className={button}
                      disabled={busy}
                      aria-label={`${w.paused ? "Resume" : "Pause"} “${w.query}”`}
                      onClick={() => pause.mutate({ id: w.id, paused: !w.paused })}
                    >
                      {w.paused ? (
                        <Play aria-hidden className="size-3.5" />
                      ) : (
                        <Pause aria-hidden className="size-3.5" />
                      )}
                      {w.paused ? "Resume" : "Pause"}
                    </button>
                    <button
                      type="button"
                      className={button}
                      disabled={busy}
                      aria-label={`Delete “${w.query}”`}
                      onClick={() => remove.mutate({ id: w.id, query: w.query })}
                    >
                      <Trash2 aria-hidden className="size-3.5" />
                      Delete
                    </button>
                  </div>
                </li>
              );
            })}
          </ul>
        )}
      </div>
      {error && (
        <p role="alert" className="mt-2 text-sm text-danger">
          {error instanceof ApiError ? error.message : "Couldn't update this watch."}
        </p>
      )}
    </section>
  );
}
