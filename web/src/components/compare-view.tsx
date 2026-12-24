import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  AlertTriangle,
  ArrowLeft,
  ChevronDown,
  ChevronUp,
  Columns2,
  Loader2,
  RotateCw,
} from "lucide-react";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import {
  CompareOverlapShared,
  CompareOverlapUnique,
  CompareSourceEmpty,
  CompareSourceError,
  CompareSourceOK,
  CompareSourceRateLimited,
  type CompareResponse,
  type CompareResult,
  type CompareSource,
  type CompareSourceResult,
  type TimeRange,
} from "../gen/api";
import { ApiError, runCompare } from "../lib/api";
import {
  compareSourcesQuery,
  defaultSelectedSourceIds,
  mergeCompareSourceUpdate,
  selectionCostSummary,
} from "../lib/compare";
import { formatPublished, highlight } from "../lib/format";
import { languageLabel, type SearchLanguage } from "../lib/languages";
import { splitOmitParam } from "../lib/omit";
import { isRankEffect, RANK_LABELS } from "../lib/site-rules";
import { providerLabel } from "../lib/sources";
import { Favicon } from "./favicon";
import { OpensIn, OutLink } from "./out-link";

type OverlapFilter = "all" | "shared" | "unique";

const TIME_LABELS: Record<string, string> = {
  day: "Past day",
  week: "Past week",
  month: "Past month",
  year: "Past year",
};

export function CompareView({
  q,
  time,
  lang,
  lens,
  lensName,
  omit,
  favicons,
  newTab,
}: {
  q: string;
  time?: string;
  lang?: SearchLanguage;
  lens?: string;
  lensName?: string;
  omit?: string;
  favicons: boolean;
  newTab: boolean;
}) {
  const qc = useQueryClient();
  const sourcesQ = useQuery(compareSourcesQuery);
  const sources = useMemo(() => sourcesQ.data?.sources ?? [], [sourcesQ.data]);
  const omittedHosts = useMemo(() => splitOmitParam(omit), [omit]);

  const contextKey = JSON.stringify([q, time ?? "", lang ?? "", lens ?? "", omit ?? ""]);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());
  const [userOptedInIds, setUserOptedInIds] = useState<Set<string>>(() => new Set());
  const [selectionSeededFor, setSelectionSeededFor] = useState<string>("");
  const [selectorOpen, setSelectorOpen] = useState(true);
  const [result, setResult] = useState<{ key: string; data: CompareResponse } | null>(null);
  const [running, setRunning] = useState(false);
  const [retryingId, setRetryingId] = useState<string | null>(null);
  const [runError, setRunError] = useState<string>("");
  const [overlapFilter, setOverlapFilter] = useState<OverlapFilter>("all");
  const [activeTabId, setActiveTabId] = useState<string>("");
  const [hoveredKey, setHoveredKey] = useState<string | null>(null);
  const runAbortRef = useRef<AbortController | null>(null);
  const retryAbortRef = useRef<AbortController | null>(null);
  const selectorPanelId = useId();

  // Seed default selection once sources load (primary unmetered only).
  // When metadata changes (e.g. primary → fallback, or server restart changing
  // opaque source IDs), drop any source that now requires opt-in unless the user
  // explicitly checked it as non-default, and re-seed defaults if none remain.
  const sourceSig = sources.map((s) => `${s.id}:${s.defaultSelected ? 1 : 0}`).join(",");
  if (sources.length > 0 && selectionSeededFor !== sourceSig) {
    setSelectionSeededFor(sourceSig);
    if (selectedIds.size === 0) {
      setSelectedIds(new Set(defaultSelectedSourceIds(sources)));
      setUserOptedInIds(new Set());
    } else {
      const byId = new Map(sources.map((s) => [s.id, s]));
      const next = new Set(
        [...selectedIds].filter((id) => {
          const src = byId.get(id);
          return !!src && (src.defaultSelected || userOptedInIds.has(id));
        }),
      );
      const nextOptIn = new Set(
        [...userOptedInIds].filter((id) => {
          const src = byId.get(id);
          return !!src && !src.defaultSelected && next.has(id);
        }),
      );
      const allIdsStale = ![...selectedIds].some((id) => byId.has(id));
      if (allIdsStale) {
        setSelectedIds(new Set(defaultSelectedSourceIds(sources)));
        setUserOptedInIds(new Set());
      } else {
        setSelectedIds(next);
        setUserOptedInIds(nextOptIn);
      }
    }
  }

  useEffect(() => {
    return () => {
      runAbortRef.current?.abort();
      retryAbortRef.current?.abort();
    };
  }, []);

  const currentResult = result?.key === contextKey ? result.data : null;
  const effectiveSelectorOpen = selectorOpen || !currentResult;

  const toggleSource = (id: string) => {
    const src = sources.find((s) => s.id === id);
    const willCheck = !selectedIds.has(id);
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (willCheck) next.add(id);
      else next.delete(id);
      return next;
    });
    if (src && !src.defaultSelected) {
      setUserOptedInIds((prev) => {
        const next = new Set(prev);
        if (willCheck) next.add(id);
        else next.delete(id);
        return next;
      });
    }
  };

  const cost = useMemo(() => selectionCostSummary(sources, selectedIds), [sources, selectedIds]);
  const selectedCount = [...selectedIds].filter((id) => sources.some((s) => s.id === id)).length;

  const executeCompare = async () => {
    const chosen = sources.filter((s) => selectedIds.has(s.id));
    const ids = chosen.map((s) => s.id);
    const optInSourceIds = chosen.filter((s) => !s.defaultSelected).map((s) => s.id);
    if (ids.length < 2) return;
    if (retryAbortRef.current) {
      retryAbortRef.current.abort();
      retryAbortRef.current = null;
      setRetryingId(null);
    }
    runAbortRef.current?.abort();
    const ctrl = new AbortController();
    runAbortRef.current = ctrl;
    setRunning(true);
    setRunError("");
    try {
      const data = await runCompare(
        {
          q,
          time: (time ?? "") as TimeRange,
          lang: lang ?? "",
          lens: lens ?? "",
          omit: omit ?? "",
          sourceIds: ids,
          ...(optInSourceIds.length > 0 ? { optInSourceIds } : {}),
        },
        ctrl.signal,
      );
      if (ctrl.signal.aborted) return;
      setResult({ key: contextKey, data });
      setSelectorOpen(false);
      setOverlapFilter("all");
      setHoveredKey(null);
      if (data.sources.length > 0) setActiveTabId(data.sources[0].sourceId);
      // Cooldown state may have updated after running; refresh source metadata lazily later.
      void qc.invalidateQueries({ queryKey: compareSourcesQuery.queryKey });
    } catch (err) {
      if (ctrl.signal.aborted || (err instanceof DOMException && err.name === "AbortError")) return;
      if (
        err instanceof ApiError &&
        (err.code === "invalid_source" || err.code === "source_changed")
      ) {
        void sourcesQ.refetch();
        setSelectorOpen(true);
      }
      setRunError(err instanceof ApiError ? err.message : "Could not run comparison. Try again.");
    } finally {
      if (runAbortRef.current === ctrl) {
        runAbortRef.current = null;
        setRunning(false);
      }
    }
  };

  const retrySingleSource = async (sourceId: string) => {
    if (!currentResult || retryingId === sourceId) return;
    const prevCol = currentResult.sources.find((s) => s.sourceId === sourceId);
    // Only assert opt-in based on what the displayed column already represented;
    // never auto-synthesize opt-in from refreshed metadata if a primary source
    // flipped to fallback or metered after the run.
    const needsOptIn = prevCol ? prevCol.useMode === "fallback" || prevCol.metered : false;
    if (runAbortRef.current) {
      runAbortRef.current.abort();
      runAbortRef.current = null;
      setRunning(false);
    }
    retryAbortRef.current?.abort();
    const ctrl = new AbortController();
    retryAbortRef.current = ctrl;
    setRetryingId(sourceId);
    setRunError("");
    try {
      const data = await runCompare(
        {
          q,
          time: (time ?? "") as TimeRange,
          lang: lang ?? "",
          lens: lens ?? "",
          omit: omit ?? "",
          sourceIds: [sourceId],
          ...(needsOptIn ? { optInSourceIds: [sourceId] } : {}),
        },
        ctrl.signal,
      );
      if (ctrl.signal.aborted) return;
      const updated = data.sources[0];
      if (!updated) return;
      setResult((prev) => {
        if (!prev || prev.key !== contextKey) return prev;
        return {
          key: contextKey,
          data: mergeCompareSourceUpdate(prev.data, updated, data.tookMs),
        };
      });
      void qc.invalidateQueries({ queryKey: compareSourcesQuery.queryKey });
    } catch (err) {
      if (ctrl.signal.aborted || (err instanceof DOMException && err.name === "AbortError")) return;
      if (
        err instanceof ApiError &&
        (err.code === "invalid_source" || err.code === "source_changed")
      ) {
        void sourcesQ.refetch();
        setSelectorOpen(true);
      }
      setRunError(err instanceof ApiError ? err.message : "Could not retry this source.");
    } finally {
      if (retryAbortRef.current === ctrl) {
        retryAbortRef.current = null;
        setRetryingId(null);
      }
    }
  };

  const exitLink = (
    <Link
      to="/search"
      search={{ q, time, lens, lang, omit }}
      className="inline-flex h-9 shrink-0 items-center gap-1.5 rounded-lg border border-line bg-surface px-3 text-sm font-medium text-fg-soft hover:border-line-strong hover:text-fg pointer-coarse:min-h-11"
    >
      <ArrowLeft aria-hidden className="size-4" />
      Back to results
    </Link>
  );

  const filterChips = [
    time && TIME_LABELS[time] ? TIME_LABELS[time] : null,
    lang ? languageLabel(lang) : null,
    lens ? `Lens: ${lensName ?? "Selected"}` : null,
    ...omittedHosts.map((h) => `Excluding ${h}`),
  ].filter(Boolean) as string[];

  const labelById = useMemo(() => {
    const m = new Map<string, string>();
    for (const s of sources) m.set(s.id, s.label);
    if (currentResult) {
      for (const s of currentResult.sources) m.set(s.sourceId, s.label);
    }
    return m;
  }, [sources, currentResult]);

  if (sourcesQ.isPending) {
    return (
      <section aria-label="Compare Web sources" className="space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-3">{exitLink}</div>
        <div className="rounded-xl border border-line bg-surface p-5 text-sm text-muted">
          Loading available Web sources…
        </div>
      </section>
    );
  }

  if (sourcesQ.isError && !currentResult) {
    return (
      <section aria-label="Compare Web sources" className="space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-3">{exitLink}</div>
        <div role="alert" className="rounded-xl border border-line bg-surface p-5">
          <p className="font-medium text-fg">Couldn't load available sources</p>
          <p className="mt-1 text-sm text-muted">
            {sourcesQ.error instanceof ApiError
              ? sourcesQ.error.message
              : "Check your connection and try again."}
          </p>
          <button
            type="button"
            onClick={() => void sourcesQ.refetch()}
            className="mt-4 inline-flex h-9 items-center gap-2 rounded-lg border border-line-strong px-3 text-sm font-medium text-fg hover:bg-raised pointer-coarse:min-h-11"
          >
            <RotateCw aria-hidden className="size-4" /> Try again
          </button>
        </div>
      </section>
    );
  }

  if (sources.length < 2 && !currentResult) {
    return (
      <section aria-label="Compare Web sources" className="space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-3">{exitLink}</div>
        <div className="max-w-[44rem] rounded-xl border border-line bg-surface p-6">
          <div className="flex items-center gap-2 text-fg">
            <Columns2 aria-hidden className="size-4 text-muted" />
            <h2 className="text-base font-semibold">Compare sources</h2>
          </div>
          <p className="mt-2 text-sm leading-relaxed text-fg-soft">
            At least two enabled Web sources are needed to compare rankings side by side. Configure
            another Web provider in settings to unlock comparison.
          </p>
        </div>
      </section>
    );
  }

  const activeMobileSource =
    currentResult?.sources.find((s) => s.sourceId === activeTabId) ?? currentResult?.sources[0];

  const gridCols =
    currentResult && currentResult.sources.length >= 3
      ? "lg:grid-cols-2 xl:grid-cols-3"
      : "lg:grid-cols-2";

  const hasAttribution =
    currentResult?.sources.some((s) =>
      s.results.some((r) =>
        r.result.sources.some((src) => src.provider === "brave" || src.provider === "marginalia"),
      ),
    ) ?? false;

  const attributionNames = currentResult
    ? [
        currentResult.sources.some((s) =>
          s.results.some((r) => r.result.sources.some((src) => src.provider === "brave")),
        ) && "Brave Search",
        currentResult.sources.some((s) =>
          s.results.some((r) => r.result.sources.some((src) => src.provider === "marginalia")),
        ) && "Marginalia",
      ].filter(Boolean)
    : [];

  return (
    <section aria-label="Compare Web sources" className="space-y-4">
      {/* Top action bar */}
      <div className="flex flex-wrap items-center justify-between gap-2 sm:justify-start sm:gap-3">
        {exitLink}
        {currentResult && (
          <button
            type="button"
            aria-expanded={effectiveSelectorOpen}
            aria-controls={selectorPanelId}
            onClick={() => setSelectorOpen((v) => !v)}
            className="inline-flex h-9 items-center gap-1.5 rounded-lg border border-line bg-surface px-3 text-sm text-fg-soft hover:border-line-strong hover:text-fg sm:order-last sm:ml-auto pointer-coarse:min-h-11"
          >
            <span>Sources ({selectedCount})</span>
            {effectiveSelectorOpen ? (
              <ChevronUp aria-hidden className="size-4" />
            ) : (
              <ChevronDown aria-hidden className="size-4" />
            )}
          </button>
        )}
        <div className="flex min-w-0 basis-full items-center gap-2 sm:basis-auto">
          <Columns2 aria-hidden className="size-4 shrink-0 text-accent" />
          <h2 className="text-sm font-semibold text-fg sm:text-base">Compare sources</h2>
          <span className="text-xs text-muted">First-page Web results</span>
        </div>
        {filterChips.length > 0 && (
          <div className="flex flex-wrap items-center gap-1.5" aria-label="Active filters">
            {filterChips.map((chip) => (
              <span
                key={chip}
                className="inline-flex items-center rounded-md border border-line bg-raised px-2 py-0.5 text-xs text-fg-soft"
              >
                {chip}
              </span>
            ))}
          </div>
        )}
      </div>

      {/* Explicit source selection panel before spending calls */}
      {effectiveSelectorOpen && (
        <div id={selectorPanelId} className="rounded-xl border border-line bg-surface p-4 sm:p-5">
          <div className="flex flex-col gap-1 sm:flex-row sm:items-baseline sm:justify-between">
            <p className="text-sm font-medium text-fg">Choose Web sources to query</p>
            <p className="text-xs text-muted">
              No automatic AI, article reader, or background calls.
            </p>
          </div>
          <ul className="mt-3 grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
            {sources.map((s) => (
              <SourceOptionRow
                key={s.id}
                source={s}
                checked={selectedIds.has(s.id)}
                onToggle={() => toggleSource(s.id)}
              />
            ))}
          </ul>

          {(cost.fallback.length > 0 || cost.metered.length > 0) && (
            <p
              role="status"
              className="mt-3 flex items-start gap-2 rounded-lg border border-warn/40 bg-warn/10 px-3 py-2 text-xs text-fg"
            >
              <AlertTriangle aria-hidden className="mt-0.5 size-3.5 shrink-0 text-warn" />
              <span>
                {[
                  cost.metered.length > 0 &&
                    `Includes ${cost.metered.length} metered ${cost.metered.length === 1 ? "source" : "sources"} (${cost.metered.map((s) => s.label).join(", ")}).`,
                  cost.fallback.length > 0 &&
                    `Includes ${cost.fallback.length} fallback ${cost.fallback.length === 1 ? "source" : "sources"} (${cost.fallback.map((s) => s.label).join(", ")}).`,
                ]
                  .filter(Boolean)
                  .join(" ")}{" "}
                Each run sends 1 request per selected source (unless cached).
              </span>
            </p>
          )}

          {runError && (
            <p role="alert" className="mt-3 text-sm text-danger">
              {runError}
            </p>
          )}

          <div className="mt-4 flex flex-wrap items-center gap-3">
            <button
              type="button"
              disabled={selectedCount < 2 || running}
              onClick={() => void executeCompare()}
              className="inline-flex h-10 items-center gap-2 rounded-xl bg-action px-4 text-sm font-medium text-on-action hover:opacity-90 disabled:opacity-50 pointer-coarse:min-h-11"
            >
              {running ? (
                <>
                  <Loader2 aria-hidden className="size-4 animate-spin" />
                  Comparing…
                </>
              ) : currentResult ? (
                "Re-run comparison"
              ) : (
                "Run comparison"
              )}
            </button>
            <span className="text-xs text-muted">
              {selectedCount < 2
                ? "Select at least 2 sources to compare."
                : `${selectedCount} sources selected for “${q}”.`}
            </span>
          </div>
        </div>
      )}

      {!effectiveSelectorOpen && runError && (
        <p
          role="alert"
          className="rounded-xl border border-danger/40 bg-surface px-4 py-3 text-sm text-danger"
        >
          {runError}
        </p>
      )}

      {/* Results area */}
      {currentResult && (
        <div className="space-y-4">
          {/* Compact overlap summary + client-side filter */}
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-line bg-surface px-4 py-3">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-fg">
              <span className="font-medium tabular-nums">
                {currentResult.summary.totalUniqueUrls}{" "}
                {currentResult.summary.totalUniqueUrls === 1 ? "unique URL" : "unique URLs"}
              </span>
              <span aria-hidden className="text-line-strong">
                ·
              </span>
              <span className="text-fg-soft tabular-nums">
                {currentResult.summary.sharedUrls} shared
                {currentResult.sources.length >= 3 && currentResult.summary.allSourcesShared > 0
                  ? ` (${currentResult.summary.allSourcesShared} in all)`
                  : ""}
              </span>
              {currentResult.summary.failed > 0 && (
                <>
                  <span aria-hidden className="text-line-strong">
                    ·
                  </span>
                  <span className="text-danger tabular-nums">
                    {currentResult.summary.failed} failed
                  </span>
                </>
              )}
              {currentResult.summary.empty > 0 && (
                <>
                  <span aria-hidden className="text-line-strong">
                    ·
                  </span>
                  <span className="text-muted tabular-nums">
                    {currentResult.summary.empty} empty
                  </span>
                </>
              )}
              <span className="text-xs text-muted tabular-nums">
                {currentResult.tookMs > 0
                  ? `${(currentResult.tookMs / 1000).toFixed(2)} s`
                  : "cached"}
              </span>
            </div>

            <div
              role="group"
              aria-label="Filter compared results"
              className="flex items-center gap-1 rounded-lg border border-line bg-raised p-0.5"
            >
              {(
                [
                  { id: "all", label: "All" },
                  { id: "shared", label: "Shared" },
                  { id: "unique", label: "Unique" },
                ] as const
              ).map((opt) => (
                <button
                  key={opt.id}
                  type="button"
                  aria-pressed={overlapFilter === opt.id}
                  onClick={() => setOverlapFilter(opt.id)}
                  className={`rounded-md px-2.5 py-1 text-xs font-medium pointer-coarse:min-h-9 ${
                    overlapFilter === opt.id
                      ? "bg-surface text-fg shadow-[var(--ze-shadow-sm)]"
                      : "text-fg-soft hover:text-fg"
                  }`}
                >
                  {opt.label}
                </button>
              ))}
            </div>
          </div>

          {/* Mobile provider switcher (preserves every column's state in memory) */}
          <div className="lg:hidden">
            <div
              role="tablist"
              aria-label="Compared sources"
              className="mb-3 flex items-center gap-1.5 overflow-x-auto pb-1 [scrollbar-width:none]"
            >
              {currentResult.sources.map((sr) => {
                const selected = sr.sourceId === activeMobileSource?.sourceId;
                const dot =
                  sr.state === CompareSourceOK
                    ? "bg-ok"
                    : sr.state === CompareSourceEmpty
                      ? "bg-line-strong"
                      : "bg-danger";
                const countLabel =
                  sr.state === CompareSourceError
                    ? "error"
                    : sr.state === CompareSourceRateLimited
                      ? "rate limited"
                      : String(sr.results.length);
                return (
                  <button
                    key={sr.sourceId}
                    type="button"
                    role="tab"
                    id={`compare-tab-${sr.sourceId}`}
                    aria-selected={selected}
                    aria-controls={`compare-panel-${sr.sourceId}`}
                    onClick={() => {
                      setActiveTabId(sr.sourceId);
                      setHoveredKey(null);
                    }}
                    className={`inline-flex h-10 shrink-0 items-center gap-2 rounded-lg border px-3 text-sm whitespace-nowrap pointer-coarse:min-h-11 ${
                      selected
                        ? "border-line-strong bg-surface font-medium text-fg"
                        : "border-line bg-raised text-fg-soft hover:text-fg"
                    }`}
                  >
                    <span aria-hidden className={`size-2 rounded-full ${dot}`} />
                    <span>{sr.label}</span>
                    <span className="text-xs text-muted tabular-nums">({countLabel})</span>
                  </button>
                );
              })}
            </div>
            {activeMobileSource && (
              <div
                role="tabpanel"
                id={`compare-panel-${activeMobileSource.sourceId}`}
                aria-labelledby={`compare-tab-${activeMobileSource.sourceId}`}
              >
                <CompareColumn
                  source={activeMobileSource}
                  query={q}
                  totalSources={currentResult.sources.length}
                  labelById={labelById}
                  overlapFilter={overlapFilter}
                  favicons={favicons}
                  newTab={newTab}
                  hoveredKey={hoveredKey}
                  onHoverKey={setHoveredKey}
                  retrying={retryingId === activeMobileSource.sourceId}
                  onRetry={() => void retrySingleSource(activeMobileSource.sourceId)}
                />
              </div>
            )}
          </div>

          {/* Desktop side-by-side columns */}
          <div className={`hidden items-start gap-4 lg:grid ${gridCols}`}>
            {currentResult.sources.map((sr) => (
              <CompareColumn
                key={sr.sourceId}
                source={sr}
                query={q}
                totalSources={currentResult.sources.length}
                labelById={labelById}
                overlapFilter={overlapFilter}
                favicons={favicons}
                newTab={newTab}
                hoveredKey={hoveredKey}
                onHoverKey={setHoveredKey}
                retrying={retryingId === sr.sourceId}
                onRetry={() => void retrySingleSource(sr.sourceId)}
              />
            ))}
          </div>

          {hasAttribution && attributionNames.length > 0 && (
            <p className="text-xs text-muted">Results include {attributionNames.join(" and ")}.</p>
          )}
        </div>
      )}
    </section>
  );
}

function SourceOptionRow({
  source,
  checked,
  onToggle,
}: {
  source: CompareSource;
  checked: boolean;
  onToggle: () => void;
}) {
  return (
    <li>
      <label
        className={`flex min-h-11 cursor-pointer items-start gap-2.5 rounded-lg border px-3 py-2.5 transition-colors ${
          checked
            ? "border-line-strong bg-raised"
            : "border-line bg-surface hover:border-line-strong hover:bg-hover"
        }`}
      >
        <input
          type="checkbox"
          checked={checked}
          onChange={onToggle}
          className="mt-0.5 size-4 shrink-0 accent-control"
        />
        <span className="min-w-0 flex-1 space-y-1">
          <span className="block truncate text-sm font-medium text-fg">{source.label}</span>
          <span className="flex flex-wrap items-center gap-1.5 text-[0.75rem] text-muted">
            <span>{source.useMode === "fallback" ? "Fallback" : "Primary"}</span>
            {source.metered && (
              <span className="rounded border border-warn/40 bg-warn/10 px-1.5 py-0 text-fg">
                Metered
              </span>
            )}
            {!source.cacheable && (
              <span className="rounded border border-line px-1.5 py-0 text-muted">No cache</span>
            )}
            {source.cooldownSec && source.cooldownSec > 0 ? (
              <span className="text-danger tabular-nums">Rate limited · {source.cooldownSec}s</span>
            ) : null}
          </span>
        </span>
      </label>
    </li>
  );
}

function CompareColumn({
  source,
  query,
  totalSources,
  labelById,
  overlapFilter,
  favicons,
  newTab,
  hoveredKey,
  onHoverKey,
  retrying,
  onRetry,
}: {
  source: CompareSourceResult;
  query: string;
  totalSources: number;
  labelById: Map<string, string>;
  overlapFilter: OverlapFilter;
  favicons: boolean;
  newTab: boolean;
  hoveredKey: string | null;
  onHoverKey: (key: string | null) => void;
  retrying: boolean;
  onRetry: () => void;
}) {
  const visibleRows = useMemo(() => {
    if (overlapFilter === "all") return source.results;
    if (overlapFilter === "shared") {
      return source.results.filter((r) => r.overlap === CompareOverlapShared);
    }
    return source.results.filter((r) => r.overlap === CompareOverlapUnique);
  }, [source.results, overlapFilter]);

  const filteredOutCount = (source.hidden ?? 0) + (source.omitted ?? 0);

  return (
    <section
      aria-label={`${source.label} results`}
      className="min-w-0 overflow-hidden rounded-xl border border-line bg-surface"
    >
      <header className="border-b border-line px-4 py-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-wrap items-center gap-1.5">
            <h3 className="truncate text-sm font-semibold text-fg">{source.label}</h3>
            {source.useMode === "fallback" && (
              <span className="rounded border border-line bg-raised px-1.5 py-0.5 text-[0.7rem] text-fg-soft">
                Fallback
              </span>
            )}
            {source.metered && (
              <span className="rounded border border-warn/40 bg-warn/10 px-1.5 py-0.5 text-[0.7rem] text-fg">
                Metered
              </span>
            )}
            {!source.cacheable && (
              <span className="rounded border border-line px-1.5 py-0.5 text-[0.7rem] text-muted">
                No cache
              </span>
            )}
          </div>
          {(source.state === CompareSourceOK || source.state === CompareSourceEmpty) && (
            <span className="text-xs text-muted tabular-nums">
              {source.tookMs > 0
                ? `${(source.tookMs / 1000).toFixed(2)} s`
                : source.cacheable
                  ? "cached"
                  : "< 1 ms"}
            </span>
          )}
          {(source.state === CompareSourceError || source.state === CompareSourceRateLimited) &&
            source.tookMs > 0 && (
              <span className="text-xs text-muted tabular-nums">
                {(source.tookMs / 1000).toFixed(2)} s
              </span>
            )}
        </div>

        {(source.state === CompareSourceOK || source.state === CompareSourceEmpty) && (
          <p className="mt-1 text-xs text-muted tabular-nums">
            {source.results.length} {source.results.length === 1 ? "result" : "results"}
            {source.results.length > 0 && (
              <>
                {" · "}
                {source.overlapCount} shared
                {" · "}
                {source.uniqueCount} unique
              </>
            )}
            {filteredOutCount > 0 && (
              <>
                {" · "}
                {filteredOutCount} filtered
              </>
            )}
          </p>
        )}
      </header>

      <div className="p-3 sm:p-4">
        {source.state === CompareSourceRateLimited || source.state === CompareSourceError ? (
          <div role="alert" className="space-y-3 py-4">
            <p className="text-sm font-medium text-danger">
              {source.state === CompareSourceRateLimited
                ? `Rate limited${source.retryAfterS ? ` — try again in ${source.retryAfterS} s` : ""}`
                : source.message
                  ? `Unavailable (${source.message})`
                  : "Source unavailable"}
            </p>
            <button
              type="button"
              disabled={retrying}
              onClick={onRetry}
              className="inline-flex h-9 items-center gap-1.5 rounded-lg border border-line-strong px-3 text-sm font-medium text-fg hover:bg-raised disabled:opacity-50 pointer-coarse:min-h-11"
            >
              <RotateCw aria-hidden className={`size-3.5 ${retrying ? "animate-spin" : ""}`} />
              {retrying ? "Retrying…" : `Retry ${source.label}`}
            </button>
          </div>
        ) : source.state === CompareSourceEmpty ? (
          <div className="space-y-3 py-4">
            <p className="text-sm text-muted">
              {filteredOutCount > 0
                ? `All ${filteredOutCount} ${filteredOutCount === 1 ? "result was" : "results were"} filtered out by your site rules or exclusions.`
                : "No results returned by this source."}
            </p>
            {filteredOutCount === 0 && source.degraded && source.degraded.length > 0 && (
              <button
                type="button"
                disabled={retrying}
                onClick={onRetry}
                className="inline-flex h-9 items-center gap-1.5 rounded-lg border border-line-strong px-3 text-sm font-medium text-fg hover:bg-raised disabled:opacity-50 pointer-coarse:min-h-11"
              >
                <RotateCw aria-hidden className={`size-3.5 ${retrying ? "animate-spin" : ""}`} />
                {retrying ? "Retrying…" : `Retry ${source.label}`}
              </button>
            )}
          </div>
        ) : visibleRows.length === 0 ? (
          <p className="py-4 text-sm text-muted">
            No {overlapFilter === "shared" ? "shared" : "unique"} results in this source.
          </p>
        ) : (
          <ol className="space-y-1">
            {visibleRows.map((row) => (
              <CompareRow
                key={`${source.sourceId}-${row.rank}-${row.overlapKey}`}
                row={row}
                query={query}
                totalSources={totalSources}
                labelById={labelById}
                favicons={favicons}
                newTab={newTab}
                highlighted={hoveredKey !== null && hoveredKey === row.overlapKey}
                onHoverKey={onHoverKey}
              />
            ))}
          </ol>
        )}

        {source.degraded && source.degraded.length > 0 && (
          <p className="mt-3 flex items-start gap-2 border-t border-line pt-3 text-xs text-muted">
            <AlertTriangle aria-hidden className="mt-0.5 size-3.5 shrink-0" />
            <span>
              Unresponsive engines:{" "}
              {source.degraded
                .map((d) => (d.engine ? d.engine : providerLabel(d.provider)))
                .join(", ")}
              .
            </span>
          </p>
        )}
      </div>
    </section>
  );
}

function CompareRow({
  row,
  query,
  totalSources,
  labelById,
  favicons,
  newTab,
  highlighted,
  onHoverKey,
}: {
  row: CompareResult;
  query: string;
  totalSources: number;
  labelById: Map<string, string>;
  favicons: boolean;
  newTab: boolean;
  highlighted: boolean;
  onHoverKey: (key: string | null) => void;
}) {
  const { result } = row;
  const isShared = row.overlap === CompareOverlapShared;
  const otherEntries = Object.entries(row.otherRanks ?? {});
  const moved = row.rank !== row.providerRank;
  const published = result.published ? formatPublished(result.published) : "";
  const rankLabel = isRankEffect(result.effect) ? RANK_LABELS[result.effect] : undefined;

  const otherText =
    otherEntries.length > 0
      ? otherEntries.map(([sid, rank]) => `#${rank} in ${labelById.get(sid) ?? "other"}`).join(", ")
      : "";

  return (
    <li
      data-compare-result
      data-overlap={row.overlap}
      data-overlap-key={row.overlapKey}
      onPointerEnter={(e) => isShared && e.pointerType === "mouse" && onHoverKey(row.overlapKey)}
      onPointerLeave={(e) => e.pointerType === "mouse" && onHoverKey(null)}
      onFocus={() => isShared && onHoverKey(row.overlapKey)}
      onBlur={() => onHoverKey(null)}
      className={`-mx-2 rounded-lg border-b border-line px-2 py-3 transition-colors last:border-b-0 ${
        highlighted ? "border-b-transparent bg-hover ring-1 ring-link/40" : "hover:bg-hover"
      }`}
    >
      <div className="mb-1.5 flex flex-wrap items-center gap-1.5 text-xs">
        <span
          className="inline-flex h-5 min-w-6 items-center justify-center rounded-md bg-raised px-1.5 font-mono text-[0.7rem] font-semibold text-fg tabular-nums"
          aria-label={`Rank ${row.rank}`}
        >
          #{row.rank}
        </span>
        {moved && (
          <span className="text-[0.7rem] text-muted tabular-nums">was #{row.providerRank}</span>
        )}
        {isShared ? (
          <span
            title={otherText ? `Also ${otherText}` : undefined}
            className="inline-flex items-center rounded-md border border-link/35 bg-link/10 px-1.5 py-0.5 text-[0.7rem] font-medium text-link tabular-nums"
          >
            {otherEntries.length === 1
              ? `Also #${otherEntries[0][1]} in ${labelById.get(otherEntries[0][0]) ?? "other"}`
              : `In ${row.matchedSourceIds.length}/${totalSources}`}
          </span>
        ) : (
          <span className="inline-flex items-center rounded-md border border-line px-1.5 py-0.5 text-[0.7rem] text-muted">
            Unique
          </span>
        )}
        {rankLabel && (
          <span className="inline-flex items-center rounded-md bg-raised px-1.5 py-0.5 text-[0.7rem] text-fg-soft">
            {rankLabel}
          </span>
        )}
      </div>

      <div className="mb-1 flex min-w-0 items-center gap-1.5 text-xs text-muted">
        <Favicon host={result.host} enabled={favicons} size="sm" cachedOnly />
        <span className="min-w-0 truncate">{result.displayUrl || result.host}</span>
      </div>

      <h4 className="text-[0.975rem] leading-snug font-medium text-pretty">
        <OutLink
          url={result.url}
          newTab={newTab}
          className="text-link decoration-1 underline-offset-[2px] visited:text-visited hover:underline"
        >
          {result.title}
        </OutLink>
      </h4>
      <OpensIn url={result.url} className="mt-0.5 block text-xs" />

      {(result.snippet || published) && (
        <p className="mt-1 line-clamp-2 text-sm leading-relaxed text-fg-soft">
          {published && <span className="text-muted">{published} — </span>}
          {highlight(result.snippet, query).map((s, i) =>
            s.hit ? (
              <b key={i} className="font-semibold text-mark">
                {s.text}
              </b>
            ) : (
              <span key={i}>{s.text}</span>
            ),
          )}
        </p>
      )}
    </li>
  );
}
