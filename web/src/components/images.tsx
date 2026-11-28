import { keepPreviousData, useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Link, useNavigate, useRouterState } from "@tanstack/react-router";
import { ArrowLeft, ArrowRight, ExternalLink, ImageOff, RotateCw, X } from "lucide-react";
import { useEffect, useMemo, useRef, useState, type PointerEvent } from "react";
import type { Result } from "../gen/api";
import { ApiError } from "../lib/api";
import { flattenImages, tileRatio, type ImageItem } from "../lib/images";
import { sourceText } from "../lib/sources";
import type { SearchLanguage } from "../lib/languages";
import { linkProps } from "../lib/links";
import { imageSearchQuery, sameResultScope, searchQuery } from "../lib/queries";
import {
  AttributionNote,
  DegradedNote,
  ErrorState,
  HiddenResultsNote,
  SourcesFailure,
} from "./results";
import { SetupGapState } from "./setup-gaps";
import { isSetupGap } from "../lib/api";
import { LensEmpty } from "./lens-state";

type Props = {
  q: string;
  time?: string;
  lens?: string;
  lensName?: string;
  lang?: SearchLanguage;
  img?: string;
  ip?: string;
  newTab: boolean;
};

export function ImageResults({ q, time, lens, lensName, lang, img, ip, newTab }: Props) {
  const navigate = useNavigate();
  const query = useInfiniteQuery({
    ...imageSearchQuery({ q, time, lens, lang }),
    placeholderData: (previous, previousQuery) =>
      sameResultScope(previousQuery?.queryKey, lens, lang) ? keepPreviousData(previous) : undefined,
  });
  const { data, error, isPending, isFetching, isPlaceholderData, refetch } = query;
  const items = useMemo(() => (data ? flattenImages(data.pages, data.pageParams) : []), [data]);
  const first = data?.pages[0];
  const hidden = data?.pages.reduce((sum, page) => sum + (page.hidden ?? 0), 0) ?? 0;

  // Viewer: find the image among loaded pages; a deep link (new tab, reload)
  // to an image from a later page loads just that page.
  const index = img && !isPlaceholderData ? items.findIndex((it) => it.result.id === img) : -1;
  const needPage = !!img && !!ip && index < 0 && !isPlaceholderData;
  const pageQ = useQuery({
    ...searchQuery({ q, time, lens, lang, type: "images", page: ip }),
    enabled: needPage,
  });
  const invalidLens = [error, pageQ.error].find(
    (failure) => failure instanceof ApiError && failure.code === "invalid_lens",
  );
  const pageItems = useMemo(
    () => (pageQ.data ? flattenImages([pageQ.data], [ip ?? ""]) : []),
    [pageQ.data, ip],
  );
  const pageIndex = needPage ? pageItems.findIndex((it) => it.result.id === img) : -1;
  const viewerList = index >= 0 ? items : pageItems;
  const viewerIndex = index >= 0 ? index : pageIndex;

  const base = { q, time, lens, lang, type: "images" as const };
  // Whether this history entry is a viewer we pushed from the grid. Kept in
  // history state (not memory) so it survives Back/Forward: closing such a
  // viewer goes back; a direct entry (new tab, reload) is replaced instead so
  // closing never leaves the site.
  const pushed = useRouterState({ select: (s) => s.location.state.zeViewer === true });
  const lastOpen = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (img) {
      lastOpen.current = img;
      return;
    }
    const id = lastOpen.current;
    lastOpen.current = undefined;
    if (id) {
      document
        .querySelector<HTMLElement>(`[data-image-id="${CSS.escape(id)}"]`)
        ?.focus({ preventScroll: true });
    }
  }, [img]);

  // Unknown image (expired results, bad link): drop it once a successful
  // response confirms it's gone. A failed lookup keeps the link (see below).
  const settled = query.isSuccess && !isPlaceholderData && (!needPage || pageQ.isSuccess);
  useEffect(() => {
    if (img && viewerIndex < 0 && settled) {
      void navigate({
        to: "/search",
        search: { q, time, lens, lang, type: "images" },
        replace: true,
        resetScroll: false,
      });
    }
  }, [img, viewerIndex, settled, navigate, q, time, lens, lang]);

  const close = () => {
    if (pushed) {
      window.history.back();
    } else {
      void navigate({ to: "/search", search: base, replace: true, resetScroll: false });
    }
  };
  const show = (i: number) => {
    const it = viewerList[i];
    if (!it) return;
    void navigate({
      to: "/search",
      search: { ...base, img: it.result.id, ip: it.cursor || undefined },
      state: { zeViewer: pushed },
      replace: true,
      resetScroll: false,
    });
  };

  const stale = isFetching && isPlaceholderData;
  const errMsg =
    error instanceof ApiError
      ? error.message
      : error
        ? "Something went wrong while searching."
        : "";

  return (
    <>
      <p className="sr-only" role="status" aria-live="polite">
        {isPending ? "Searching…" : data ? `${items.length} images` : ""}
      </p>

      <main className={`min-w-0 transition-opacity ${stale ? "opacity-50" : ""}`}>
        {needPage && pageQ.isError && !invalidLens && (
          <div
            role="alert"
            className="mb-4 flex flex-wrap items-center gap-x-3 gap-y-2 rounded-xl border border-line bg-surface px-4 py-3 text-sm text-fg-soft"
          >
            <span>Couldn't open the linked image.</span>
            <button
              type="button"
              onClick={() => void pageQ.refetch()}
              disabled={pageQ.isFetching}
              className="font-medium text-link hover:underline disabled:opacity-60"
            >
              Try again
            </button>
            <button type="button" onClick={close} className="text-muted hover:text-fg">
              Dismiss
            </button>
          </div>
        )}
        {isPending && <ImageSkeleton />}
        {error && !data && isSetupGap(error) && <SetupGapState error={error} q={q} type="images" />}
        {((error && !data && !isSetupGap(error)) || invalidLens) && (
          <ErrorState
            title={invalidLens ? "This lens is unavailable" : undefined}
            message={invalidLens?.message ?? errMsg}
            onRetry={invalidLens ? undefined : () => void refetch()}
            retrying={isFetching}
          />
        )}
        {first && !invalidLens && (
          <div className="flex flex-col gap-6">
            {first.corrections.length > 0 && (
              <p className="text-[0.95rem] text-fg-soft">
                Did you mean{" "}
                <Link
                  to="/search"
                  search={{ q: first.corrections[0], time, lens, lang, type: "images" }}
                  className="font-medium text-link italic hover:underline"
                >
                  {first.corrections[0]}
                </Link>
                ?
              </p>
            )}
            {items.length === 0 ? (
              first.degraded.length > 0 && !hidden ? (
                <SourcesFailure
                  items={first.degraded}
                  onRetry={() => void refetch()}
                  retrying={isFetching}
                />
              ) : hidden > 0 ? (
                <p className="py-6 text-sm text-muted">Results were hidden by your site rules.</p>
              ) : lens ? (
                <LensEmpty {...base} name={lensName ?? "this lens"} />
              ) : (
                <ImagesEmpty q={q} time={time} lang={lang} />
              )
            ) : (
              <ImageGrid
                items={items}
                linkFor={(it) => ({ ...base, img: it.result.id, ip: it.cursor || undefined })}
              />
            )}
            {(items.length > 0 || hidden > 0 || !!lens) && (
              <ShowMore
                hasMore={query.hasNextPage}
                loading={query.isFetchingNextPage}
                failed={query.isFetchNextPageError}
                onMore={() => void query.fetchNextPage()}
              />
            )}
            {(items.length > 0 || hidden > 0) && <DegradedNote items={first.degraded} />}
            <HiddenResultsNote hidden={hidden} />
            <AttributionNote results={items.map((it) => it.result)} />
          </div>
        )}
      </main>

      {img && viewerIndex >= 0 && !invalidLens && (
        <ImageViewer
          items={viewerList}
          index={viewerIndex}
          newTab={newTab}
          onClose={close}
          onShow={show}
        />
      )}
    </>
  );
}

// The grid bleeds left over the logo column (w-40 + gap-8 in routes/search.tsx)
// so it spans the header from logo to settings icon. Text states (errors,
// empty, corrections) stay on the search field's edge with the tabs.
const BLEED = "md:-ml-48";
const GRID = `${BLEED} flex flex-wrap gap-x-2 gap-y-4 [--tile-h:8.5rem] after:grow-[999999] after:content-[''] sm:gap-x-3 sm:[--tile-h:11rem]`;

type LinkSearch = {
  q: string;
  time?: string;
  lens?: string;
  lang?: SearchLanguage;
  type: "images";
  img: string;
  ip?: string;
};

function ImageGrid({
  items,
  linkFor,
}: {
  items: ImageItem[];
  linkFor: (it: ImageItem) => LinkSearch;
}) {
  // Justified rows without JS layout: each tile grows in proportion to its
  // aspect ratio from a basis of ratio × row height, so every tile in a row
  // ends up the same height. One container for all pages, so appending only
  // completes the last row; the filler keeps that row from stretching.
  return (
    <ul aria-label="Images" className={GRID}>
      {items.map((it) => (
        <ImageTile key={it.result.id} result={it.result} search={linkFor(it)} />
      ))}
    </ul>
  );
}

function ImageTile({ result, search }: { result: Result; search: LinkSearch }) {
  const [broken, setBroken] = useState(false);
  const ratio = tileRatio(result);
  return (
    <li
      className="min-w-0"
      style={{ flexGrow: ratio, flexBasis: `calc(var(--tile-h) * ${ratio})` }}
    >
      <Link
        to="/search"
        search={search}
        resetScroll={false}
        state={{ zeViewer: true }}
        data-result-link
        data-image-id={result.id}
        className="group/tile block rounded-lg focus-visible:outline-offset-4"
      >
        <div
          className="relative overflow-hidden rounded-lg bg-raised"
          style={{ aspectRatio: ratio }}
        >
          {broken ? (
            <div className="absolute inset-0 grid place-items-center text-muted">
              <ImageOff aria-hidden className="size-5" />
            </div>
          ) : (
            <img
              src={result.image?.thumbnail}
              alt={result.title}
              loading="lazy"
              decoding="async"
              onError={() => setBroken(true)}
              className="absolute inset-0 size-full object-cover transition-opacity group-hover/tile:opacity-90"
            />
          )}
        </div>
        <div className="mt-1.5 min-w-0 px-0.5">
          <p className="truncate text-[0.8125rem] leading-[1.125rem] text-fg-soft group-hover/tile:underline">
            {result.title}
          </p>
          <p className="truncate text-[0.75rem] leading-4 text-muted">{result.host}</p>
        </div>
      </Link>
    </li>
  );
}

function ImageSkeleton() {
  const ratios = [1.5, 0.75, 1.33, 1, 1.78, 0.8, 1.25, 1.5, 0.67, 1.33, 1, 1.5];
  return (
    <ul aria-hidden className={GRID}>
      {ratios.map((r, i) => (
        <li
          key={i}
          className="animate-pulse"
          style={{ flexGrow: r, flexBasis: `calc(var(--tile-h) * ${r})` }}
        >
          <div className="rounded-lg bg-raised" style={{ aspectRatio: r }} />
          <div className="mt-2 h-3 w-3/4 rounded bg-raised" />
          <div className="mt-1.5 h-2.5 w-1/2 rounded bg-raised" />
        </li>
      ))}
    </ul>
  );
}

function ShowMore({
  hasMore,
  loading,
  failed,
  onMore,
}: {
  hasMore: boolean;
  loading: boolean;
  failed: boolean;
  onMore: () => void;
}) {
  if (!hasMore && !failed) {
    return <p className={`${BLEED} text-center text-sm text-muted`}>No more images</p>;
  }
  return (
    <div className={`${BLEED} flex flex-col items-center gap-2`}>
      {failed && !loading && (
        <p role="alert" className="text-sm text-muted">
          Couldn't load more images.
        </p>
      )}
      <button
        type="button"
        onClick={onMore}
        disabled={loading}
        className="inline-flex h-11 items-center gap-2 rounded-xl border border-line bg-surface px-5 text-sm font-medium text-fg-soft hover:border-line-strong hover:text-fg disabled:opacity-60"
      >
        {failed && <RotateCw aria-hidden className={`size-4 ${loading ? "animate-spin" : ""}`} />}
        {loading ? "Loading…" : failed ? "Try again" : "Show more"}
      </button>
    </div>
  );
}

function ImagesEmpty({ q, time, lang }: { q: string; time?: string; lang?: SearchLanguage }) {
  return (
    <div className="py-6">
      <p className="text-fg">
        No images for <span className="font-semibold">“{q}”</span>
      </p>
      <ul className="mt-3 list-disc space-y-1 pl-5 text-sm text-muted">
        {time && (
          <li>
            <Link
              to="/search"
              search={{ q, lang, type: "images" }}
              className="text-link hover:underline"
            >
              Search any time
            </Link>{" "}
            instead of the selected range.
          </li>
        )}
        {lang && (
          <li>
            <Link
              to="/search"
              search={{ q, time, type: "images" }}
              className="text-link hover:underline"
            >
              Use my default language
            </Link>{" "}
            instead of the selected language.
          </li>
        )}
        <li>
          <Link to="/search" search={{ q, time, lang }} className="text-link hover:underline">
            Search the web
          </Link>{" "}
          instead.
        </li>
      </ul>
    </div>
  );
}

// ---- viewer ----

function ImageViewer({
  items,
  index,
  newTab,
  onClose,
  onShow,
}: {
  items: ImageItem[];
  index: number;
  newTab: boolean;
  onClose: () => void;
  onShow: (i: number) => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const swipe = useRef<{ x: number; y: number } | null>(null);
  const hasPrev = index > 0;
  const hasNext = index < items.length - 1;

  useEffect(() => {
    const d = ref.current;
    if (!d) return;
    if (!d.open) d.showModal();
    // Focus the dialog itself (arrows/Esc work at once) instead of lighting
    // up the close button's focus ring.
    d.focus();
    return () => {
      if (d.open) d.close();
    };
  }, []);

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.altKey || e.ctrlKey || e.metaKey) return;
    if (e.key === "ArrowLeft" && hasPrev) {
      e.preventDefault();
      onShow(index - 1);
    } else if (e.key === "ArrowRight" && hasNext) {
      e.preventDefault();
      onShow(index + 1);
    }
  };
  // Horizontal swipes only; vertical scrolling and pinch zoom stay native.
  const onPointerDown = (e: PointerEvent) => {
    swipe.current =
      e.pointerType === "touch" && e.isPrimary ? { x: e.clientX, y: e.clientY } : null;
  };
  const onPointerUp = (e: PointerEvent) => {
    const s = swipe.current;
    swipe.current = null;
    if (!s) return;
    const dx = e.clientX - s.x;
    const dy = e.clientY - s.y;
    if (Math.abs(dx) < 60 || Math.abs(dx) < Math.abs(dy) * 1.5) return;
    if (dx < 0 && hasNext) onShow(index + 1);
    if (dx > 0 && hasPrev) onShow(index - 1);
  };

  const r = items[index].result;
  const navBtn =
    "absolute top-1/2 z-10 grid size-11 -translate-y-1/2 place-items-center rounded-full border border-line bg-surface/90 text-fg shadow-(--ze-shadow-sm) hover:bg-surface";

  return (
    <dialog
      ref={ref}
      tabIndex={-1}
      aria-label={r.title}
      onCancel={(e) => {
        e.preventDefault();
        onClose();
      }}
      onKeyDown={onKeyDown}
      onClick={(e) => {
        if (e.target === ref.current) onClose();
      }}
      className="m-0 h-dvh max-h-none w-screen outline-none max-w-none overflow-hidden bg-surface text-fg backdrop:bg-bg/90 md:m-auto md:h-[min(48rem,calc(100dvh-4rem))] md:w-[min(76rem,calc(100vw-4rem))] md:rounded-2xl md:border md:border-line md:shadow-(--ze-shadow-lg)"
    >
      <div className="relative flex h-full flex-col md:flex-row">
        <button
          type="button"
          onClick={onClose}
          aria-label="Close"
          className="absolute top-[max(0.5rem,env(safe-area-inset-top))] right-2 z-20 grid size-11 place-items-center rounded-full border border-line bg-surface/90 text-fg hover:bg-raised"
        >
          <X aria-hidden className="size-5" />
        </button>

        <div
          className="relative min-h-0 flex-1 bg-raised [touch-action:pan-y_pinch-zoom] select-none"
          onPointerDown={onPointerDown}
          onPointerUp={onPointerUp}
          onPointerCancel={() => (swipe.current = null)}
        >
          <ViewerImage key={r.id} result={r} />
          <span className="absolute top-[max(0.75rem,calc(env(safe-area-inset-top)+0.25rem))] left-3 rounded-md bg-surface/90 px-2 py-0.5 text-[0.75rem] text-fg-soft tabular-nums">
            {index + 1} / {items.length}
          </span>
          {hasPrev && (
            <button
              type="button"
              onClick={() => onShow(index - 1)}
              aria-label="Previous image"
              className={`${navBtn} left-2`}
            >
              <ArrowLeft aria-hidden className="size-5" />
            </button>
          )}
          {hasNext && (
            <button
              type="button"
              onClick={() => onShow(index + 1)}
              aria-label="Next image"
              className={`${navBtn} right-2`}
            >
              <ArrowRight aria-hidden className="size-5" />
            </button>
          )}
        </div>

        <ViewerDetails result={r} newTab={newTab} />
      </div>
    </dialog>
  );
}

/** Shows the cached thumbnail at once and swaps in the original when (and
 * only if) it loads; only the open image's original is ever fetched. */
function ViewerImage({ result }: { result: Result }) {
  const [full, setFull] = useState<"loading" | "ok" | "error">("loading");
  const im = result.image;
  return (
    <>
      <img
        src={im?.thumbnail}
        alt=""
        className="absolute inset-0 size-full object-contain p-2 md:p-4"
      />
      {im?.src && full !== "error" && (
        <img
          src={im.src}
          alt={result.title}
          decoding="async"
          onLoad={() => setFull("ok")}
          onError={() => setFull("error")}
          className={`absolute inset-0 size-full object-contain p-2 transition-opacity duration-150 md:p-4 ${full === "ok" ? "opacity-100" : "opacity-0"}`}
        />
      )}
      {(!im?.src || full === "error") && (
        <span className="absolute bottom-3 left-3 rounded-md bg-surface/90 px-2 py-0.5 text-[0.75rem] text-fg-soft">
          Preview only
        </span>
      )}
    </>
  );
}

function ViewerDetails({ result, newTab }: { result: Result; newTab: boolean }) {
  const im = result.image;
  const dims = im?.width && im.height ? `${im.width} × ${im.height}` : "";
  const meta = [dims, im?.format].filter(Boolean).join(" · ");
  const via = result.sources.length > 0 ? sourceText(result).text : "";
  return (
    <div className="max-h-[45dvh] shrink-0 overflow-y-auto border-t border-line px-4 pt-4 pb-[max(1rem,env(safe-area-inset-bottom))] md:max-h-none md:w-80 md:border-t-0 md:border-l md:px-5 md:pt-16 md:pb-5">
      <p className="truncate text-[0.8125rem] leading-[1.125rem] font-medium text-fg-soft">
        {result.host}
      </p>
      <h2 className="mt-1 line-clamp-3 text-[1.0625rem] leading-6 font-medium text-pretty text-fg">
        {result.title}
      </h2>
      {meta && <p className="mt-1.5 text-[0.8125rem] text-muted tabular-nums">{meta}</p>}
      <div className="mt-4 flex gap-2 md:flex-col">
        <a
          href={result.url}
          {...linkProps(newTab)}
          className="inline-flex h-11 flex-1 items-center justify-center gap-2 rounded-xl bg-fg px-4 text-sm font-medium text-bg hover:opacity-90 md:flex-none"
        >
          Visit page <ExternalLink aria-hidden className="size-4" />
        </a>
        {im?.originalUrl && (
          <a
            href={im.originalUrl}
            {...linkProps(newTab)}
            className="inline-flex h-11 flex-1 items-center justify-center rounded-xl border border-line px-4 text-sm font-medium text-fg-soft hover:border-line-strong hover:text-fg md:flex-none"
          >
            Open image
          </a>
        )}
      </div>
      {via && <p className="mt-4 font-mono text-[0.75rem] text-muted">via {via}</p>}
    </div>
  );
}
