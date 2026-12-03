import { Check, Loader2, TriangleAlert } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";

/** A titled settings card. `status` is announced politely (saving/saved/errors). */
export function Section({
  id,
  title,
  description,
  status,
  children,
  embedded = false,
}: {
  id: string;
  title: string;
  description?: string;
  status?: ReactNode;
  children: ReactNode;
  /** The page already shows the title and description (first-run setup). */
  embedded?: boolean;
}) {
  return (
    <section
      id={id}
      tabIndex={-1}
      aria-labelledby={embedded ? undefined : `${id}-h`}
      aria-label={embedded ? title : undefined}
      className={`scroll-mt-16 md:scroll-mt-6 ${embedded ? "relative" : ""}`}
    >
      <div
        className={
          embedded ? undefined : "mb-2 flex flex-wrap items-baseline justify-between gap-4"
        }
      >
        {/* Embedded, the step's own heading already names it. */}
        {!embedded && (
          <h2 id={`${id}-h`} className="text-base font-semibold text-fg">
            {title}
          </h2>
        )}
        {/* Embedded, the status floats under the card (the step's last element)
            so it reserves no empty row and can't cover the step's description. */}
        <div
          aria-live="polite"
          className={embedded ? "absolute top-full right-0 mt-1.5 text-[0.8rem]" : "text-[0.8rem]"}
        >
          {status}
        </div>
      </div>
      {description && !embedded && <p className="mb-2 text-sm text-muted">{description}</p>}
      <div className="divide-y divide-line rounded-2xl border border-line bg-surface px-4 sm:px-5">
        {children}
      </div>
    </section>
  );
}

/** Saving…/Saved/error status for a Section; "Saved" hides after a moment. */
export function SaveStatus({
  state,
  savedAt,
  onRetry,
}: {
  state: "idle" | "pending" | "success" | "error";
  savedAt: number;
  onRetry: () => void;
}) {
  // Hide "Saved" a moment after each successful save.
  const [hiddenAt, setHiddenAt] = useState(0);
  useEffect(() => {
    if (state !== "success") return;
    const t = setTimeout(() => setHiddenAt(savedAt), 1800);
    return () => clearTimeout(t);
  }, [state, savedAt]);
  const showSaved = hiddenAt !== savedAt;

  if (state === "pending")
    return (
      <span className="inline-flex items-center gap-1 text-muted">
        <Loader2 aria-hidden className="size-3.5 animate-spin" /> Saving…
      </span>
    );
  if (state === "error")
    return (
      <span className="inline-flex items-center gap-1.5 text-danger">
        <TriangleAlert aria-hidden className="size-3.5" /> Couldn't save.
        <button
          type="button"
          onClick={onRetry}
          className="font-medium underline underline-offset-2 pointer-coarse:min-h-11 pointer-coarse:min-w-11"
        >
          Retry
        </button>
      </span>
    );
  if (state === "success" && showSaved)
    return (
      <span className="inline-flex items-center gap-1 text-ok">
        <Check aria-hidden className="size-3.5" /> Saved
      </span>
    );
  return null;
}
