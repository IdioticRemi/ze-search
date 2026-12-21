import { Popover } from "@base-ui/react/popover";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Bookmark, ChevronDown } from "lucide-react";
import { useId, useLayoutEffect, useRef, useState, type FormEvent } from "react";
import type { Result, SavedKind, SavedRef } from "../gen/api";
import {
  announceSaved,
  savedInputFor,
  savedKeyFor,
  savedLibraryQuery,
  savedRefKey,
  savedRefQuery,
  useCreateCollection,
  useSavedNotice,
  useSavedToggle,
} from "../lib/saved";

/**
 * One-click bookmark for any result. Saving goes to "All saved" at once; once
 * saved, the chevron offers collections without forcing a dialog per save.
 * `variant="button"` shows a text label (image viewer).
 */
export function SaveToggle({
  result,
  kind,
  variant = "icon",
}: {
  result: Result;
  kind: SavedKind;
  variant?: "icon" | "button";
}) {
  const url = savedKeyFor(result);
  const ref = useQuery(savedRefQuery(url));
  const { save, remove, setCollections } = useSavedToggle(url);
  const [open, setOpen] = useState(false);
  const [confirmRemove, setConfirmRemove] = useState(false);
  // Inside a modal <dialog> (image viewer) the rest of the page is inert, so
  // the popover must render within that dialog.
  const anchor = useRef<HTMLSpanElement>(null);
  const [container, setContainer] = useState<HTMLElement | null>(null);
  useLayoutEffect(() => setContainer(anchor.current?.closest("dialog") ?? null), []);
  const current = ref.data ?? null;
  const saved = current !== null;
  const pending = current?.id === 0;
  const name = result.title || result.host;

  function toggle() {
    if (!current) {
      save.mutate(savedInputFor(result, kind));
      return;
    }
    if (pending) return;
    if (current.annotated) {
      // Removing would also delete the owner's notes and tags: ask first.
      setConfirmRemove(true);
      setOpen(true);
      return;
    }
    remove.mutate(current.id);
  }

  const icon = (
    <Bookmark aria-hidden className={`size-4 ${saved ? "fill-current" : ""}`} strokeWidth={2} />
  );
  const toggleClass =
    variant === "button"
      ? `inline-flex h-11 flex-1 items-center justify-center gap-2 rounded-xl border px-4 text-sm font-medium md:flex-none ${saved ? "border-link/40 bg-link/8 text-link" : "border-line text-fg-soft hover:border-line-strong hover:text-fg"}`
      : `grid size-6 shrink-0 cursor-pointer place-items-center rounded-md hover:bg-raised max-sm:size-11 pointer-coarse:size-11 ${saved ? "text-link" : "text-muted hover:text-fg"}`;
  return (
    <span
      ref={anchor}
      data-save-toggle
      className={`relative z-10 inline-flex shrink-0 items-center ${variant === "button" ? "flex-1 gap-1 md:flex-none" : ""}`}
    >
      <button
        type="button"
        aria-pressed={saved}
        aria-label={`Save ${name}`}
        title={saved ? "Saved — click to remove" : "Save"}
        onClick={toggle}
        aria-busy={pending || undefined}
        className={toggleClass}
      >
        {icon}
        {variant === "button" && (saved ? "Saved" : "Save")}
      </button>
      {saved && (
        <Popover.Root
          open={open}
          onOpenChange={(next) => {
            setOpen(next);
            if (!next) setConfirmRemove(false);
          }}
        >
          <Popover.Trigger
            aria-label={`Collections for ${name}`}
            disabled={pending}
            className={
              variant === "button"
                ? "grid size-11 shrink-0 cursor-pointer place-items-center rounded-xl border border-line text-fg-soft hover:border-line-strong hover:text-fg data-popup-open:border-line-strong"
                : "-ml-0.5 grid h-6 w-4 shrink-0 cursor-pointer place-items-center rounded-md text-muted hover:bg-raised hover:text-fg data-popup-open:bg-raised max-sm:h-11 max-sm:w-7 pointer-coarse:h-11 pointer-coarse:w-7"
            }
          >
            <ChevronDown aria-hidden className="size-3.5" />
          </Popover.Trigger>
          <Popover.Portal container={container ?? undefined}>
            <Popover.Positioner
              side="bottom"
              align="end"
              sideOffset={6}
              collisionPadding={12}
              className="z-50 outline-none"
            >
              <Popover.Popup
                data-save-popup
                onKeyDown={(e) => {
                  // Escape closes only this popover, never the dialog around it.
                  if (e.key === "Escape") {
                    e.preventDefault();
                    setOpen(false);
                    setConfirmRemove(false);
                  }
                }}
                className="w-[17rem] max-w-[calc(100vw-1.5rem)] rounded-xl border border-line-strong bg-surface p-3 text-fg shadow-[var(--ze-shadow-lg)] outline-none"
              >
                {current && !pending && (
                  <CollectionPicker
                    saved={current}
                    confirmRemove={confirmRemove}
                    busy={setCollections.isPending}
                    onChange={(collectionIds) =>
                      setCollections.mutate({ id: current.id, collectionIds })
                    }
                    onRemove={() => {
                      setOpen(false);
                      setConfirmRemove(false);
                      remove.mutate(current.id);
                    }}
                    onAskRemove={() => setConfirmRemove(true)}
                  />
                )}
              </Popover.Popup>
            </Popover.Positioner>
          </Popover.Portal>
        </Popover.Root>
      )}
    </span>
  );
}

function CollectionPicker({
  saved,
  confirmRemove,
  busy,
  onChange,
  onRemove,
  onAskRemove,
}: {
  saved: SavedRef;
  confirmRemove: boolean;
  busy: boolean;
  onChange: (ids: number[]) => void;
  onRemove: () => void;
  onAskRemove: () => void;
}) {
  const library = useQuery(savedLibraryQuery);
  const create = useCreateCollection();
  const [name, setName] = useState("");
  const inputId = useId();
  const collections = library.data?.collections ?? [];
  const chosen = new Set(saved.collectionIds);
  const qc = useQueryClient();
  const locked = busy || create.isPending;

  function add(e: FormEvent) {
    e.preventDefault();
    const trimmed = name.trim();
    if (!trimmed || locked) return;
    create.mutate(trimmed, {
      onSuccess: (c) => {
        setName("");
        // Membership as of now, not as of submit: a change made while the
        // collection was being created must not be overwritten.
        const now = qc.getQueryData<SavedRef | null>(savedRefKey(saved.url)) ?? saved;
        onChange([...now.collectionIds, c.id]);
        announceSaved(`Added to ${c.name}`);
      },
    });
  }

  if (confirmRemove) {
    return (
      <div>
        <Popover.Title className="text-sm font-medium">Remove from saved?</Popover.Title>
        <Popover.Description className="mt-1 text-[0.8125rem] leading-[1.125rem] text-muted">
          Your notes and tags for it will be deleted too.
        </Popover.Description>
        <div className="mt-3 flex justify-end gap-2">
          <Popover.Close className="min-h-9 rounded-lg px-3 text-sm text-fg-soft hover:bg-hover hover:text-fg pointer-coarse:min-h-11">
            Keep
          </Popover.Close>
          <button
            type="button"
            onClick={onRemove}
            className="min-h-9 rounded-lg bg-danger px-3 text-sm font-medium text-bg hover:opacity-90 pointer-coarse:min-h-11"
          >
            Remove
          </button>
        </div>
      </div>
    );
  }
  return (
    <div>
      <Popover.Title className="text-sm font-medium">Saved to</Popover.Title>
      <ul className="mt-2 max-h-56 space-y-0.5 overflow-y-auto">
        <li>
          <label className="flex min-h-9 items-center gap-2.5 rounded-lg px-1.5 text-sm text-muted pointer-coarse:min-h-11">
            <input type="checkbox" checked disabled className="size-4 accent-fg" />
            All saved
          </label>
        </li>
        {library.isPending && (
          <li className="px-1.5 py-1 text-[0.8125rem] text-muted" role="status">
            Loading collections…
          </li>
        )}
        {library.isError && (
          <li className="px-1.5 py-1 text-[0.8125rem] text-danger" role="alert">
            Couldn't load collections.
          </li>
        )}
        {collections.map((c) => (
          <li key={c.id}>
            <label className="flex min-h-9 cursor-pointer items-center gap-2.5 rounded-lg px-1.5 text-sm hover:bg-hover pointer-coarse:min-h-11">
              <input
                type="checkbox"
                checked={chosen.has(c.id)}
                disabled={locked}
                onChange={(e) =>
                  onChange(
                    e.target.checked
                      ? [...saved.collectionIds, c.id]
                      : saved.collectionIds.filter((id) => id !== c.id),
                  )
                }
                className="size-4 accent-fg"
              />
              <span className="min-w-0 truncate">{c.name}</span>
            </label>
          </li>
        ))}
      </ul>
      <form onSubmit={add} className="mt-2 flex gap-1.5">
        <label htmlFor={inputId} className="sr-only">
          New collection
        </label>
        <input
          id={inputId}
          value={name}
          maxLength={60}
          onChange={(e) => setName(e.target.value)}
          placeholder="New collection"
          className="h-9 min-w-0 flex-1 rounded-lg border border-line bg-bg px-2.5 text-base text-fg sm:text-sm hover:border-line-strong focus-visible:outline-link pointer-coarse:min-h-11"
        />
        <button
          type="submit"
          disabled={!name.trim() || locked}
          className="h-9 shrink-0 rounded-lg border border-line px-3 text-sm text-fg-soft hover:border-line-strong hover:text-fg disabled:opacity-50 pointer-coarse:min-h-11"
        >
          Add
        </button>
      </form>
      {create.isError && (
        <p role="alert" className="mt-1.5 text-[0.8125rem] text-danger">
          {create.error instanceof Error ? create.error.message : "Couldn't add the collection."}
        </p>
      )}
      <div className="mt-3 flex items-center justify-between gap-2 border-t border-line pt-2.5">
        <Link
          to="/saved"
          className="inline-flex min-h-9 items-center text-sm text-link hover:underline pointer-coarse:min-h-11"
        >
          Notes & tags
        </Link>
        <button
          type="button"
          onClick={saved.annotated ? onAskRemove : onRemove}
          className="min-h-9 rounded-lg px-2 text-sm text-danger hover:bg-hover pointer-coarse:min-h-11"
        >
          Remove
        </button>
      </div>
    </div>
  );
}

/**
 * Announces save results once for the whole app. The container is an
 * always-present live region without a role, so it never competes with a
 * page's own status; a notice is a status, or an alert when something failed.
 */
export function SavedNotices() {
  const notice = useSavedNotice();
  return (
    <div
      aria-live="polite"
      className="pointer-events-none fixed inset-x-0 bottom-[max(1rem,env(safe-area-inset-bottom))] z-50 flex justify-center px-4"
    >
      {notice && (
        <p
          key={notice.id}
          role={notice.error ? "alert" : "status"}
          className={`rounded-xl border px-3.5 py-2 text-sm shadow-[var(--ze-shadow-lg)] ${notice.error ? "border-danger/40 bg-surface text-danger" : "border-line-strong bg-surface text-fg"}`}
        >
          {notice.text}
        </p>
      )}
    </div>
  );
}
