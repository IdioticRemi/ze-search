import { useInfiniteQuery } from "@tanstack/react-query";
import { Link, useNavigate, useRouterState } from "@tanstack/react-router";
import { ImageOff } from "lucide-react";
import { useId, useState } from "react";
import type { Result } from "../gen/api";
import { ApiError } from "../lib/api";
import { formatPublished } from "../lib/format";
import type { SearchLanguage } from "../lib/languages";
import { linkProps } from "../lib/links";
import { sourceSummary } from "../lib/sources";
import { videoSearchQuery } from "../lib/queries";
import type { SiteRules } from "../lib/site-rules";
import { MetadataDetail, ResultMetadata } from "./result-metadata";
import { SiteMenuProvider, SiteRuleNotice } from "./site-menu";
import { SetupGapState } from "./setup-gaps";
import { isSetupGap } from "../lib/api";
import {
  AttributionNote,
  DegradedNote,
  ErrorState,
  HiddenResultsNote,
  ResultItem,
  ResultSkeleton,
  SourcesButton,
  SourcesFailure,
} from "./results";

export function VideoResults({
  q,
  time,
  lang,
  newTab,
  favicons,
  siteRules,
  editsDisabled,
}: {
  q: string;
  time?: string;
  lang?: SearchLanguage;
  newTab: boolean;
  favicons: boolean;
  siteRules: SiteRules;
  editsDisabled: boolean;
}) {
  const query = useInfiniteQuery(videoSearchQuery({ q, time, lang }));
  const navigate = useNavigate();
  const key = JSON.stringify([q, time ?? "", lang ?? ""]);
  const saved = useRouterState({ select: (s) => s.location.state.zeVideoLimit });
  const [limit, setLimit] = useState(() =>
    saved?.key === key && Number.isSafeInteger(saved.count) && saved.count >= 20 ? saved.count : 20,
  );
  const { data, error, isPending, isFetching, refetch } = query;
  const seen = new Set<string>();
  const items =
    data?.pages
      .flatMap((p) => p.results)
      .filter((r) => {
        if (seen.has(r.id)) return false;
        seen.add(r.id);
        return true;
      }) ?? [];
  const hidden = data?.pages.reduce((n, p) => n + p.hidden, 0) ?? 0;
  const degraded =
    data?.pages
      .flatMap((p) => p.degraded)
      .filter(
        (d, i, all) =>
          all.findIndex(
            (x) => x.provider === d.provider && x.engine === d.engine && x.reason === d.reason,
          ) === i,
      ) ?? [];
  const more = limit < items.length || query.hasNextPage;
  const onMore = () => {
    // Keep each entry's visible rows so Back restores enough DOM for its
    // scroll position. A fresh search entry still starts with twenty.
    const revealed = limit < items.length ? Math.min(items.length, limit + 20) : items.length + 20;
    setLimit(revealed);
    void navigate({
      to: "/search",
      search: { q, time, lang, type: "videos" },
      replace: true,
      resetScroll: false,
      state: (previous) => ({ ...previous, zeVideoLimit: { key, count: revealed } }),
    });
    if (items.length <= limit) void query.fetchNextPage();
  };
  return (
    <SiteMenuProvider
      query={q}
      siteRules={siteRules}
      disabled={editsDisabled || query.isFetchingNextPage}
      findResult={(id) => {
        // Flattened, deduplicated pages have no comparable displayed position.
        const result = items.find((row) => row.id === id);
        return result && { result };
      }}
    >
      <main className="min-w-0">
        <SiteRuleNotice siteRules={siteRules} disabled={query.isFetchingNextPage} />
        <p className="sr-only" role="status" aria-live="polite">
          {isPending ? "Searching…" : `${Math.min(limit, items.length)} videos`}
        </p>
        {isPending && <ResultSkeleton />}
        {error && !data && isSetupGap(error) && <SetupGapState error={error} q={q} type="videos" />}
        {error && !data && !isSetupGap(error) && (
          <ErrorState
            message={
              error instanceof ApiError ? error.message : "Something went wrong while searching."
            }
            onRetry={() => void refetch()}
            retrying={isFetching}
          />
        )}
        {data && (
          <div className="flex flex-col gap-6">
            {!!data.pages[0].corrections.length && (
              <p className="text-fg-soft">
                Did you mean{" "}
                <Link
                  to="/search"
                  search={{ q: data.pages[0].corrections[0], time, lang, type: "videos" }}
                  className="text-link italic hover:underline"
                >
                  {data.pages[0].corrections[0]}
                </Link>
                ?
              </p>
            )}
            {!items.length ? (
              hidden ? (
                <p className="py-6 text-sm text-muted">Results were hidden by your site rules.</p>
              ) : degraded.length ? (
                <SourcesFailure
                  items={degraded}
                  onRetry={() => void refetch()}
                  retrying={isFetching}
                />
              ) : (
                <div className="py-6 text-fg-soft">
                  <p>No videos found for “{q}”.</p>
                  {time && (
                    <p className="mt-3">
                      <Link
                        to="/search"
                        search={{ q, lang, type: "videos" }}
                        className="text-link hover:underline"
                      >
                        Search any time
                      </Link>
                    </p>
                  )}
                  {lang && (
                    <p className="mt-3">
                      <Link
                        to="/search"
                        search={{ q, time, type: "videos" }}
                        className="text-link hover:underline"
                      >
                        Use my default language
                      </Link>
                    </p>
                  )}
                  <p className="mt-3">
                    <Link
                      to="/search"
                      search={{ q, time, lang }}
                      className="text-link hover:underline"
                    >
                      Search Web
                    </Link>
                  </p>
                </div>
              )
            ) : (
              <div className="flex flex-col gap-[calc(var(--ze-result-gap)-1.25rem)]">
                {items
                  .slice(0, limit)
                  .map((r) =>
                    r.kind === "video" && r.video ? (
                      <VideoRow key={r.id} result={r} newTab={newTab} favicons={favicons} />
                    ) : (
                      <ResultItem
                        key={r.id}
                        result={r}
                        query={q}
                        newTab={newTab}
                        favicons={favicons}
                      />
                    ),
                  )}
              </div>
            )}
            {(items.length > 0 || hidden > 0) && more && (
              <div>
                {query.isFetchNextPageError && (
                  <p role="alert" className="mb-2 text-sm text-muted">
                    Couldn't load more videos.
                  </p>
                )}
                <button
                  type="button"
                  disabled={query.isFetching || siteRules.saving}
                  onClick={onMore}
                  className="min-h-11 rounded-lg border border-line-strong px-4 py-2 text-sm text-fg-soft hover:bg-raised disabled:opacity-60"
                >
                  {query.isFetchingNextPage
                    ? "Loading…"
                    : query.isFetchNextPageError
                      ? "Try again"
                      : "Show more"}
                </button>
              </div>
            )}
            {(items.length > 0 || hidden > 0) && <DegradedNote items={degraded} />}
            <HiddenResultsNote hidden={hidden} />
            <AttributionNote results={items.slice(0, limit)} />
          </div>
        )}
      </main>
    </SiteMenuProvider>
  );
}

function duration(seconds: number): string {
  const s = String(seconds % 60).padStart(2, "0");
  const minutes = Math.floor(seconds / 60);
  return minutes < 60
    ? `${minutes}:${s}`
    : `${Math.floor(minutes / 60)}:${String(minutes % 60).padStart(2, "0")}:${s}`;
}

function VideoRow({
  result,
  newTab,
  favicons,
}: {
  result: Result;
  newTab: boolean;
  favicons: boolean;
}) {
  const [broken, setBroken] = useState(false);
  const [showSources, setShowSources] = useState(false);
  const sourcesId = useId();
  const sources = sourceSummary(result);
  const video = result.video!;
  const age = result.published ? formatPublished(result.published) : "";
  const author =
    video.author?.toLowerCase() === result.host.toLowerCase() ? undefined : video.author;
  return (
    <article
      data-result
      className="group/result relative -mx-3 flex gap-3 rounded-xl px-3 py-2.5 hover:bg-hover has-[[data-result-link]:focus-visible]:bg-hover before:absolute before:inset-y-3 before:left-0 before:w-0.5 before:rounded-full before:bg-accent before:opacity-0 has-[[data-result-link]:focus-visible]:before:opacity-100 sm:gap-4"
    >
      <div className="relative aspect-video w-28 shrink-0 self-start overflow-hidden rounded-lg bg-raised sm:w-40">
        {video.thumbnail && !broken ? (
          <img
            src={video.thumbnail}
            alt=""
            width={160}
            height={90}
            loading="lazy"
            decoding="async"
            onError={() => setBroken(true)}
            className="size-full object-cover"
          />
        ) : (
          <div className="flex size-full items-center justify-center text-muted">
            <ImageOff aria-hidden className="size-5" />
          </div>
        )}
        {!!video.durationSec && (
          <span className="absolute right-1 bottom-1 rounded bg-bg/90 px-1 text-xs text-fg tabular-nums">
            {duration(video.durationSec)}
          </span>
        )}
      </div>
      <div className="min-w-0 flex-1">
        <h2 className="text-[1.125rem] leading-[1.5625rem] font-medium text-pretty sm:text-[1.25rem] sm:leading-[1.6875rem]">
          <a
            href={result.url}
            {...linkProps(newTab)}
            data-result-link
            className="text-link underline-offset-[3px] visited:text-visited group-hover/result:underline focus-visible:underline focus-visible:outline-none after:absolute after:inset-0"
          >
            {result.title}
          </a>
        </h2>
        <div className="mt-1">
          <ResultMetadata
            result={result}
            favicons={favicons}
            video
            details={
              <>
                {author && <MetadataDetail>{author}</MetadataDetail>}
                {age && <MetadataDetail>{age}</MetadataDetail>}
              </>
            }
            actions={
              sources && (
                <SourcesButton
                  count={sources.count}
                  expanded={showSources}
                  controls={sourcesId}
                  onToggle={() => setShowSources((v) => !v)}
                />
              )
            }
          />
        </div>
        {showSources && sources && (
          <p id={sourcesId} className="mt-1 font-mono text-[0.75rem] text-muted">
            via {sources.text}
          </p>
        )}
      </div>
    </article>
  );
}
