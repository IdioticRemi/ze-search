import { Link } from "@tanstack/react-router";
import {
  AlertTriangle,
  ArrowLeft,
  ArrowRight,
  BookOpenText,
  Check,
  Copy,
  RotateCw,
} from "lucide-react";
import { useEffect, useId, useState, type ReactNode } from "react";
import type { Answer, Degraded, Infobox, Rates, Result } from "../gen/api";
import { MetadataDetail, ResultMetadata } from "./result-metadata";
import { SaveToggle } from "./save-toggle";
import { OpensIn, OutLink } from "./out-link";
import { formatPublished, highlight } from "../lib/format";
import type { InstantAnswer, InstantContext } from "../lib/instant";
import { convert, describeQuery, type CurrencyQuery } from "../lib/instant/currency";
import type { SearchLanguage } from "../lib/languages";
import type { VerticalId } from "../lib/verticals";
import { PROVIDER_LABELS, providerLabel, sourceSummary } from "../lib/sources";

export function ResultItem({
  result,
  query,
  favicons,
  newTab,
  news = false,
  restricted = false,
  peeked = false,
  onPeek,
}: {
  result: Result;
  query: string;
  favicons: boolean;
  newTab: boolean;
  news?: boolean;
  restricted?: boolean;
  /** This result is open in Peek. */
  peeked?: boolean;
  onPeek?: (result: Result) => void;
}) {
  const [showSources, setShowSources] = useState(false);
  const sourcesId = useId();
  const published = result.published ? formatPublished(result.published) : "";
  const path = result.displayUrl.startsWith(result.host)
    ? result.displayUrl.slice(result.host.length)
    : "";
  const sources = sourceSummary(result);

  return (
    <article
      data-result
      data-peeked={peeked || undefined}
      className={[
        peeked ? "bg-hover" : "",
        "group/result relative -mx-3 rounded-xl px-3 py-2.5 transition-colors",
        "max-sm:pt-3.5 max-sm:pb-1.5 pointer-coarse:pt-3.5 pointer-coarse:pb-1.5",
        "hover:bg-hover has-[[data-result-link]:focus-visible]:bg-hover",
        // Keyboard selection rail (j/k or Tab).
        "before:absolute before:inset-y-3 before:left-0 before:w-0.5 before:rounded-full before:bg-accent before:opacity-0",
        "has-[[data-result-link]:focus-visible]:before:opacity-100",
      ].join(" ")}
    >
      {/* Metadata + title form the click target; the snippet stays selectable. */}
      <div className="relative">
        <div className="mb-1">
          <ResultMetadata
            result={result}
            favicons={favicons}
            publisher={news ? result.publisher : undefined}
            restricted={restricted}
            restrictedAfterDetails={news}
            details={
              news
                ? published && <MetadataDetail>{published}</MetadataDetail>
                : path && (
                    <span
                      className={`${result.paywallCheck || restricted ? "min-w-0" : "min-w-[min(4rem,100%)]"} flex-1 truncate text-muted`}
                    >
                      {path}
                    </span>
                  )
            }
            actions={
              <>
                {sources && (
                  <SourcesButton
                    count={sources.count}
                    expanded={showSources}
                    controls={sourcesId}
                    onToggle={() => setShowSources((v) => !v)}
                  />
                )}
                {onPeek && (
                  <button
                    type="button"
                    data-peek
                    aria-expanded={peeked}
                    aria-label={`Peek at ${result.title}`}
                    title="Peek (p)"
                    onClick={() => onPeek(result)}
                    className={`relative z-10 grid size-6 shrink-0 cursor-pointer place-items-center rounded-md hover:bg-raised max-sm:size-11 pointer-coarse:size-11 ${peeked ? "text-link" : "text-muted hover:text-fg"}`}
                  >
                    <BookOpenText aria-hidden className="size-4" />
                  </button>
                )}
                <SaveToggle result={result} kind={news ? "news" : "web"} />
              </>
            }
          />
        </div>
        <h2 className="text-[1.125rem] leading-[1.5625rem] font-medium text-pretty sm:text-[1.25rem] sm:leading-[1.6875rem]">
          <OutLink
            url={result.url}
            newTab={newTab}
            data-result-link
            className="text-link decoration-1 underline-offset-[3px] visited:text-visited group-hover/result:underline focus-visible:underline focus-visible:outline-none after:absolute after:inset-0"
          >
            {result.title}
          </OutLink>
        </h2>
      </div>
      <OpensIn url={result.url} className="mt-0.5 block text-[0.8125rem]" />
      {showSources && sources && (
        <p id={sourcesId} className="mt-1 font-mono text-[0.75rem] text-muted">
          via {sources.text}
        </p>
      )}
      {(result.snippet || (!news && published)) && (
        <p className="mt-1 line-clamp-3 text-base leading-[1.5625rem] text-fg-soft">
          {!news && published && <span className="text-muted">{published} — </span>}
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
    </article>
  );
}

export function SourcesButton(props: {
  count: number;
  expanded: boolean;
  controls: string;
  onToggle: () => void;
}) {
  return (
    <button
      type="button"
      aria-expanded={props.expanded}
      aria-controls={props.controls}
      onClick={props.onToggle}
      className="relative z-10 min-h-6 shrink-0 rounded-md px-1.5 py-0.5 text-[0.75rem] text-muted hover:bg-raised hover:text-fg max-sm:min-h-11 max-sm:min-w-11 pointer-coarse:min-h-11 pointer-coarse:min-w-11"
    >
      {`${props.count} sources`}
    </button>
  );
}

export function ResultSkeleton() {
  return (
    <div className="flex flex-col gap-(--ze-result-gap) py-2.5" aria-hidden>
      {Array.from({ length: 6 }, (_, i) => (
        <div key={i} className="animate-pulse">
          <div className="mb-2 flex items-center gap-2">
            <div className="size-5 rounded-md bg-raised" />
            <div className="h-3 w-40 rounded bg-raised" />
          </div>
          <div className="mb-2.5 h-5 w-[min(30rem,85%)] rounded bg-raised" />
          <div className="mb-2 h-3.5 w-full rounded bg-raised" />
          <div className="h-3.5 w-2/3 rounded bg-raised" />
        </div>
      ))}
    </div>
  );
}

/** Shared by upstream answers and instant answers, so both read as one kind of card. */
const ANSWER_CARD = "rounded-xl border border-line bg-surface px-5 py-4";

export function AnswerCard({ answers }: { answers: Answer[] }) {
  return (
    <section aria-label="Answer" className={ANSWER_CARD}>
      {answers.map((a, i) => (
        <p key={i} className="text-[1.15rem] font-medium break-words text-fg">
          {a.url ? (
            <OutLink url={a.url} newTab={false} className="hover:underline">
              {a.text}
            </OutLink>
          ) : (
            a.text
          )}
        </p>
      ))}
    </section>
  );
}

/**
 * An answer computed in the browser. Rendered from the first paint with its
 * final size, so results arriving below it never move it.
 */
export function InstantAnswerCard({ answer }: { answer: InstantAnswer }) {
  return (
    <AnswerShell
      input={answer.input}
      detail={answer.detail}
      copy={answer.copy}
      currency={answer.kind === "currency"}
    >
      {answer.result}
    </AnswerShell>
  );
}

function AnswerShell({
  input,
  detail,
  copy,
  busy,
  currency = false,
  children,
}: {
  input: string;
  detail?: ReactNode;
  copy?: string;
  busy?: boolean;
  currency?: boolean;
  children: ReactNode;
}) {
  return (
    <section
      aria-label="Instant answer"
      aria-busy={busy}
      className={`${ANSWER_CARD} relative flex items-start gap-3`}
    >
      <div className="min-w-0 flex-1">
        <p className={`text-sm break-words text-muted ${currency ? "pr-20" : ""}`}>{input} =</p>
        <p
          className={`mt-0.5 text-[1.625rem] leading-9 font-semibold break-words text-fg tabular-nums ${currency ? "min-h-10 overflow-x-auto pr-20 whitespace-nowrap" : ""}`}
        >
          {children}
        </p>
        {detail && (
          <p className={`mt-0.5 text-sm text-fg-soft ${currency ? "min-h-10 sm:min-h-5" : ""}`}>
            {detail}
          </p>
        )}
      </div>
      {copy !== undefined &&
        (currency ? (
          <div className="absolute top-4 right-5">
            <CopyButton text={copy} />
          </div>
        ) : (
          <CopyButton text={copy} />
        ))}
    </section>
  );
}

/**
 * A currency conversion. The query's shape is known from the first paint, so
 * the card keeps one height while rates load (skeleton), fail, or arrive.
 */
export function CurrencyAnswerCard({
  query,
  rates,
  failed,
  ctx,
}: {
  query: CurrencyQuery;
  rates?: Rates;
  failed: boolean;
  ctx: InstantContext;
}) {
  const input = describeQuery(query, ctx.locale);
  const note = (text: string) => (
    <span className="block text-sm leading-5 font-normal whitespace-normal text-fg-soft">
      {text}
    </span>
  );
  if (rates) {
    const c = convert(query, rates, ctx);
    if (c.ok) return <InstantAnswerCard answer={c.answer} />;
    return (
      <AnswerShell currency input={input} detail="The ECB publishes rates for about 30 currencies.">
        {note("missing" in c ? `No ECB rate for ${c.missing}` : c.error)}
      </AnswerShell>
    );
  }
  if (failed) {
    return (
      <AnswerShell
        currency
        input={input}
        detail="Rates come from the European Central Bank once a day."
      >
        {note("Exchange rates are unavailable right now.")}
      </AnswerShell>
    );
  }
  return (
    <AnswerShell
      currency
      input={input}
      busy
      detail={
        <span className="inline-block h-3.5 w-72 max-w-full animate-pulse rounded bg-raised align-middle" />
      }
    >
      <span className="inline-block h-7 w-40 animate-pulse rounded bg-raised align-middle" />
    </AnswerShell>
  );
}

/** The Clipboard API only exists in secure contexts; a plain-http tailnet host needs the old way. */
async function copyText(text: string): Promise<void> {
  if (navigator.clipboard) return navigator.clipboard.writeText(text);
  const area = document.createElement("textarea");
  area.value = text;
  area.className = "fixed top-0 left-0 opacity-0";
  document.body.append(area);
  area.select();
  const ok = document.execCommand("copy");
  area.remove();
  if (!ok) throw new Error("copy failed");
}

export function CopyButton({ text }: { text: string }) {
  const [state, setState] = useState<"idle" | "copied" | "failed">("idle");
  useEffect(() => {
    if (state === "idle") return;
    const t = setTimeout(() => setState("idle"), 1500);
    return () => clearTimeout(t);
  }, [state]);
  return (
    <button
      type="button"
      onClick={() =>
        copyText(text).then(
          () => setState("copied"),
          () => setState("failed"),
        )
      }
      className="-mr-2 inline-flex h-8 shrink-0 items-center gap-1.5 rounded-lg px-2.5 text-sm text-fg-soft hover:bg-raised hover:text-fg pointer-coarse:min-h-11"
    >
      {state === "copied" ? (
        <Check aria-hidden className="size-3.5" />
      ) : (
        <Copy aria-hidden className="size-3.5" />
      )}
      <span aria-live="polite">
        {state === "copied" ? "Copied" : state === "failed" ? "Couldn't copy" : "Copy"}
      </span>
    </button>
  );
}

/** Facts shown on wide screens before "Show more". */
const FACTS_PREVIEW = 6;

export function InfoboxCard({
  box,
  newTab,
  compact = false,
}: {
  box: Infobox;
  newTab: boolean;
  compact?: boolean;
}) {
  const [expanded, setExpanded] = useState(false);
  const [photoFailed, setPhotoFailed] = useState(false);
  const contentId = useId();
  const allFacts = box.facts ?? [];
  const facts = expanded ? allFacts : compact ? [] : allFacts.slice(0, FACTS_PREVIEW);
  const photo = box.image && !photoFailed && (
    <InfoboxPhoto
      src={box.image}
      title={box.title}
      page={box.url}
      newTab={newTab}
      compact={compact}
      onError={() => setPhotoFailed(true)}
    />
  );
  // No toggle when there is nothing more to show (short text, no links or
  // facts). A photo narrows the compact summary, so less text fits.
  const hasMore = compact
    ? box.content.length > (photo ? 48 : 120) || !!box.links?.length || allFacts.length > 0
    : allFacts.length > FACTS_PREVIEW;
  const toggle = hasMore && (
    <button
      type="button"
      aria-expanded={expanded}
      aria-controls={contentId}
      onClick={() => setExpanded((v) => !v)}
      className="mt-1 min-h-6 text-sm font-medium text-link hover:underline pointer-coarse:min-h-11"
    >
      {expanded ? "Show less" : "Show more"}
    </button>
  );
  return (
    <aside
      aria-label={box.title}
      className={`rounded-xl border border-line bg-surface ${compact ? "px-4 py-3" : "p-5"}`}
    >
      <div id={compact ? contentId : undefined}>
        <div className={compact && photo ? "flex items-start justify-between gap-3" : undefined}>
          <div className="min-w-0">
            <h2 className="text-lg font-semibold break-words text-fg">{box.title}</h2>
            {!compact && photo}
            {box.content && (
              <p
                className={`mt-2 text-[0.9rem] leading-relaxed text-fg-soft ${compact ? (expanded || (photo && !hasMore) ? "" : "line-clamp-2") : "line-clamp-[8]"}`}
              >
                {box.content}
              </p>
            )}
          </div>
          {compact && photo}
        </div>
        {facts.length > 0 && (
          <dl id={compact ? undefined : contentId} className="mt-3 text-[0.85rem] leading-5">
            {facts.map((f) => (
              <div
                key={`${f.label}\n${f.value}`}
                className="grid grid-cols-[6.5rem_minmax(0,1fr)] gap-x-3 border-t border-line py-1.5"
              >
                <dt dir="auto" className="break-words text-muted">
                  {f.label}
                </dt>
                <dd dir="auto" className="break-words text-fg">
                  {f.value}
                </dd>
              </div>
            ))}
          </dl>
        )}
        {!compact && toggle}
        {(!compact || expanded) && box.links && box.links.length > 0 && (
          <ul className="mt-4 flex flex-wrap gap-1.5">
            {box.links.slice(0, 8).map((l) => (
              <li key={l.url}>
                <OutLink
                  url={l.url}
                  newTab={newTab}
                  className="inline-flex items-center rounded-full border border-line px-2.5 py-1 text-[0.8rem] text-fg-soft hover:border-line-strong hover:text-fg pointer-coarse:min-h-11"
                >
                  {l.title}
                  <OpensIn url={l.url} className="ml-1.5 text-[0.75rem]" />
                </OutLink>
              </li>
            ))}
          </ul>
        )}
      </div>
      {compact && toggle}
    </aside>
  );
}

/**
 * The box has a fixed size, so the page never moves when the photo arrives.
 * Lazy loading also keeps the copy of the card hidden at this width from
 * fetching anything.
 */
function InfoboxPhoto({
  src,
  title,
  page,
  newTab,
  compact,
  onError,
}: {
  src: string;
  title: string;
  page?: string;
  newTab: boolean;
  compact: boolean;
  onError: () => void;
}) {
  const cls = `flex shrink-0 items-center justify-center overflow-hidden rounded-lg bg-raised ${compact ? "mt-1 size-16" : "mt-3 aspect-3/2 w-full"}`;
  const img = (
    <img
      src={src}
      alt={`Image of ${title}`}
      loading="lazy"
      decoding="async"
      onError={onError}
      // Transparent logos are often black: the plate keeps them visible in dark themes.
      className="max-h-full max-w-full bg-white"
    />
  );
  return page ? (
    <OutLink
      url={page}
      newTab={newTab}
      aria-label={`Image of ${title}, source page`}
      className={cls}
    >
      {img}
    </OutLink>
  ) : (
    <div className={cls}>{img}</div>
  );
}

export function DegradedNote({ items }: { items: Degraded[] }) {
  if (items.length === 0) return null;
  return (
    <p className="flex items-start gap-2 text-[0.8rem] text-muted">
      <AlertTriangle aria-hidden className="mt-0.5 size-3.5 shrink-0" />
      <span>Some sources didn't respond: {degradedNames(items)}.</span>
    </p>
  );
}

export function HiddenResultsNote({ hidden }: { hidden: number }) {
  if (!hidden) return null;
  return (
    <p className="text-sm text-muted">
      {hidden} {hidden === 1 ? "result" : "results"} hidden by your site rules.{" "}
      <a href="/settings#domains" className="text-link hover:underline">
        Site rules
      </a>
    </p>
  );
}

export function AttributionNote({ results }: { results: Result[] }) {
  let hasBrave = false;
  let hasMarginalia = false;
  for (const r of results) {
    for (const s of r.sources) {
      if (s.provider === "brave") hasBrave = true;
      if (s.provider === "marginalia") hasMarginalia = true;
    }
  }
  const names = [hasBrave && "Brave Search", hasMarginalia && "Marginalia"].filter(
    Boolean,
  ) as string[];
  if (names.length === 0) return null;
  return <p className="text-[0.8rem] text-muted">Results include {names.join(" and ")}.</p>;
}

function degradedNames(items: Degraded[]) {
  const providers = new Set(items.map((d) => d.provider.toLowerCase()));
  return items
    .map((d) => {
      let label: string;
      if (d.engine) {
        const collidesWithProvider = PROVIDER_LABELS.has(d.engine.toLowerCase());
        label =
          providers.size > 1 || collidesWithProvider
            ? `${providerLabel(d.provider)} › ${d.engine}`
            : d.engine;
      } else {
        label = providerLabel(d.provider);
      }
      return `${label}${d.reason ? ` (${d.reason.toLowerCase()})` : ""}`;
    })
    .join(", ");
}

export function SourcesFailure({
  items,
  onRetry,
  retrying,
}: {
  items: Degraded[];
  onRetry: () => void;
  retrying: boolean;
}) {
  return (
    <ErrorState
      title="Sources didn't respond"
      message={degradedNames(items)}
      onRetry={onRetry}
      retrying={retrying}
    />
  );
}

export function Pager({
  q,
  time,
  lens,
  lang,
  omit,
  prev,
  prevFirst,
  next,
  type,
}: {
  q: string;
  time?: string;
  type?: VerticalId;
  lens?: string;
  lang?: SearchLanguage;
  omit?: string;
  prev?: string;
  prevFirst?: boolean;
  next?: string;
}) {
  if (!prev && !next) return null;
  const cls =
    "inline-flex h-10 items-center gap-2 rounded-xl border border-line bg-surface px-4 text-sm font-medium text-fg-soft hover:border-line-strong hover:text-fg pointer-coarse:min-h-11";
  return (
    <nav aria-label="Pagination" className="flex items-center justify-between gap-3">
      {prev ? (
        <Link
          to="/search"
          search={{ q, time, type, lens, lang, omit, page: prevFirst ? undefined : prev }}
          className={cls}
          rel="prev"
        >
          <ArrowLeft aria-hidden className="size-4" /> Previous
        </Link>
      ) : (
        <span />
      )}
      {next && (
        <Link
          to="/search"
          search={{ q, time, type, lens, lang, omit, page: next }}
          className={cls}
          rel="next"
        >
          Next <ArrowRight aria-hidden className="size-4" />
        </Link>
      )}
    </nav>
  );
}

export function ErrorState({
  title = "Search is unavailable right now",
  message,
  onRetry,
  retrying = false,
}: {
  title?: string;
  message: string;
  onRetry?: () => void;
  retrying?: boolean;
}) {
  return (
    <div role="alert" className="rounded-xl border border-line bg-surface px-5 py-6">
      <p className="font-medium text-fg">{title}</p>
      <p className="mt-1 text-sm text-muted">{message}</p>
      {onRetry && (
        <button
          type="button"
          onClick={onRetry}
          disabled={retrying}
          className="mt-4 inline-flex h-9 items-center gap-2 rounded-lg border border-line-strong px-3 text-sm font-medium text-fg hover:bg-raised disabled:opacity-60 pointer-coarse:min-h-11"
        >
          <RotateCw aria-hidden className={`size-4 ${retrying ? "animate-spin" : ""}`} /> Try again
        </button>
      )}
    </div>
  );
}
