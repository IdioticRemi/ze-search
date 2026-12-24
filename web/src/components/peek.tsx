import { ExternalLink, Loader2, RotateCw, X } from "lucide-react";
import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  type KeyboardEvent as ReactKeyboardEvent,
  type ReactNode,
} from "react";
import type { PeekBlock, PeekSpan, Result } from "../gen/api";
import { formatPublished } from "../lib/format";
import { hasOpenOverlay } from "../lib/overlays";
import type { OpenPeek, Peek } from "../lib/peek";
import { useIsDesktop } from "../lib/use-desktop";
import { OpensIn, OutLink } from "./out-link";

/** The open result: a panel beside the results, or a sheet on small screens. */
export function PeekPanel({
  peek,
  results,
  newTab,
}: {
  peek: Peek;
  results: Result[];
  newTab: boolean;
}) {
  const desktop = useIsDesktop();
  const { current } = peek;
  if (!current) return null;
  return desktop ? (
    <SidePanel current={current} peek={peek} newTab={newTab} />
  ) : (
    <Sheet current={current} peek={peek} results={results} newTab={newTab} />
  );
}

type ShellProps = { current: OpenPeek; peek: Peek; newTab: boolean };

/** Moves focus to the title and back to the top whenever a result is opened. */
function useTitleFocus(turn: number) {
  const title = useRef<HTMLHeadingElement>(null);
  const scroller = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (scroller.current) scroller.current.scrollTop = 0;
    title.current?.focus({ preventScroll: true });
  }, [turn]);
  return { title, scroller };
}

/**
 * Not modal: the results stay usable, so the page's own j/k/p keys keep
 * working (see useResultKeys). Only Escape is handled here.
 */
function SidePanel({ current, peek, newTab }: ShellProps) {
  const id = useId();
  const { title, scroller } = useTitleFocus(current.turn);
  const { close } = peek;
  const resultId = current.result.id;
  useEffect(() => {
    // The results just got narrower; keep the open one in view.
    document.querySelector("[data-peeked]")?.scrollIntoView?.({ block: "nearest" });
  }, [resultId]);
  useEffect(() => {
    // Capture runs before menus close themselves, so their Escape stays theirs.
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.isComposing || hasOpenOverlay()) return;
      const target = e.target as HTMLElement | null;
      if (target?.closest?.("input, textarea, select, [contenteditable=true]")) return;
      close();
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, [close]);
  return (
    <aside aria-labelledby={id} data-peek-panel className="w-[26rem] shrink-0 pt-14">
      <div
        ref={scroller}
        className="sticky top-20 max-h-[calc(100dvh-6rem)] overflow-y-auto overscroll-contain rounded-xl border border-line bg-surface"
      >
        <PeekContent id={id} title={title} current={current} peek={peek} newTab={newTab} />
      </div>
    </aside>
  );
}

/**
 * Modal, so the results behind it can't take focus. j/k step through them
 * here instead: the next result is shown, and nothing is read until p.
 */
function Sheet({ current, peek, results, newTab }: ShellProps & { results: Result[] }) {
  const id = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const d = dialog.current;
    if (d && !d.open) d.showModal();
    return () => d?.close();
  }, []);
  const { title, scroller } = useTitleFocus(current.turn);
  const onKeyDown = (e: ReactKeyboardEvent) => {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    if (e.key === "p" && !e.repeat) {
      e.preventDefault();
      peek.load(current.result);
    } else if (e.key === "j" || e.key === "k") {
      e.preventDefault();
      const i = results.findIndex((r) => r.id === current.result.id);
      const next = results[e.key === "j" ? i + 1 : i - 1];
      if (i >= 0 && next) peek.select(next);
    }
  };
  return (
    <dialog
      ref={dialog}
      aria-labelledby={id}
      data-peek-panel
      onKeyDown={onKeyDown}
      onCancel={(e) => {
        e.preventDefault();
        peek.close();
      }}
      onClick={(e) => {
        if (e.target === dialog.current) peek.close();
      }}
      className="mx-auto mt-auto mb-0 h-[85dvh] max-h-none w-full max-w-[44rem] overflow-hidden rounded-t-2xl border-t border-line bg-surface p-0 text-fg shadow-(--ze-shadow-lg) backdrop:bg-bg/80"
    >
      <div
        ref={scroller}
        className="h-full overflow-y-auto overscroll-contain pb-[env(safe-area-inset-bottom)]"
      >
        <PeekContent id={id} title={title} current={current} peek={peek} newTab={newTab} />
      </div>
    </dialog>
  );
}

const actionClass =
  "inline-flex min-h-9 items-center gap-1.5 rounded-lg border border-line px-3 text-sm font-medium text-fg-soft hover:border-line-strong hover:text-fg pointer-coarse:min-h-11";

function PeekContent({
  id,
  title,
  current,
  peek,
  newTab,
}: ShellProps & { id: string; title: React.Ref<HTMLHeadingElement> }) {
  const { result, status } = current;
  const article = status.kind === "ready" ? status.article : null;
  const date = article?.published ?? result.published;
  const published = date ? formatPublished(date) : "";
  return (
    <>
      <div className="sticky top-0 z-10 border-b border-line bg-surface px-5 pt-4 pb-3">
        <div className="flex items-start justify-between gap-3">
          <h2
            id={id}
            ref={title}
            tabIndex={-1}
            dir="auto"
            className="line-clamp-3 min-w-0 text-lg leading-snug font-semibold wrap-anywhere text-fg outline-none"
          >
            {result.title}
          </h2>
          <button
            type="button"
            onClick={peek.close}
            aria-label="Close Peek"
            className="-mt-2 -mr-3 grid size-11 shrink-0 cursor-pointer place-items-center rounded-lg text-muted hover:bg-hover hover:text-fg"
          >
            <X aria-hidden className="size-5" />
          </button>
        </div>
        <div className="mt-2 flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
          <p className="min-w-0 text-[0.8125rem] wrap-anywhere text-muted">
            {article?.host || result.host}
            {published && ` · ${published}`}
            <OpensIn url={result.url} className="block" />
          </p>
          <OutLink url={result.url} newTab={newTab} className={actionClass}>
            Open site
            <ExternalLink aria-hidden className="size-3.5" />
          </OutLink>
        </div>
      </div>
      {/* Outside the busy region, which may hold its announcements back. */}
      <p role="status" className="sr-only">
        {status.kind === "loading" ? "Reading the page…" : article ? "Page text loaded." : ""}
      </p>
      <div className="px-5 py-4" aria-busy={status.kind === "loading"}>
        {status.kind === "idle" && (
          <button type="button" onClick={() => peek.load(result)} className={actionClass}>
            Peek at this page
          </button>
        )}
        {status.kind === "loading" && (
          <p aria-hidden className="flex items-center gap-2 text-sm text-muted">
            <Loader2 className="size-4 animate-spin" /> Reading the page…
          </p>
        )}
        {status.kind === "failed" && (
          <div role="alert">
            <p className="font-medium text-fg">Can't show this page</p>
            <p className="mt-1 text-sm text-fg-soft">{status.message}</p>
            {status.retry && (
              <button
                type="button"
                onClick={() => peek.load(result)}
                className={`${actionClass} mt-4`}
              >
                <RotateCw aria-hidden className="size-3.5" /> Try again
              </button>
            )}
          </div>
        )}
        {article && (
          <>
            <PeekText blocks={withoutTitle(article.blocks, result.title)} newTab={newTab} />
            <p className="mt-6 border-t border-line pt-3 text-[0.8125rem] text-muted">
              {article.truncated && "This page is long, so only its beginning is shown. "}
              Text as the site sent it to your ze-search server, without your cookies.
            </p>
          </>
        )}
      </div>
    </>
  );
}

const plain = (s: string) => s.replace(/\s+/g, " ").trim().toLowerCase();

/** Drops a leading heading that repeats the title above it. */
function withoutTitle(blocks: PeekBlock[], title: string) {
  const first = blocks[0];
  if (first?.kind !== "heading") return blocks;
  const text = plain(first.spans.map((s) => s.text).join(""));
  // Search titles often add the site's name; a section heading may just share a word.
  const repeats = first.level === 1 ? plain(title).startsWith(text) : plain(title) === text;
  return repeats ? blocks.slice(1) : blocks;
}

const HEADINGS = ["h3", "h4", "h5", "h6"] as const;
const INDENT = ["", "ml-5", "ml-10", "ml-15"];

/** Renders typed blocks as React elements; page text is never treated as HTML. */
export function PeekText({ blocks, newTab }: { blocks: PeekBlock[]; newTab: boolean }) {
  const out: ReactNode[] = [];
  for (let i = 0; i < blocks.length; i++) {
    const block = blocks[i];
    const spans = <Spans spans={block.spans} newTab={newTab} />;
    if (block.kind === "item") {
      const start = i;
      while (blocks[i + 1]?.kind === "item") i++;
      out.push(
        <ul key={start} role="list" className="space-y-1.5">
          {blocks.slice(start, i + 1).map((item, n) => (
            <li
              key={n}
              dir="auto"
              className={`flex gap-2.5 ${INDENT[Math.min((item.level ?? 1) - 1, INDENT.length - 1)]}`}
            >
              <span
                aria-hidden={item.number === undefined}
                className="shrink-0 text-muted tabular-nums"
              >
                {item.number === undefined ? "•" : `${item.number}.`}
              </span>
              <span className="min-w-0 whitespace-pre-line">
                <Spans spans={item.spans} newTab={newTab} />
              </span>
            </li>
          ))}
        </ul>,
      );
    } else if (block.kind === "heading") {
      const level = Math.min(Math.max(block.level ?? 1, 1), HEADINGS.length);
      const Heading = HEADINGS[level - 1];
      out.push(
        <Heading
          key={i}
          dir="auto"
          className={`pt-2 font-semibold text-fg ${level <= 2 ? "text-[1.0625rem] leading-snug" : ""}`}
        >
          {spans}
        </Heading>,
      );
    } else if (block.kind === "code") {
      out.push(
        <pre
          key={i}
          className="overflow-x-auto rounded-lg border border-line bg-raised px-3 py-2.5 font-mono text-[0.8125rem] leading-relaxed text-fg"
        >
          <code>{spans}</code>
        </pre>,
      );
    } else if (block.kind === "quote") {
      out.push(
        <blockquote
          key={i}
          dir="auto"
          className="border-s-2 border-line-strong ps-3 whitespace-pre-line text-muted"
        >
          {spans}
        </blockquote>,
      );
    } else {
      out.push(
        <p key={i} dir="auto" className="whitespace-pre-line">
          {spans}
        </p>,
      );
    }
  }
  return (
    <div data-peek-text className="space-y-3.5 leading-relaxed wrap-anywhere text-fg-soft">
      {out}
    </div>
  );
}

function Spans({ spans, newTab }: { spans: PeekSpan[]; newTab: boolean }) {
  return spans.map((span, i) =>
    // The server only sends http(s) links; check again where it matters.
    span.href && /^https?:\/\//i.test(span.href) ? (
      <OutLink
        key={i}
        url={span.href}
        newTab={newTab}
        className="text-link underline decoration-1 underline-offset-[3px]"
      >
        {span.text}
      </OutLink>
    ) : (
      <span key={i}>{span.text}</span>
    ),
  );
}
