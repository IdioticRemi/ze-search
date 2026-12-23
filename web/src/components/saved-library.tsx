import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  Bookmark,
  Globe,
  ImageIcon,
  MapPin,
  Newspaper,
  Pencil,
  Play,
  Plus,
  Search,
  Trash2,
  X,
} from "lucide-react";
import {
  lazy,
  Suspense,
  useId,
  useMemo,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
} from "react";
import type { Result, SavedCollection, SavedItem, SavedKind, SavedLibrary } from "../gen/api";
import {
  ApiError,
  deleteSaved,
  deleteSavedCollection,
  renameSavedCollection,
  updateSaved,
} from "../lib/api";
import { useProfileMutation } from "../lib/auth";
import { formatPublished } from "../lib/format";
import { hasCoordinates } from "../lib/map-links";
import { MapSelection } from "../lib/map-selection";
import { usePrefs } from "../lib/queries";
import { linkProps } from "../lib/links";
import {
  announceSaved,
  invalidateSaved,
  savedLibraryQuery,
  savedTitle,
  useCreateCollection,
} from "../lib/saved";
import { PlaceItem } from "./places";
import { OpensIn, OutLink } from "./out-link";

const PlaceMap = lazy(() => import("./place-map"));

const SAVED_KINDS: { id: SavedKind; label: string; icon: typeof Globe }[] = [
  { id: "web", label: "Web", icon: Globe },
  { id: "news", label: "News", icon: Newspaper },
  { id: "image", label: "Images", icon: ImageIcon },
  { id: "place", label: "Places", icon: MapPin },
  { id: "video", label: "Videos", icon: Play },
];
const KIND_LABEL: Record<SavedKind, string> = {
  web: "Page",
  news: "Article",
  image: "Image",
  place: "Place",
  video: "Video",
};

const chip =
  "inline-flex min-h-8 shrink-0 cursor-pointer items-center gap-1.5 rounded-full border px-3 text-sm pointer-coarse:min-h-11";
const chipOff = "border-line text-fg-soft hover:border-line-strong hover:text-fg";
const chipOn = "border-link/40 bg-link/8 font-medium text-link";
const control =
  "w-full rounded-lg border border-line bg-bg px-3 py-2 text-base text-fg sm:text-sm hover:border-line-strong focus-visible:outline-link";
const smallButton =
  "inline-flex min-h-9 items-center gap-1.5 rounded-lg px-2.5 text-sm text-fg-soft hover:bg-hover hover:text-fg disabled:opacity-50 pointer-coarse:min-h-11";

function errorText(err: unknown, fallback: string) {
  return err instanceof ApiError && err.status !== 0 && err.code !== "internal"
    ? err.message
    : fallback;
}

// ---- collections ----

export function CollectionsNav({
  library,
  active,
  hrefFor,
}: {
  library: SavedLibrary;
  active: number | null;
  hrefFor: (id: number | null) => { c?: string };
}) {
  const create = useCreateCollection();
  const [name, setName] = useState("");
  const [adding, setAdding] = useState(false);
  const inputId = useId();
  const counts = useMemo(() => {
    const m = new Map<number, number>();
    for (const it of library.items)
      for (const id of it.collectionIds) m.set(id, (m.get(id) ?? 0) + 1);
    return m;
  }, [library.items]);
  const item = (id: number | null, label: string, count: number) => (
    <li key={id ?? "all"} className="shrink-0">
      <Link
        to="/saved"
        search={(prev) => ({ ...prev, ...hrefFor(id) })}
        aria-current={active === id ? "page" : undefined}
        className={`flex min-h-9 items-center justify-between gap-3 rounded-lg px-3 text-sm max-md:rounded-full max-md:border pointer-coarse:min-h-11 ${
          active === id
            ? "bg-raised font-medium text-fg max-md:border-line-strong"
            : "text-fg-soft hover:bg-hover hover:text-fg max-md:border-line"
        }`}
      >
        <span className="min-w-0 truncate">{label}</span>
        <span className="text-[0.8125rem] text-muted tabular-nums">{count}</span>
      </Link>
    </li>
  );
  function submit(e: FormEvent) {
    e.preventDefault();
    const trimmed = name.trim();
    if (!trimmed) return;
    create.mutate(trimmed, {
      onSuccess: () => {
        setName("");
        setAdding(false);
        announceSaved(`Created ${trimmed}`);
      },
    });
  }
  return (
    <nav aria-label="Collections" className="min-w-0">
      <h2 className="mb-1.5 px-3 text-[0.8125rem] font-medium text-muted max-md:sr-only">
        Collections
      </h2>
      <ul className="flex gap-1.5 overflow-x-auto pb-1 md:flex-col md:gap-0.5 md:overflow-visible">
        {item(null, "All saved", library.items.length)}
        {library.collections.map((c) => item(c.id, c.name, counts.get(c.id) ?? 0))}
        <li className="shrink-0 md:mt-1">
          {adding ? (
            <form onSubmit={submit} className="flex gap-1.5 md:px-1">
              <label htmlFor={inputId} className="sr-only">
                Collection name
              </label>
              <input
                id={inputId}
                autoFocus
                value={name}
                maxLength={60}
                onChange={(e) => setName(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Escape") setAdding(false);
                }}
                placeholder="Trip to Lisbon"
                className="h-9 w-40 min-w-0 rounded-lg border border-line bg-bg px-2.5 text-base text-fg sm:text-sm focus-visible:outline-link md:w-full pointer-coarse:min-h-11"
              />
              <button
                type="submit"
                disabled={!name.trim() || create.isPending}
                className="h-9 shrink-0 rounded-lg border border-line px-3 text-sm text-fg-soft hover:border-line-strong hover:text-fg disabled:opacity-50 pointer-coarse:min-h-11"
              >
                Add
              </button>
            </form>
          ) : (
            <button
              type="button"
              onClick={() => {
                create.reset();
                setAdding(true);
              }}
              className={`${smallButton} max-md:rounded-full max-md:border max-md:border-dashed max-md:border-line md:w-full`}
            >
              <Plus aria-hidden className="size-4" /> New collection
            </button>
          )}
          {create.isError && (
            <p role="alert" className="mt-1 px-3 text-[0.8125rem] text-danger">
              {errorText(create.error, "Couldn't create the collection.")}
            </p>
          )}
        </li>
      </ul>
    </nav>
  );
}

/** Rename or delete the selected collection; deleting keeps its items. */
export function CollectionHeader({
  collection,
  count,
  onDeleted,
}: {
  collection: SavedCollection;
  count: number;
  onDeleted: () => void;
}) {
  const qc = useQueryClient();
  const [editing, setEditing] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const [name, setName] = useState(collection.name);
  const inputId = useId();
  const rename = useProfileMutation({
    mutationFn: (next: string) => renameSavedCollection(collection.id, next),
    onSuccess: () => setEditing(false),
    onSettled: () => invalidateSaved(qc),
  });
  const remove = useProfileMutation({
    mutationFn: () => deleteSavedCollection(collection.id),
    onSuccess: () => {
      announceSaved(`Deleted ${collection.name}. Its items are still in All saved.`);
      onDeleted();
    },
    onError: (err) => announceSaved(errorText(err, "Couldn't delete the collection."), true),
    onSettled: () => invalidateSaved(qc),
  });
  if (editing) {
    return (
      <form
        className="flex flex-wrap items-center gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          if (name.trim()) rename.mutate(name.trim());
        }}
      >
        <label htmlFor={inputId} className="sr-only">
          Collection name
        </label>
        <input
          id={inputId}
          autoFocus
          value={name}
          maxLength={60}
          onChange={(e) => setName(e.target.value)}
          className={`${control} h-10 max-w-xs py-0`}
        />
        <button
          type="submit"
          disabled={rename.isPending || !name.trim()}
          className="h-10 rounded-lg bg-action px-3.5 text-sm font-medium text-on-action disabled:opacity-50 pointer-coarse:min-h-11"
        >
          Save
        </button>
        <button type="button" onClick={() => setEditing(false)} className={smallButton}>
          Cancel
        </button>
        {rename.isError && (
          <p role="alert" className="w-full text-[0.8125rem] text-danger">
            {errorText(rename.error, "Couldn't rename the collection.")}
          </p>
        )}
      </form>
    );
  }
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
      <h2 className="min-w-0 truncate text-xl font-semibold text-fg">{collection.name}</h2>
      <span className="text-sm text-muted">
        {count} {count === 1 ? "item" : "items"}
      </span>
      <div className="ml-auto flex gap-1">
        {confirm ? (
          <>
            <span className="self-center text-sm text-fg-soft">Items stay in All saved.</span>
            <button
              type="button"
              onClick={() => remove.mutate()}
              disabled={remove.isPending}
              className="inline-flex min-h-9 items-center rounded-lg border border-danger/40 px-3 text-sm font-medium text-danger hover:bg-danger/10 pointer-coarse:min-h-11"
            >
              Delete collection
            </button>
            <button type="button" onClick={() => setConfirm(false)} className={smallButton}>
              Cancel
            </button>
          </>
        ) : (
          <>
            <button
              type="button"
              onClick={() => {
                setName(collection.name);
                rename.reset();
                setEditing(true);
              }}
              className={smallButton}
            >
              <Pencil aria-hidden className="size-3.5" /> Rename
            </button>
            <button type="button" onClick={() => setConfirm(true)} className={smallButton}>
              <Trash2 aria-hidden className="size-3.5" /> Delete
            </button>
          </>
        )}
      </div>
    </div>
  );
}

// ---- filters ----

export function SavedFilters({
  text,
  onText,
  kind,
  kinds,
  onKind,
  tags,
  tag,
  onTag,
}: {
  text: string;
  onText: (v: string) => void;
  kind?: SavedKind;
  kinds: Map<SavedKind, number>;
  onKind: (k?: SavedKind) => void;
  tags: string[];
  tag?: string;
  onTag: (t?: string) => void;
}) {
  const inputId = useId();
  return (
    <div className="space-y-3">
      <div className="relative">
        <label htmlFor={inputId} className="sr-only">
          Search saved items
        </label>
        <Search
          aria-hidden
          className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted"
        />
        <input
          id={inputId}
          type="search"
          value={text}
          onChange={(e) => onText(e.target.value)}
          placeholder="Search titles, notes, tags and addresses"
          className={`${control} h-11 pl-9`}
        />
      </div>
      <div role="group" aria-label="Type" className="flex flex-wrap gap-1.5">
        <button
          type="button"
          aria-pressed={!kind}
          onClick={() => onKind(undefined)}
          className={`${chip} ${!kind ? chipOn : chipOff}`}
        >
          All
        </button>
        {SAVED_KINDS.filter((k) => kinds.has(k.id) || kind === k.id).map((k) => (
          <button
            key={k.id}
            type="button"
            aria-pressed={kind === k.id}
            onClick={() => onKind(kind === k.id ? undefined : k.id)}
            className={`${chip} ${kind === k.id ? chipOn : chipOff}`}
          >
            <k.icon aria-hidden className="size-3.5" />
            {k.label}
            <span className="text-[0.8125rem] text-muted tabular-nums">{kinds.get(k.id) ?? 0}</span>
          </button>
        ))}
      </div>
      {tags.length > 0 && (
        <div role="group" aria-label="Tags" className="flex flex-wrap gap-1.5">
          {tags.map((t) => {
            const on = tag?.toLowerCase() === t.toLowerCase();
            return (
              <button
                key={t}
                type="button"
                aria-pressed={on}
                onClick={() => onTag(on ? undefined : t)}
                className={`${chip} min-h-7 px-2.5 text-[0.8125rem] ${on ? chipOn : chipOff}`}
              >
                #{t}
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}

// ---- items ----

/** Edits one item; each card has its own, so pending and error states stay put. */
function useUpdateSaved() {
  const qc = useQueryClient();
  return useProfileMutation({
    mutationFn: ({ id, ...rest }: { id: number } & Parameters<typeof updateSaved>[1]) =>
      updateSaved(id, rest),
    onSuccess: (item) =>
      qc.setQueryData(savedLibraryQuery.queryKey, (lib) =>
        lib ? { ...lib, items: lib.items.map((it) => (it.id === item.id ? item : it)) } : lib,
      ),
    onSettled: () => invalidateSaved(qc),
  });
}

const newestFirst = (a: SavedItem, b: SavedItem) =>
  b.createdAt.localeCompare(a.createdAt) || b.id - a.id;

/**
 * Optimistic removal. A failed removal puts back only that item, so another
 * removal that succeeded meanwhile is not undone.
 */
function useRemoveSaved() {
  const qc = useQueryClient();
  return useProfileMutation({
    mutationFn: (it: SavedItem) => deleteSaved(it.id),
    onMutate: async (it) => {
      await qc.cancelQueries({ queryKey: savedLibraryQuery.queryKey });
      qc.setQueryData(savedLibraryQuery.queryKey, (lib) =>
        lib ? { ...lib, items: lib.items.filter((x) => x.id !== it.id) } : lib,
      );
      announceSaved(`Removed ${savedTitle(it)}`);
    },
    onError: (err, it) => {
      if (err instanceof ApiError && err.status === 404) return;
      qc.setQueryData(savedLibraryQuery.queryKey, (lib) =>
        lib && !lib.items.some((x) => x.id === it.id)
          ? { ...lib, items: [...lib.items, it].sort(newestFirst) }
          : lib,
      );
      announceSaved(errorText(err, "Couldn't remove it."), true);
    },
    onSettled: () => invalidateSaved(qc),
  });
}

export function SavedList({
  items,
  collections,
  onTag,
}: {
  items: SavedItem[];
  collections: SavedCollection[];
  onTag: (t: string) => void;
}) {
  // Shared: a removed card unmounts at once, so the list owns the mutation.
  const remove = useRemoveSaved();
  const names = new Map(collections.map((c) => [c.id, c.name]));
  return (
    <ul className="divide-y divide-line">
      {items.map((it) => (
        <li key={it.id}>
          <SavedCard
            item={it}
            collections={collections}
            names={names}
            onTag={onTag}
            remove={remove}
          />
        </li>
      ))}
    </ul>
  );
}

function SavedCard({
  item,
  collections,
  names,
  onTag,
  remove,
}: {
  item: SavedItem;
  collections: SavedCollection[];
  names: Map<number, string>;
  onTag: (t: string) => void;
  remove: ReturnType<typeof useRemoveSaved>;
}) {
  const prefs = usePrefs();
  const update = useUpdateSaved();
  const [editing, setEditing] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const editButton = useRef<HTMLButtonElement>(null);
  const Icon = SAVED_KINDS.find((k) => k.id === item.kind)?.icon ?? Globe;
  const title = savedTitle(item);
  const saved = formatPublished(item.createdAt);
  const meta = [
    KIND_LABEL[item.kind],
    item.publisher,
    item.published ? formatPublished(item.published) : "",
    item.place?.address,
    item.video?.author,
  ].filter(Boolean);
  return (
    <article className="py-4" aria-label={title}>
      <div className="flex gap-3">
        <span
          aria-hidden
          className="mt-0.5 grid size-9 shrink-0 place-items-center rounded-lg bg-raised text-fg-soft"
        >
          <Icon className="size-4" />
        </span>
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-2 text-[0.8125rem] leading-[1.125rem]">
            <span className="truncate font-medium text-fg-soft">{item.host}</span>
            {item.limited && (
              <span
                className="shrink-0 rounded-md border border-line px-1.5 text-[0.75rem] text-muted"
                title="This source's terms don't allow keeping its title or summary. Add your own title or notes."
              >
                Link only
              </span>
            )}
          </div>
          <h3 className="mt-0.5 text-[1.0625rem] leading-6 font-medium text-pretty wrap-anywhere">
            <OutLink
              url={item.url}
              newTab={prefs.openInNewTab}
              className="text-link underline-offset-[3px] visited:text-visited hover:underline"
            >
              {title}
            </OutLink>
          </h3>
          <OpensIn url={item.url} className="mt-0.5 block text-[0.8125rem]" />
          {meta.length > 0 && <p className="mt-0.5 text-sm text-muted">{meta.join(" · ")}</p>}
          {item.snippet && (
            <p className="mt-1 line-clamp-2 text-[0.9375rem] leading-6 text-fg-soft">
              {item.snippet}
            </p>
          )}
          {item.image?.originalUrl && (
            <p className="mt-1 text-sm">
              <a
                href={item.image.originalUrl}
                {...linkProps(prefs.openInNewTab)}
                className="text-link hover:underline"
              >
                Open image
                {item.image.width && item.image.height
                  ? ` (${item.image.width} × ${item.image.height})`
                  : ""}
              </a>
            </p>
          )}
          {!editing && item.notes && (
            <p className="mt-2 rounded-lg bg-raised px-3 py-2 text-[0.9375rem] leading-6 whitespace-pre-wrap text-fg">
              {item.notes}
            </p>
          )}
          {!editing && (item.tags.length > 0 || item.collectionIds.length > 0) && (
            <div className="mt-2 flex flex-wrap items-center gap-1.5">
              {item.collectionIds.map((id) =>
                names.has(id) ? (
                  <Link
                    key={`c${id}`}
                    to="/saved"
                    search={{ c: String(id) }}
                    className="inline-flex min-h-7 items-center gap-1 rounded-full bg-raised px-2.5 text-[0.8125rem] text-fg-soft hover:text-fg pointer-coarse:min-h-11"
                  >
                    <Bookmark aria-hidden className="size-3" />
                    {names.get(id)}
                  </Link>
                ) : null,
              )}
              {item.tags.map((t) => (
                <button
                  key={t}
                  type="button"
                  onClick={() => onTag(t)}
                  aria-label={`Show items tagged ${t}`}
                  className="min-h-7 rounded-full border border-line px-2.5 text-[0.8125rem] text-fg-soft hover:border-line-strong hover:text-fg pointer-coarse:min-h-11"
                >
                  #{t}
                </button>
              ))}
            </div>
          )}
          {editing ? (
            <SavedEditor
              item={item}
              collections={collections}
              update={update}
              onDone={() => {
                setEditing(false);
                requestAnimationFrame(() => editButton.current?.focus());
              }}
            />
          ) : (
            <div className="mt-2 flex flex-wrap items-center gap-1 text-sm">
              <span className="mr-auto text-[0.8125rem] text-muted">Saved {saved}</span>
              {confirm ? (
                <>
                  <span className="text-[0.8125rem] text-fg-soft">
                    {item.notes || item.tags.length ? "Notes and tags will be deleted." : "Remove?"}
                  </span>
                  <button
                    type="button"
                    onClick={() => remove.mutate(item)}
                    className="inline-flex min-h-9 items-center rounded-lg border border-danger/40 px-3 text-sm font-medium text-danger hover:bg-danger/10 pointer-coarse:min-h-11"
                  >
                    Remove
                  </button>
                  <button type="button" onClick={() => setConfirm(false)} className={smallButton}>
                    Keep
                  </button>
                </>
              ) : (
                <>
                  <button
                    ref={editButton}
                    type="button"
                    onClick={() => {
                      update.reset();
                      setEditing(true);
                    }}
                    className={smallButton}
                    aria-label={`Edit ${title}`}
                  >
                    <Pencil aria-hidden className="size-3.5" /> Edit
                  </button>
                  <button
                    type="button"
                    onClick={() => setConfirm(true)}
                    className={smallButton}
                    aria-label={`Remove ${title}`}
                  >
                    <Trash2 aria-hidden className="size-3.5" /> Remove
                  </button>
                </>
              )}
            </div>
          )}
        </div>
      </div>
    </article>
  );
}

function SavedEditor({
  item,
  collections,
  update,
  onDone,
}: {
  item: SavedItem;
  collections: SavedCollection[];
  update: ReturnType<typeof useUpdateSaved>;
  onDone: () => void;
}) {
  const [title, setTitle] = useState(item.title);
  const [notes, setNotes] = useState(item.notes);
  const [tags, setTags] = useState(item.tags.join(", "));
  const [chosen, setChosen] = useState(() => new Set(item.collectionIds));
  const ids = { title: useId(), notes: useId(), tags: useId() };
  const code = update.error instanceof ApiError ? update.error.code : "";
  function submit(e: FormEvent) {
    e.preventDefault();
    update.mutate(
      {
        id: item.id,
        title,
        notes,
        tags: tags
          .split(",")
          .map((t) => t.trim())
          .filter(Boolean),
        collectionIds: [...chosen],
      },
      {
        onSuccess: () => {
          announceSaved("Changes saved");
          onDone();
        },
      },
    );
  }
  return (
    <form onSubmit={submit} className="mt-3 space-y-3 rounded-xl border border-line p-3">
      <div>
        <label htmlFor={ids.title} className="text-[0.8125rem] text-fg-soft">
          Title
        </label>
        <input
          id={ids.title}
          value={title}
          maxLength={300}
          onChange={(e) => setTitle(e.target.value)}
          placeholder={savedTitle({ ...item, title: "" })}
          aria-invalid={code === "invalid_title" || undefined}
          className={`${control} mt-1 h-10 py-0`}
        />
      </div>
      <div>
        <label htmlFor={ids.notes} className="text-[0.8125rem] text-fg-soft">
          Notes
        </label>
        <textarea
          id={ids.notes}
          value={notes}
          maxLength={4000}
          rows={3}
          onChange={(e) => setNotes(e.target.value)}
          aria-invalid={code === "invalid_notes" || undefined}
          className={`${control} mt-1 resize-y`}
        />
      </div>
      <div>
        <label htmlFor={ids.tags} className="text-[0.8125rem] text-fg-soft">
          Tags <span className="text-muted">(separate with commas)</span>
        </label>
        <input
          id={ids.tags}
          value={tags}
          onChange={(e) => setTags(e.target.value)}
          placeholder="ramen, day 2"
          aria-invalid={code === "invalid_tags" || undefined}
          className={`${control} mt-1 h-10 py-0`}
        />
      </div>
      {collections.length > 0 && (
        <fieldset>
          <legend className="text-[0.8125rem] text-fg-soft">Collections</legend>
          <div className="mt-1 flex flex-wrap gap-x-4 gap-y-1">
            {collections.map((c) => (
              <label
                key={c.id}
                className="flex min-h-9 cursor-pointer items-center gap-2 text-sm pointer-coarse:min-h-11"
              >
                <input
                  type="checkbox"
                  checked={chosen.has(c.id)}
                  onChange={(e) => {
                    const next = new Set(chosen);
                    if (e.target.checked) next.add(c.id);
                    else next.delete(c.id);
                    setChosen(next);
                  }}
                  className="size-4 accent-fg"
                />
                {c.name}
              </label>
            ))}
          </div>
        </fieldset>
      )}
      {update.isError && (
        <p role="alert" className="text-sm text-danger">
          {errorText(update.error, "Couldn't save your changes. Try again.")}
        </p>
      )}
      <div className="flex justify-end gap-2">
        <button type="button" onClick={onDone} className={smallButton}>
          Cancel
        </button>
        <button
          type="submit"
          disabled={update.isPending}
          className="inline-flex h-9 items-center rounded-lg bg-action px-3.5 text-sm font-medium text-on-action disabled:opacity-50 pointer-coarse:min-h-11"
        >
          {update.isPending ? "Saving…" : "Save"}
        </button>
      </div>
    </form>
  );
}

// ---- places ----
// Library loads never fetch remote previews (no favicons, thumbnails or page
// metadata); only explicit links leave the app.

/** Saved places as place results, so the map and place rows can be reused. */
function placeResult(it: SavedItem): Result {
  return {
    id: `saved-${it.id}`,
    kind: "place",
    title: savedTitle(it),
    url: it.url,
    host: it.host,
    displayUrl: it.url,
    snippet: "",
    sources: [],
    place: {
      lat: it.place!.lat,
      lon: it.place!.lon,
      address: it.place?.address,
      category: it.place?.category,
      openingHours: it.place?.openingHours,
      phone: it.place?.phone,
      website: it.place?.website,
    },
  };
}

export function SavedPlaces({ items }: { items: SavedItem[] }) {
  const prefs = usePrefs();
  const pins = useMemo(
    () => items.filter((it) => it.place && hasCoordinates(it.place)).map(placeResult),
    [items],
  );
  const [selection, select] = useState<{ id: string } | null>(null);
  const list = useRef<HTMLDivElement>(null);
  const map = useRef<HTMLDivElement>(null);
  if (!pins.length) {
    return (
      <SavedEmpty title="No saved places here">
        Places you save from the Maps tab appear on this map.
      </SavedEmpty>
    );
  }
  function reveal(id: string) {
    select({ id });
    const row = list.current?.querySelector<HTMLElement>(`[data-place="${CSS.escape(id)}"]`);
    row?.querySelector<HTMLElement>("[data-result-link]")?.focus({ preventScroll: true });
    row?.scrollIntoView({ block: "nearest" });
  }
  return (
    <div className="grid items-start gap-3 lg:grid-cols-[minmax(18rem,40%)_1fr] lg:gap-6">
      <div ref={list} className="min-w-0 lg:col-start-1 lg:row-start-1">
        <MapSelection
          value={{
            pins,
            selectedId: selection?.id ?? null,
            show: (id) => {
              select({ id });
              map.current?.scrollIntoView({ block: "nearest" });
            },
          }}
        >
          <div className="flex flex-col gap-1">
            {pins.map((r) => (
              <PlaceItem
                key={r.id}
                result={r}
                newTab={prefs.openInNewTab}
                nested
                saveable={false}
              />
            ))}
          </div>
        </MapSelection>
      </div>
      <div
        ref={map}
        role="region"
        aria-label="Map of saved places"
        className="relative isolate row-start-1 h-[clamp(16rem,40svh,26rem)] scroll-mt-20 overflow-hidden rounded-2xl border border-line bg-raised lg:sticky lg:top-20 lg:col-start-2 lg:h-[clamp(20rem,calc(100dvh-20rem),40rem)]"
      >
        <Suspense
          fallback={
            <p className="grid h-full place-items-center text-sm text-muted">Loading map…</p>
          }
        >
          <PlaceMap results={pins} selection={selection} onSelect={reveal} />
        </Suspense>
      </div>
    </div>
  );
}

export function SavedEmpty({
  title,
  children,
  action,
}: {
  title: string;
  children: ReactNode;
  action?: ReactNode;
}) {
  return (
    <div className="rounded-xl border border-dashed border-line px-5 py-10 text-center">
      <Bookmark aria-hidden className="mx-auto size-6 text-muted" />
      <p className="mt-3 font-medium text-fg">{title}</p>
      <p className="mx-auto mt-1 max-w-sm text-sm text-muted">{children}</p>
      {action && <div className="mt-4">{action}</div>}
    </div>
  );
}

export function ClearFilters({ onClear }: { onClear: () => void }) {
  return (
    <button
      type="button"
      onClick={onClear}
      className="inline-flex h-9 items-center gap-1.5 rounded-lg border border-line px-3 text-sm text-fg-soft hover:border-line-strong hover:text-fg pointer-coarse:min-h-11"
    >
      <X aria-hidden className="size-3.5" /> Clear filters
    </button>
  );
}
