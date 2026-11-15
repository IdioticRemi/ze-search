import { ChevronDown, RotateCw, Sparkles, Square } from "lucide-react";
import { useId, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import type { AISource } from "../gen/api";
import { parseMarkdown, useAIAnswer, type Inline } from "../lib/ai";
import type { SearchParams } from "../lib/api";
import { linkProps } from "../lib/links";
import { Favicon } from "./favicon";

/**
 * AI answer panel. It reserves a fixed height from the first render (before
 * results arrive) and keeps it while streaming, so results below don't jump;
 * long answers stay collapsed behind "Show more". The request only starts
 * once `ready` (search results loaded), so results always come first.
 */
export function AIAnswer({
  params,
  ready,
  favicons,
  newTab,
  model,
  evidence,
}: {
  params: SearchParams;
  ready: boolean;
  favicons: boolean;
  newTab: boolean;
  model: string;
  evidence: string | undefined;
}) {
  const { state, retry, stop } = useAIAnswer(params, ready, model, evidence);
  const [expanded, setExpanded] = useState(false);
  const bodyRef = useRef<HTMLDivElement>(null);
  const [overflows, setOverflows] = useState(false);

  const meta = state.status === "waiting" ? undefined : state.meta;
  const sources = meta?.sources ?? [];
  const text = state.status === "waiting" ? "" : state.text;
  const blocks = useMemo(() => parseMarkdown(text, sources.length), [text, sources.length]);
  const busy = state.status === "waiting" || state.status === "streaming";
  const message = state.status === "error" ? state.message : "";

  useLayoutEffect(() => {
    const el = bodyRef.current;
    if (!el) return;
    const measure = () => setOverflows(el.scrollHeight > el.clientHeight + 2);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    if (el.firstElementChild) observer.observe(el.firstElementChild);
    return () => observer.disconnect();
  }, [text, expanded, state.status, message]);

  return (
    <section
      aria-label="AI answer"
      aria-busy={busy}
      className="mb-6 min-w-0 rounded-2xl border border-line bg-surface px-5 pt-4 pb-3"
    >
      <header className="mb-2 flex h-7 min-w-0 items-center gap-2 text-[0.8125rem]">
        <Sparkles
          aria-hidden
          className={`size-4 shrink-0 text-accent ${busy ? "animate-pulse" : ""}`}
        />
        <span className="shrink-0 font-medium whitespace-nowrap text-fg">AI answer</span>
        {meta?.model && (
          <span className="min-w-0 truncate font-mono text-[0.75rem] text-muted">{meta.model}</span>
        )}
        <span className="ml-auto flex h-7 shrink-0 items-center gap-1">
          {state.status === "streaming" && (
            <PanelButton onClick={stop} label="Stop generating">
              <Square aria-hidden className="size-3 fill-current" /> Stop
            </PanelButton>
          )}
          {state.status === "error" && (
            <PanelButton onClick={retry} label="Try again">
              <RotateCw aria-hidden className="size-3.5" /> Retry
            </PanelButton>
          )}
        </span>
      </header>

      {/* Every row below has a fixed height in the collapsed state, so the
          panel's footprint never changes on its own (no layout shift for the
          results below). Only the user expanding it changes its height. */}
      <div
        ref={bodyRef}
        className={[
          "relative overflow-hidden text-[0.97rem] leading-[1.6rem] text-fg-soft",
          expanded ? "min-h-[10.5rem]" : "h-[10.5rem]",
        ].join(" ")}
      >
        {state.status === "waiting" ? (
          <AnswerSkeleton label={ready ? "Thinking…" : "Waiting for results…"} />
        ) : (
          // Announce only completion/errors, not every streamed token.
          <div className="space-y-2.5" aria-live="off">
            {blocks.map((b, i) =>
              b.t === "p" ? (
                <p key={i}>{renderInline(b.parts, sources, newTab)}</p>
              ) : (
                <List key={i} ordered={b.t === "ol"}>
                  {b.items.map((it, j) => (
                    <li key={j}>{renderInline(it, sources, newTab)}</li>
                  ))}
                </List>
              ),
            )}
            {state.status === "streaming" && (
              <span
                aria-hidden
                className="ml-0.5 inline-block h-4 w-1.5 animate-pulse rounded-sm bg-muted align-[-2px]"
              />
            )}
            {state.status === "error" && (
              <p role="alert" className="text-sm text-danger">
                {state.message}
              </p>
            )}
          </div>
        )}
        {!expanded && overflows && (
          <div
            aria-hidden
            className="pointer-events-none absolute inset-x-0 bottom-0 h-12 bg-linear-to-t from-surface"
          />
        )}
      </div>
      <p className="sr-only" role="status">
        {state.status === "done" ? "AI answer ready." : ""}
      </p>

      <div className="mt-1 flex h-9 items-center gap-3">
        {!busy && (overflows || expanded) && (
          <button
            type="button"
            onClick={() => setExpanded((v) => !v)}
            aria-expanded={expanded}
            className="inline-flex h-9 items-center gap-1 rounded-lg px-1 text-sm font-medium text-link hover:underline"
          >
            {expanded ? "Show less" : "Show more"}
            <ChevronDown
              aria-hidden
              className={`size-4 transition-transform ${expanded ? "rotate-180" : ""}`}
            />
          </button>
        )}
        <span className="ml-auto truncate text-[0.72rem] text-muted">
          AI can be wrong. Check the sources.
        </span>
      </div>

      <AnswerSources sources={sources} favicons={favicons} newTab={newTab} />
    </section>
  );
}

function AnswerSources({
  sources,
  favicons,
  newTab,
}: {
  sources: AISource[];
  favicons: boolean;
  newTab: boolean;
}) {
  const [expanded, setExpanded] = useState(false);
  const overflowId = useId();
  const remaining = sources.length - 3;
  const link = (source: AISource) => (
    <a
      key={source.n}
      href={source.url}
      {...linkProps(newTab)}
      title={source.title}
      className="group inline-flex h-11 min-w-0 items-center rounded-md outline-none sm:h-[1.9375rem]"
    >
      <span className="inline-flex h-8 min-w-0 w-full items-center gap-1.5 rounded-md border border-line px-1.5 text-[0.75rem] text-fg-soft group-hover:border-line-strong group-hover:text-fg group-focus-visible:outline-2 group-focus-visible:outline-offset-2 group-focus-visible:outline-link sm:h-7">
        <span className="shrink-0 font-mono text-muted">{source.n}</span>
        <Favicon host={source.host} enabled={favicons} size="sm" />
        <span className="min-w-0 truncate">{source.host}</span>
      </span>
    </a>
  );
  return (
    <footer className="min-w-0 border-t border-line pt-2">
      {/* Reserve the mobile disclosure row even before sources arrive. The
          desktop control has a fixed width so its label never moves the chips. */}
      <div className="grid min-w-0 grid-cols-1 grid-rows-[2.75rem_2.75rem] gap-x-3 sm:grid-cols-[minmax(0,1fr)_10rem] sm:grid-rows-[1.9375rem]">
        {sources.length === 0 ? (
          <span className="flex h-11 items-center text-[0.75rem] text-muted sm:h-[1.9375rem]">
            Sources appear here
          </span>
        ) : (
          <div className="grid min-w-0 grid-cols-3 gap-1.5">{sources.slice(0, 3).map(link)}</div>
        )}
        {remaining > 0 && (
          <button
            type="button"
            aria-expanded={expanded}
            aria-controls={overflowId}
            onClick={() => setExpanded((value) => !value)}
            className="inline-flex h-11 min-w-0 w-40 max-w-full items-center justify-self-start gap-1 rounded-md px-2 text-[0.75rem] font-medium whitespace-nowrap text-link hover:underline sm:h-[1.9375rem]"
          >
            {expanded
              ? "Show fewer sources"
              : `and ${remaining} other source${remaining === 1 ? "" : "s"}`}
            <ChevronDown
              aria-hidden
              className={`size-3.5 shrink-0 motion-safe:transition-transform ${expanded ? "rotate-180" : ""}`}
            />
          </button>
        )}
        <div id={overflowId} hidden={!expanded || remaining <= 0} className="min-w-0">
          <div className="grid min-w-0 grid-cols-3 gap-1.5 pt-1.5">
            {sources.slice(3).map(link)}
          </div>
        </div>
      </div>
    </footer>
  );
}

function PanelButton({
  onClick,
  label,
  children,
}: {
  onClick: () => void;
  label: string;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-label={label}
      className="inline-flex h-7 shrink-0 items-center gap-1.5 rounded-md px-2 text-[0.8rem] whitespace-nowrap text-muted hover:bg-hover hover:text-fg"
    >
      {children}
    </button>
  );
}

function List({ ordered, children }: { ordered: boolean; children: ReactNode }) {
  return ordered ? (
    <ol className="list-decimal space-y-1 pl-5">{children}</ol>
  ) : (
    <ul className="list-disc space-y-1 pl-5">{children}</ul>
  );
}

function renderInline(parts: Inline[], sources: AISource[], newTab: boolean): ReactNode[] {
  return parts.map((p, i) => {
    switch (p.t) {
      case "b":
        return (
          <strong key={i} className="font-semibold text-fg">
            {p.v}
          </strong>
        );
      case "i":
        return <em key={i}>{p.v}</em>;
      case "code":
        return (
          <code key={i} className="rounded bg-raised px-1 py-0.5 font-mono text-[0.85em]">
            {p.v}
          </code>
        );
      case "cite": {
        const s = sources[p.n - 1];
        return (
          <a
            key={i}
            href={s.url}
            {...linkProps(newTab)}
            title={`${s.title} (${s.host})`}
            className="mx-px inline-grid h-[1.15rem] min-w-[1.15rem] place-items-center rounded bg-raised px-1 align-[1px] font-mono text-[0.68rem] font-medium text-muted no-underline hover:bg-link hover:text-surface"
          >
            {p.n}
          </a>
        );
      }
      default:
        return <span key={i}>{p.v}</span>;
    }
  });
}

function AnswerSkeleton({ label }: { label: string }) {
  return (
    <div aria-label={label} role="status" className="space-y-2.5 pt-1">
      <div className="h-3.5 w-[92%] animate-pulse rounded bg-raised" />
      <div className="h-3.5 w-[85%] animate-pulse rounded bg-raised" />
      <div className="h-3.5 w-[64%] animate-pulse rounded bg-raised" />
      <p className="pt-1 text-[0.8rem] text-muted">{label}</p>
    </div>
  );
}
