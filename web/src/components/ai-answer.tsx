import { Link } from "@tanstack/react-router";
import { ArrowUp, BookOpen, ChevronDown, RotateCw, Sparkles, Square } from "lucide-react";
import { useId, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import type { AIAnswerMeta, AISource } from "../gen/api";
import {
  MAX_QUESTION_CHARS,
  parseMarkdown,
  sourcesChanged,
  useAIAnswer,
  useAIFollowUps,
  type Block,
  type FollowUpTurn,
  type Inline,
} from "../lib/ai";
import type { SearchParams } from "../lib/api";
import { Favicon } from "./favicon";
import { OutLink } from "./out-link";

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
  readPages = false,
}: {
  params: SearchParams;
  ready: boolean;
  favicons: boolean;
  newTab: boolean;
  model: string;
  evidence: string | undefined;
  /** The owner turned on "Read pages for deeper answers". */
  readPages?: boolean;
}) {
  const { state, retry, stop, deepen } = useAIAnswer(params, ready, model, evidence);
  const followUps = useAIFollowUps(params, model, evidence, state);
  const [expanded, setExpanded] = useState(false);
  const bodyRef = useRef<HTMLDivElement>(null);
  const sectionRef = useRef<HTMLElement>(null);
  const [overflows, setOverflows] = useState(false);

  const meta = state.status === "waiting" ? undefined : state.meta;
  const sources = meta?.sources ?? [];
  const text = state.status === "waiting" ? "" : state.text;
  const blocks = useMemo(() => parseMarkdown(text, sources.length), [text, sources.length]);
  const busy = state.status === "waiting" || state.status === "streaming" || followUps.streaming;
  const message = state.status === "error" ? state.message : "";
  const lastTurn = followUps.turns.at(-1);
  const pages = state.status === "streaming" || state.status === "done" ? state : undefined;
  const reading = pages?.reading;
  // Go deeper replaces the first answer, so it's offered before any follow-up.
  const canDeepen =
    readPages &&
    state.status === "done" &&
    !state.read &&
    !state.unreadable &&
    followUps.turns.length === 0;

  useLayoutEffect(() => {
    const el = bodyRef.current;
    if (!el) return;
    const measure = () => setOverflows(el.scrollHeight > el.clientHeight + 2);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    if (el.firstElementChild) observer.observe(el.firstElementChild);
    return () => observer.disconnect();
  }, [text, expanded, state.status, message, followUps.turns]);

  return (
    <section
      ref={sectionRef}
      tabIndex={-1}
      aria-label="AI answer"
      aria-busy={busy}
      className="mb-6 min-w-0 rounded-2xl border border-line bg-surface px-5 pt-4 pb-3 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-link"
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
          {(state.status === "streaming" || followUps.streaming) && (
            <PanelButton
              onClick={followUps.streaming ? followUps.stop : stop}
              label="Stop generating"
            >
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
        ) : reading !== undefined ? (
          <AnswerSkeleton
            label={
              reading ? `Reading ${reading} page${reading === 1 ? "" : "s"}…` : "Reading pages…"
            }
          />
        ) : (
          // Announce only completion/errors, not every streamed token.
          <div className="space-y-2.5" aria-live="off">
            <MarkdownBlocks blocks={blocks} sources={sources} newTab={newTab} />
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
            {pages?.deepError && (
              <p role="alert" className="text-[0.8rem] text-danger">
                Couldn't go deeper: {pages.deepError}
              </p>
            )}
            {pages?.unreadable && (
              <p className="text-[0.8rem] text-muted">
                Couldn't read the pages. This answer is from search snippets.
              </p>
            )}
            {followUps.turns.map((turn, i) => (
              <FollowUp
                key={i}
                turn={turn}
                first={meta}
                newTab={newTab}
                onRetry={i === followUps.turns.length - 1 ? followUps.retry : undefined}
              />
            ))}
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
        {lastTurn
          ? lastTurn.status === "done"
            ? "Follow-up answer ready."
            : ""
          : state.status === "done"
            ? state.unreadable
              ? "Couldn't read the pages."
              : "AI answer ready."
            : ""}
      </p>

      {/* 44px on touch from the first render, so Go deeper's touch target
          fits the row without overlapping the follow-up field. */}
      <div className="mt-1 flex h-9 items-center gap-3 pointer-coarse:h-11">
        {!busy && (overflows || expanded) && (
          <button
            type="button"
            onClick={() => setExpanded((v) => !v)}
            aria-expanded={expanded}
            className="inline-flex h-9 shrink-0 items-center gap-1 rounded-lg px-1 text-sm font-medium whitespace-nowrap text-link hover:underline"
          >
            {expanded ? "Show less" : "Show more"}
            <ChevronDown
              aria-hidden
              className={`size-4 transition-transform ${expanded ? "rotate-180" : ""}`}
            />
          </button>
        )}
        {canDeepen && (
          <button
            type="button"
            onClick={() => {
              setExpanded(true);
              deepen();
              // The button disappears while reading: keep focus in the
              // panel (next to Stop) rather than dropping it to the page.
              sectionRef.current?.focus({ preventScroll: true });
            }}
            className="inline-flex h-8 shrink-0 items-center gap-1.5 rounded-lg border border-line px-2.5 text-sm whitespace-nowrap text-fg-soft hover:border-line-strong hover:text-fg pointer-coarse:min-h-11"
          >
            <BookOpen aria-hidden className="size-3.5 text-accent" /> Go deeper
          </button>
        )}
        <span
          className={`ml-auto truncate text-[0.72rem] text-muted ${canDeepen ? "hidden sm:inline" : ""}`}
        >
          AI can be wrong. Check the sources.
        </span>
      </div>

      {/* Reserved from the first render, like the body, so the field
          appearing when the answer finishes doesn't move the results. */}
      <div className="mb-2 flex h-9 min-w-0 items-center pointer-coarse:h-11">
        {state.status === "done" &&
          (followUps.limitReached ? (
            <p className="text-[0.8rem] leading-4 text-muted">
              Follow-up limit reached. Start a new search to continue.
            </p>
          ) : (
            <FollowUpField
              busy={followUps.streaming}
              onAsk={(q) => {
                setExpanded(true);
                followUps.ask(q);
              }}
            />
          ))}
      </div>

      <AnswerSources sources={sources} read={pages?.read} favicons={favicons} newTab={newTab} />
    </section>
  );
}

function FollowUp({
  turn,
  first,
  newTab,
  onRetry,
}: {
  turn: FollowUpTurn;
  first: AIAnswerMeta | undefined;
  newTab: boolean;
  onRetry?: () => void;
}) {
  // After the server's search cache expired, the sources may have changed:
  // cite against this turn's own list and say so.
  const changed = sourcesChanged(first, turn.meta);
  const sources = (changed ? turn.meta?.sources : first?.sources) ?? [];
  const blocks = useMemo(
    () => parseMarkdown(turn.text, sources.length),
    [turn.text, sources.length],
  );
  return (
    <div className="space-y-2.5 border-t border-line pt-3">
      <p className="text-[0.875rem] leading-5 text-muted">{turn.question}</p>
      {changed && (
        <p className="text-[0.8rem] text-muted">
          The search results changed. Citations below refer to the updated list.
        </p>
      )}
      <MarkdownBlocks blocks={blocks} sources={sources} newTab={newTab} />
      {turn.status === "streaming" && turn.text === "" && (
        <p className="text-[0.8rem] text-muted">Thinking…</p>
      )}
      {turn.status === "streaming" && turn.text !== "" && (
        <span
          aria-hidden
          className="ml-0.5 inline-block h-4 w-1.5 animate-pulse rounded-sm bg-muted align-[-2px]"
        />
      )}
      {turn.status === "error" && (
        <div className="flex flex-wrap items-center gap-x-2">
          {/* A Stop the owner chose is not an alert; failures are. */}
          {turn.message === "Stopped." ? (
            <p className="text-sm text-muted">{turn.message}</p>
          ) : (
            <p role="alert" className="text-sm text-danger">
              {turn.message}
            </p>
          )}
          {onRetry && (
            <PanelButton onClick={onRetry} label="Try this follow-up again" touch>
              <RotateCw aria-hidden className="size-3.5" /> Retry
            </PanelButton>
          )}
        </div>
      )}
      {turn.status === "done" && (
        <Link
          to="/search"
          search={{ q: turn.question, ai: "1" }}
          className="inline-flex h-7 items-center text-[0.8rem] text-link hover:underline pointer-coarse:h-11"
        >
          Search for this instead
        </Link>
      )}
    </div>
  );
}

function FollowUpField({ busy, onAsk }: { busy: boolean; onAsk: (q: string) => void }) {
  const [value, setValue] = useState("");
  const empty = value.trim() === "";
  return (
    // Never focused automatically: "/" keeps focusing the main search box.
    <form
      className="flex min-w-0 flex-1 items-center gap-1.5"
      onSubmit={(e) => {
        e.preventDefault();
        if (busy || empty) return; // one follow-up at a time
        onAsk(value);
        setValue("");
      }}
    >
      <input
        type="text"
        value={value}
        onChange={(e) => setValue(e.target.value)}
        maxLength={MAX_QUESTION_CHARS}
        placeholder="Ask a follow-up"
        aria-label="Ask a follow-up"
        enterKeyHint="send"
        autoComplete="off"
        className="h-9 min-w-0 flex-1 rounded-lg border border-line bg-bg px-3 text-base text-fg placeholder:text-muted focus-visible:border-link sm:text-sm pointer-coarse:h-11"
      />
      <button
        type="submit"
        aria-label="Send follow-up"
        disabled={busy || empty}
        className="grid size-9 shrink-0 place-items-center rounded-lg text-link hover:bg-hover disabled:text-muted disabled:opacity-60 pointer-coarse:size-11"
      >
        <ArrowUp aria-hidden className="size-4" />
      </button>
    </form>
  );
}

function MarkdownBlocks({
  blocks,
  sources,
  newTab,
}: {
  blocks: Block[];
  sources: AISource[];
  newTab: boolean;
}) {
  return blocks.map((b, i) =>
    b.t === "p" ? (
      <p key={i}>{renderInline(b.parts, sources, newTab)}</p>
    ) : (
      <List key={i} ordered={b.t === "ol"}>
        {b.items.map((it, j) => (
          <li key={j}>{renderInline(it, sources, newTab)}</li>
        ))}
      </List>
    ),
  );
}

function AnswerSources({
  sources,
  read = [],
  favicons,
  newTab,
}: {
  sources: AISource[];
  /** Source numbers whose page text the answer was given. */
  read?: number[];
  favicons: boolean;
  newTab: boolean;
}) {
  const [expanded, setExpanded] = useState(false);
  const overflowId = useId();
  const remaining = sources.length - 3;
  const link = (source: AISource) => (
    <OutLink
      key={source.n}
      url={source.url}
      newTab={newTab}
      title={source.title}
      className="group inline-flex h-11 min-w-0 items-center rounded-md outline-none sm:h-[1.9375rem]"
    >
      <span className="inline-flex h-8 min-w-0 w-full items-center gap-1.5 rounded-md border border-line px-1.5 text-[0.75rem] text-fg-soft group-hover:border-line-strong group-hover:text-fg group-focus-visible:outline-2 group-focus-visible:outline-offset-2 group-focus-visible:outline-link sm:h-7">
        {/* Read sources get a tinted number: a mark that costs no width. */}
        <span
          className={`shrink-0 font-mono ${read.includes(source.n) ? "rounded-sm bg-link/15 px-1 font-medium text-link" : "text-muted"}`}
        >
          {source.n}
        </span>
        <Favicon host={source.host} enabled={favicons} size="sm" />
        <span className="min-w-0 truncate">{source.host}</span>
        {read.includes(source.n) && <span className="sr-only">(page read)</span>}
      </span>
    </OutLink>
  );
  return (
    <footer className="min-w-0 border-t border-line pt-2">
      {/* Reserve the mobile disclosure row even before sources arrive. The
          desktop control has a fixed width so its label never moves the chips. */}
      <div className="grid min-w-0 grid-cols-1 grid-rows-[2.75rem_2.75rem] gap-x-3 sm:grid-cols-[minmax(0,1fr)_10rem] sm:grid-rows-[1.9375rem]">
        {sources.length === 0 ? (
          <span aria-hidden className="h-11 sm:h-[1.9375rem]" />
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
  touch,
  children,
}: {
  onClick: () => void;
  label: string;
  /** Outside the fixed-height header, grow to a 44px target on touch. */
  touch?: boolean;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-label={label}
      className={`inline-flex h-7 shrink-0 items-center gap-1.5 rounded-md px-2 text-[0.8rem] whitespace-nowrap text-muted hover:bg-hover hover:text-fg ${touch ? "pointer-coarse:h-11" : ""}`}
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
          <OutLink
            key={i}
            url={s.url}
            newTab={newTab}
            title={`${s.title} (${s.host})`}
            className="mx-px inline-grid h-[1.15rem] min-w-[1.15rem] place-items-center rounded bg-raised px-1 align-[1px] font-mono text-[0.68rem] font-medium text-muted no-underline hover:bg-link hover:text-surface"
          >
            {p.n}
          </OutLink>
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
