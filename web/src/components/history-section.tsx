import { History, Trash2, TriangleAlert } from "lucide-react";
import { useState } from "react";
import { useAuthSession } from "../lib/auth";
import { formatPublished } from "../lib/format";
import {
  HISTORY_RETENTION_DAYS,
  MAX_HISTORY_ENTRIES,
  clearSearchHistory,
  historyOwnerFromSession,
  removeSearchHistoryEntry,
  setSearchHistoryEnabled,
  useSearchHistory,
} from "../lib/history";
import { Switch } from "./controls";
import { Section } from "./settings-section";

/**
 * Per-device, per-profile local search history settings.
 * Lives outside server preferences so no history state or query ever leaves the browser.
 */
export function HistorySection({ keyMode }: { keyMode: boolean }) {
  const { session } = useAuthSession();
  const owner = historyOwnerFromSession(session);
  const history = useSearchHistory(owner);
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);

  const count = history.entries.length;
  const showStorageError =
    error ??
    (history.storageError
      ? "Browser storage is unavailable, so local search history can't be saved on this device."
      : null);

  function onToggle(next: boolean) {
    setError(null);
    setStatus(null);
    if (next) {
      // Explain retention and shared-device visibility before enabling.
      setConfirming(true);
      return;
    }
    setConfirming(false);
    const res = setSearchHistoryEnabled(owner, false);
    if (!res.ok) {
      setError(res.error ?? "Could not disable and clear local search history.");
      return;
    }
    setStatus("Turned off and cleared");
  }

  function confirmEnable() {
    const res = setSearchHistoryEnabled(owner, true);
    if (!res.ok) {
      setStatus(null);
      setError(res.error ?? "Could not enable local search history.");
      return;
    }
    setError(null);
    setConfirming(false);
    setStatus("Enabled on this device");
  }

  function onRemove(query: string) {
    const res = removeSearchHistoryEntry(owner, query);
    if (!res.ok) {
      setStatus(null);
      setError(res.error ?? "Could not remove this entry from browser storage.");
      return;
    }
    setError(null);
    setStatus("Entry removed");
  }

  function onClearAll() {
    const res = clearSearchHistory(owner);
    if (!res.ok) {
      setStatus(null);
      setError(res.error ?? "Could not clear local search history.");
      return;
    }
    setError(null);
    setStatus(res.turnedOff ? "History cleared and turned off" : "History cleared");
  }

  return (
    <Section
      id="history"
      title="Search history"
      description={
        keyMode
          ? "Saved on this device only, separate for each profile. Never sent to the server or synced."
          : "Saved on this device only. Never sent to the server or synced."
      }
      status={status ? <span className="text-ok">{status}</span> : null}
    >
      <div className="py-1">
        <Switch
          label="Save recent searches on this device"
          description={`Stores up to ${MAX_HISTORY_ENTRIES} submitted searches for ${HISTORY_RETENTION_DAYS} days in this browser so you can repeat them without sending unfinished queries to a provider.`}
          checked={history.enabled}
          onChange={onToggle}
        />
        {confirming && !history.enabled && (
          <div
            role="region"
            aria-label="Local search history notice"
            className="mb-3 space-y-3 rounded-xl border border-warn/40 bg-warn/8 p-3.5 text-sm"
          >
            <div className="flex items-start gap-2.5 text-fg-soft">
              <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-warn" />
              <div className="space-y-1.5">
                <p className="font-medium text-fg">Before turning on local search history</p>
                <ul className="list-disc space-y-1 pl-4 text-[0.82rem] leading-relaxed">
                  <li>
                    <strong>Retention:</strong> keeps up to {MAX_HISTORY_ENTRIES} submitted search
                    terms for {HISTORY_RETENTION_DAYS} days in this browser. Older entries expire
                    automatically.
                  </li>
                  <li>
                    <strong>Shared devices:</strong> anyone with access to this browser on this
                    device may see saved searches until you remove them
                    {keyMode ? ", turn this off, or sign out." : " or turn this off."}
                  </li>
                  <li>
                    <strong>Local only:</strong> never written to server preferences, analytics, URL
                    parameters, or logs. Bangs, reloads, pagination, filters, auth flows, and
                    credential-like terms are excluded.
                  </li>
                  {keyMode && (
                    <li>
                      <strong>Profile lifecycle:</strong> isolated to your profile ID and cleared
                      when you sign out, replace your account key, or delete your profile.
                    </li>
                  )}
                </ul>
              </div>
            </div>
            <div className="flex flex-wrap gap-2">
              <button
                type="button"
                onClick={confirmEnable}
                className="inline-flex h-9 items-center rounded-lg bg-action px-3.5 text-sm font-medium text-on-action hover:brightness-110 pointer-coarse:min-h-11"
              >
                Enable on this device
              </button>
              <button
                type="button"
                onClick={() => setConfirming(false)}
                className="h-9 rounded-lg px-3 text-sm font-medium text-muted hover:bg-raised hover:text-fg pointer-coarse:min-h-11"
              >
                Cancel
              </button>
            </div>
          </div>
        )}
        {showStorageError && (
          <p role="alert" className="pb-3 text-sm text-danger">
            {showStorageError}
          </p>
        )}
      </div>

      {history.enabled && (
        <div className="py-3">
          <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
            <span className="text-[0.82rem] text-muted tabular-nums">
              {count} of {MAX_HISTORY_ENTRIES} saved · expires after {HISTORY_RETENTION_DAYS} days
            </span>
            <button
              type="button"
              disabled={count === 0}
              onClick={onClearAll}
              className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-line px-2.5 text-xs font-medium text-fg-soft hover:border-line-strong hover:text-fg disabled:opacity-40 pointer-coarse:min-h-11 pointer-coarse:px-3"
            >
              <Trash2 aria-hidden className="size-3.5" />
              Clear all
            </button>
          </div>
          {count === 0 ? (
            <p className="py-2 text-sm text-muted">No saved searches yet.</p>
          ) : (
            <ul
              aria-label="Saved search history"
              className="max-h-72 divide-y divide-line overflow-y-auto overscroll-contain rounded-xl border border-line bg-bg"
            >
              {history.entries.map((entry) => (
                <li
                  key={`${entry.q}:${entry.at}`}
                  className="flex items-center justify-between gap-3 px-3 py-2"
                >
                  <div className="flex min-w-0 flex-1 items-center gap-2.5">
                    <History aria-hidden className="size-3.5 shrink-0 text-muted" />
                    <span className="min-w-0 truncate text-sm text-fg" title={entry.q}>
                      {entry.q}
                    </span>
                  </div>
                  <div className="flex shrink-0 items-center gap-2">
                    <span className="hidden text-xs text-muted tabular-nums sm:inline">
                      {formatPublished(new Date(entry.at).toISOString())}
                    </span>
                    <button
                      type="button"
                      aria-label={`Remove ${entry.q} from history`}
                      onClick={() => onRemove(entry.q)}
                      className="grid size-8 place-items-center rounded-lg text-muted hover:bg-raised hover:text-danger pointer-coarse:size-11"
                    >
                      <Trash2 aria-hidden className="size-4" />
                    </button>
                  </div>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </Section>
  );
}
