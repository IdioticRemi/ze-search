import { ShieldAlert, Sparkles } from "lucide-react";
import { useId, type FocusEvent, type KeyboardEvent, type ReactNode, type Ref } from "react";
import type { CleanedPaste } from "../lib/clean-paste";

const button = "min-h-9 rounded-lg px-3.5 text-sm font-medium pointer-coarse:min-h-11";
const primary = `${button} bg-action text-on-action hover:brightness-110`;
const secondary = `${button} border border-line text-fg-soft hover:border-line-strong hover:text-fg`;

type Common = {
  lg: boolean;
  /** The button that gets the focus when Enter is pressed in the search box. */
  firstRef: Ref<HTMLButtonElement>;
  onBlur: (e: FocusEvent) => void;
};

/** A question under the search box that has to be answered before searching. */
function Question({
  title,
  lg,
  onBlur,
  onEscape,
  children,
}: Omit<Common, "firstRef"> & {
  title: ReactNode;
  onEscape: () => void;
  children: (descriptionId: string) => ReactNode;
}) {
  const id = useId();
  return (
    <div
      role="group"
      aria-labelledby={`${id}-title`}
      // Keeps the focus in the box while tapping; Safari doesn't focus buttons at all.
      onMouseDown={(e) => e.preventDefault()}
      onBlur={onBlur}
      onKeyDown={(e: KeyboardEvent) => {
        // Holding Enter in the search box must not answer the question.
        if (e.key === "Enter" && e.repeat) e.preventDefault();
        if (e.key !== "Escape") return;
        e.preventDefault();
        onEscape();
      }}
      className={`space-y-2 py-2 text-sm text-fg-soft ${lg ? "px-5" : "px-3.5"}`}
    >
      <p id={`${id}-title`} className="flex items-center gap-2 font-medium text-fg">
        {title}
      </p>
      {children(`${id}-text`)}
    </div>
  );
}

export function PasteOffer({
  offer,
  tooLong,
  firstRef,
  onLeave,
  onSearch,
  onKeep,
  ...common
}: Common & {
  offer: CleanedPaste;
  /** The original can't be searched as it is. */
  tooLong: boolean;
  onLeave: () => void;
  onSearch: () => void;
  onKeep: () => void;
}) {
  return (
    <Question
      {...common}
      onEscape={onLeave}
      title={
        <>
          <Sparkles aria-hidden className="size-4 shrink-0 text-muted" />
          Search for just the error?
        </>
      }
    >
      {(id) => (
        <>
          <div id={id} className="space-y-1.5">
            <p
              data-testid="cleaned-query"
              className="rounded-lg bg-raised px-3 py-2 font-mono text-[0.8125rem] break-words text-fg"
            >
              {offer.query}
            </p>
            <p className="text-[0.8125rem] text-muted">
              Leaves out: {offer.removed.join(", ")}.
              {tooLong && " The original is too long to search."}
            </p>
          </div>
          <div className="flex flex-wrap gap-2">
            <button
              ref={firstRef}
              type="button"
              aria-describedby={id}
              onClick={onSearch}
              className={primary}
            >
              Search this
            </button>
            <button type="button" onClick={onKeep} className={secondary}>
              Keep original
            </button>
          </div>
        </>
      )}
    </Question>
  );
}

export function SensitiveWarning({
  firstRef,
  onEdit,
  onSearch,
  ...common
}: Common & { onEdit: () => void; onSearch: () => void }) {
  return (
    <Question
      {...common}
      onEscape={onEdit}
      title={
        <>
          <ShieldAlert aria-hidden className="size-4 shrink-0 text-warn" />
          This looks like a password or key
        </>
      }
    >
      {(id) => (
        <>
          <p id={id}>Searching sends it to other services.</p>
          <div className="flex flex-wrap gap-2">
            <button
              ref={firstRef}
              type="button"
              aria-describedby={id}
              onClick={onEdit}
              className={primary}
            >
              Edit search
            </button>
            <button type="button" onClick={onSearch} className={secondary}>
              Search anyway
            </button>
          </div>
        </>
      )}
    </Question>
  );
}
