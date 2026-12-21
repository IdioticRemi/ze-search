import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { BellPlus, X } from "lucide-react";
import { useEffect, useId, useRef, useState, type RefObject } from "react";
import type { Watch } from "../gen/api";
import { ApiError, createWatch } from "../lib/api";
import {
  alertsStatusQuery,
  alertVertical,
  EXCLUDED_REASON,
  invalidateAlerts,
  setWatchingHint,
  unavailableReason,
  verticalLabel,
} from "../lib/alerts";
import { useProfileMutation } from "../lib/auth";
import { hasBang } from "../lib/format";

/** "Watch" on Web/News results: opens the explicit opt-in dialog. Nothing is
 * requested until it is pressed. */
export function WatchButton({ query, vertical }: { query: string; vertical: "web" | "news" }) {
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  return (
    <>
      <button
        ref={trigger}
        type="button"
        onClick={() => setOpen(true)}
        aria-haspopup="dialog"
        className="inline-flex min-h-9 items-center gap-1.5 rounded-lg border border-line bg-surface px-2.5 text-sm text-fg-soft hover:border-line-strong hover:bg-hover hover:text-fg pointer-coarse:min-h-11"
      >
        <BellPlus aria-hidden className="size-3.5" />
        Watch
      </button>
      {open && (
        <WatchDialog
          query={query}
          vertical={vertical}
          returnFocus={trigger}
          onClose={() => setOpen(false)}
        />
      )}
    </>
  );
}

export function WatchDialog({
  query,
  vertical,
  returnFocus,
  onClose,
}: {
  query: string;
  vertical: "web" | "news";
  returnFocus: RefObject<HTMLElement | null>;
  onClose: () => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const id = useId();
  const qc = useQueryClient();
  const status = useQuery(alertsStatusQuery);
  const normalized = query.trim().split(/\s+/).join(" ");
  const [created, setCreated] = useState<Watch | null>(null);
  const create = useProfileMutation({
    // The confirmation covers exactly the providers shown; the server refuses
    // it if that list changed in the meantime.
    mutationFn: (providers: string[]) =>
      createWatch({ query: normalized, vertical, confirm: true, providers }),
    onSuccess: (w) => {
      setCreated(w);
      setWatchingHint(true);
      invalidateAlerts(qc);
    },
    onError: (err) => {
      if (err instanceof ApiError && err.code === "providers_changed") {
        void qc.invalidateQueries({ queryKey: alertsStatusQuery.queryKey });
      }
    },
  });

  useEffect(() => {
    const d = ref.current;
    const trigger = returnFocus.current;
    if (!d) return;
    if (!d.open) d.showModal();
    return () => {
      if (d.open) d.close();
      trigger?.focus();
    };
  }, [returnFocus]);

  const av = alertVertical(status.data, vertical);
  const blocked = status.data ? unavailableReason(status.data, av) : null;
  const bang = hasBang(normalized);
  const errCode = create.error instanceof ApiError ? create.error.code : "";
  const providers = av?.providers ?? [];
  const excluded = av?.excluded ?? [];

  return (
    <dialog
      ref={ref}
      aria-labelledby={`${id}-title`}
      aria-describedby={`${id}-desc`}
      onClose={onClose}
      onCancel={(e) => {
        e.preventDefault();
        onClose();
      }}
      onClick={(e) => {
        if (e.target === ref.current) onClose();
      }}
      className="m-auto max-h-[calc(100dvh-2rem)] w-[min(32rem,calc(100vw-2rem))] max-w-none overflow-y-auto rounded-2xl border border-line bg-surface p-0 text-fg shadow-(--ze-shadow-lg) backdrop:bg-bg/80"
    >
      <div className="space-y-4 p-5 pt-4">
        <div className="flex items-center justify-between gap-2">
          <h2 id={`${id}-title`} className="text-base font-semibold">
            {created ? "Watching this search" : "Watch this search?"}
          </h2>
          <button
            type="button"
            onClick={onClose}
            aria-label="Close"
            className="-mr-2 grid size-11 shrink-0 place-items-center rounded-lg text-muted hover:bg-hover hover:text-fg"
          >
            <X aria-hidden className="size-5" />
          </button>
        </div>

        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 rounded-xl border border-line bg-bg p-3 text-sm">
          <dt className="text-muted">Search</dt>
          <dd className="font-mono break-words text-fg" data-testid="watch-query">
            {normalized}
          </dd>
          <dt className="text-muted">Tab</dt>
          <dd>{verticalLabel(vertical)}</dd>
          <dt className="text-muted">How often</dt>
          <dd>Once a day</dd>
          <dt className="text-muted">Delivered to</dt>
          <dd>Your Alerts inbox in ze-search (no email or notifications)</dd>
        </dl>

        {created ? (
          <div id={`${id}-desc`} className="space-y-3 text-sm">
            <p role="status">
              Saved. The first check records the links that are there today, so only links found
              after that show up as new.
            </p>
            <div className="flex flex-wrap gap-2">
              <Link
                to="/alerts"
                className="inline-flex min-h-11 items-center rounded-lg bg-action px-4 font-medium text-on-action"
              >
                Open Alerts
              </Link>
              <button
                type="button"
                onClick={onClose}
                className="min-h-11 rounded-lg border border-line px-3 text-fg-soft hover:border-line-strong"
              >
                Done
              </button>
            </div>
          </div>
        ) : (
          <>
            <div id={`${id}-desc`} className="space-y-3 text-sm text-fg-soft">
              <p>
                Once a day ze-search runs this exact search in the background and adds links it
                hasn't seen before to Alerts. The first check only records a baseline.
              </p>
              {status.isPending && (
                <p role="status" className="text-muted">
                  Checking which providers watches can use…
                </p>
              )}
              {status.isError && (
                <p role="alert" className="text-danger">
                  Couldn't load alert settings.{" "}
                  <button
                    type="button"
                    onClick={() => void status.refetch()}
                    className="min-h-11 text-link hover:underline"
                  >
                    Try again
                  </button>
                </p>
              )}
              {status.data && !blocked && (
                <>
                  <div>
                    <p className="font-medium text-fg">Sent to</p>
                    <ul className="mt-1 list-disc space-y-1 pl-5">
                      {providers.map((p) => (
                        <li key={p.type}>
                          {p.name}
                          {p.privacyNote && <span className="text-muted"> — {p.privacyNote}</span>}
                        </li>
                      ))}
                    </ul>
                    {excluded.length > 0 && (
                      <p className="mt-1 text-muted">
                        Never used for watches:{" "}
                        {excluded
                          .map(
                            (p) => `${p.name} (${EXCLUDED_REASON[p.reason ?? ""] ?? "excluded"})`,
                          )
                          .join(", ")}
                        .
                      </p>
                    )}
                  </div>
                  <p>
                    <span className="font-medium text-fg">Cost:</span> no paid providers are used,
                    so watches add no API charges. Each watch makes about one search a day per
                    provider (about 30 a month).
                  </p>
                  <p>
                    <span className="font-medium text-fg">Privacy:</span> this search is stored
                    encrypted with your profile until you delete the watch, along with the links it
                    finds. The server stores no other searches you run (Search history, if you turn
                    it on, stays in this browser). Your language, safe search and site rules apply;
                    lenses, time range and omitted sites don't.
                  </p>
                </>
              )}
              {blocked && (
                <p role="alert" className="text-danger">
                  {blocked}
                </p>
              )}
              {bang && (
                <p role="alert" className="text-danger">
                  Bang searches can't be watched.
                </p>
              )}
              {create.isError && (
                <p role="alert" className="text-danger">
                  {errCode === "duplicate_watch" ? (
                    <>
                      You're already watching this search.{" "}
                      <Link to="/alerts" className="text-link hover:underline">
                        Open Alerts
                      </Link>
                    </>
                  ) : create.error instanceof ApiError ? (
                    create.error.message
                  ) : (
                    "Couldn't create this watch."
                  )}
                </p>
              )}
            </div>
            <div className="flex flex-wrap gap-2">
              <button
                type="button"
                disabled={!status.data || !!blocked || bang || create.isPending}
                onClick={() => create.mutate(providers.map((p) => p.type))}
                className="inline-flex min-h-11 items-center gap-2 rounded-lg bg-action px-4 text-sm font-medium text-on-action disabled:opacity-50"
              >
                <BellPlus aria-hidden className="size-4" />
                {create.isPending ? "Saving…" : "Watch daily"}
              </button>
              <button
                type="button"
                onClick={onClose}
                className="min-h-11 rounded-lg border border-line px-3 text-sm text-fg-soft hover:border-line-strong"
              >
                Cancel
              </button>
            </div>
          </>
        )}
      </div>
    </dialog>
  );
}
