import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, ScanSearch, Trash2, Zap } from "lucide-react";
import { useDeferredValue, useRef, useState, type FormEvent, type ReactNode } from "react";
import type { Shortcut } from "../gen/api";
import { ApiError, searchBangs } from "../lib/api";
import { lensesQuery, prefsQuery, useUpdatePrefs } from "../lib/queries";
import {
  iconHost,
  MAX_SHORTCUT_LABEL,
  MAX_SHORTCUTS,
  useShortcutStates,
  type ShortcutState,
} from "../lib/shortcuts";
import { IconButton, Segmented } from "./controls";
import { Favicon } from "./favicon";
import { SaveStatus, Section } from "./settings-section";

type Kind = "bang" | "lens" | "link";

const field =
  "h-10 pointer-coarse:min-h-11 w-full min-w-0 rounded-xl border border-line bg-bg px-3 text-base sm:text-sm text-fg placeholder:text-muted focus-visible:border-link";
const choice =
  "flex min-h-11 w-full min-w-0 items-center gap-2.5 rounded-lg px-2 text-left text-sm text-fg-soft hover:bg-hover hover:text-fg sm:min-h-9 pointer-coarse:min-h-11";

const clip = (label: string) => Array.from(label).slice(0, MAX_SHORTCUT_LABEL).join("");

export function ShortcutsSection() {
  const { data: prefs, isError } = useQuery(prefsQuery);
  const save = useUpdatePrefs();
  const [last, setLast] = useState<Shortcut[]>([]);
  const [adding, setAdding] = useState(false);
  const [announcement, setAnnouncement] = useState("");
  const [kind, setKind] = useState<Kind>("bang");
  const list = useRef<HTMLUListElement>(null);
  const addForm = useRef<HTMLDivElement>(null);
  const shortcuts = prefs?.shortcuts ?? [];
  const states = useShortcutStates(shortcuts);
  const rejected =
    save.error instanceof ApiError && save.error.status === 400 ? save.error.message : null;

  function update(next: Shortcut[], message: string, onSaved?: () => void) {
    setLast(next);
    setAdding(false);
    setAnnouncement(message);
    save.mutate({ shortcuts: next }, { onSuccess: onSaved });
  }

  /** Rows are keyed by position, so their buttons exist before the list updates. */
  const rowButtons = (i: number) =>
    list.current?.children[i]?.querySelectorAll<HTMLButtonElement>("button") ?? [];

  function move(i: number, dir: -1 | 1) {
    const to = i + dir;
    const next = [...shortcuts];
    [next[i], next[to]] = [next[to], next[i]];
    update(next, `${shortcuts[i].label} moved to position ${to + 1} of ${next.length}`);
    // Follow the moved shortcut; at either end only the other direction works.
    const [up, down] = rowButtons(to);
    const same = dir < 0 ? up : down;
    (same?.disabled ? (dir < 0 ? down : up) : same)?.focus();
  }

  function remove(i: number) {
    // The next row slides under this button; after the last row, step back.
    if (i === shortcuts.length - 1)
      (rowButtons(i - 1)[2] ?? document.getElementById("shortcuts"))?.focus();
    update(
      shortcuts.filter((_, j) => j !== i),
      `${shortcuts[i].label} removed`,
    );
  }

  // An add that fills the list keeps the form until it is saved, so a refused
  // link keeps its draft and focus.
  const full = shortcuts.length >= MAX_SHORTCUTS;
  const showAdd = !full || (adding && save.isPending);
  function add(s: Shortcut, onSaved?: () => void) {
    if (full) return;
    update([...shortcuts, s], `${s.label} added`, () => {
      onSaved?.();
      // The form is about to hide; don't take focus from anywhere else.
      if (
        shortcuts.length + 1 >= MAX_SHORTCUTS &&
        addForm.current?.contains(document.activeElement)
      )
        document.getElementById("shortcuts")?.focus();
    });
    setAdding(true);
  }

  return (
    <Section
      id="shortcuts"
      title="Home shortcuts"
      description="Shown under the search box on the home page, on all your devices."
      status={
        <>
          {/* Section announces status changes politely. */}
          <span className="sr-only">{announcement}</span>
          <SaveStatus
            state={rejected ? "idle" : save.status}
            savedAt={save.submittedAt}
            onRetry={() => save.mutate({ shortcuts: last })}
          />
        </>
      }
    >
      {!prefs ? (
        <p className={`py-4 text-sm ${isError ? "text-danger" : "text-muted"}`}>
          {isError ? "Couldn't load shortcuts. Reload the page to try again." : "Loading…"}
        </p>
      ) : (
        <>
          {shortcuts.length === 0 ? (
            <p className="py-4 text-sm text-muted">No shortcuts. The home page hides the row.</p>
          ) : (
            <ul ref={list} aria-label="Shortcuts" className="py-2">
              {shortcuts.map((s, i) => (
                <li key={i} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-1.5">
                  <ShortcutIcon shortcut={s} favicons={prefs.favicons} />
                  <div className="min-w-0 flex-1">
                    <NameInput
                      label={s.label}
                      onRename={(label) =>
                        update(
                          shortcuts.map((old, j) => (j === i ? { ...old, label } : old)),
                          `Renamed to ${label}`,
                        )
                      }
                    />
                    <Target shortcut={s} state={states[i]} />
                  </div>
                  <div className="flex w-full justify-end sm:w-auto">
                    <IconButton
                      label={`Move ${s.label} up`}
                      disabled={i === 0}
                      onClick={() => move(i, -1)}
                    >
                      <ArrowUp aria-hidden className="size-4" />
                    </IconButton>
                    <IconButton
                      label={`Move ${s.label} down`}
                      disabled={i === shortcuts.length - 1}
                      onClick={() => move(i, 1)}
                    >
                      <ArrowDown aria-hidden className="size-4" />
                    </IconButton>
                    <IconButton label={`Remove ${s.label}`} onClick={() => remove(i)}>
                      <Trash2 aria-hidden className="size-4" />
                    </IconButton>
                  </div>
                </li>
              ))}
            </ul>
          )}
          {rejected && (
            <p role="alert" className="py-3 text-sm text-danger">
              Not saved: {rejected}.
            </p>
          )}
          {/* Stays mounted when full, so a refused link keeps its draft. */}
          <div ref={addForm} hidden={!showAdd} className="pb-4">
            <Segmented<Kind>
              label="Add a shortcut"
              value={kind}
              onChange={setKind}
              options={[
                { value: "bang", label: "Bang" },
                { value: "lens", label: "Lens" },
                { value: "link", label: "Link" },
              ]}
            />
            {kind === "bang" && <AddBang favicons={prefs.favicons} onAdd={add} />}
            {kind === "lens" && <AddLens onAdd={add} />}
            {kind === "link" && <AddLink onAdd={add} />}
          </div>
          {!showAdd && (
            <p className="py-4 text-sm text-muted">
              That's the maximum of {MAX_SHORTCUTS} shortcuts. Remove one to add another.
            </p>
          )}
        </>
      )}
    </Section>
  );
}

function ShortcutIcon({ shortcut: s, favicons }: { shortcut: Shortcut; favicons: boolean }) {
  if (s.kind === "link") {
    const host = iconHost(s.url ?? "");
    // Fetched here, by the server, so the home page can use the cached icon.
    return <Favicon key={host} host={host ?? s.label} enabled={!!host && favicons} />;
  }
  const Icon = s.kind === "lens" ? ScanSearch : Zap;
  return <Icon aria-hidden className="mx-[0.1875rem] size-4 shrink-0 text-muted" />;
}

function Target({ shortcut: s, state }: { shortcut: Shortcut; state: ShortcutState }) {
  let target: ReactNode = <span className="font-mono">{s.url}</span>;
  if (s.kind === "bang") target = <span className="font-mono">!{s.trigger}</span>;
  if (s.kind === "lens") target = "Lens";
  return (
    <p className="mt-1 truncate px-2 text-[0.78rem] text-muted">
      {target}
      {state === "missing" && (
        <span className="text-danger"> · Unavailable: this {s.kind} was deleted</span>
      )}
    </p>
  );
}

/** Saves on Enter or when focus leaves; Escape or an empty name keeps the old one. */
function NameInput({ label, onRename }: { label: string; onRename: (label: string) => void }) {
  const [draft, setDraft] = useState<string | null>(null);
  const commit = () => {
    const next = draft?.trim();
    setDraft(null);
    if (next && next !== label) onRename(next);
  };
  return (
    <input
      aria-label={`Name of ${label}`}
      value={draft ?? label}
      maxLength={MAX_SHORTCUT_LABEL}
      autoComplete="off"
      onChange={(e) => setDraft(e.target.value)}
      onBlur={commit}
      onKeyDown={(e) => {
        if (e.nativeEvent.isComposing) return;
        if (e.key === "Enter") commit();
        if (e.key === "Escape") setDraft(null);
      }}
      className="h-8 w-full min-w-0 rounded-lg border border-line bg-transparent px-2 text-base text-fg hover:border-line-strong focus-visible:border-link sm:text-sm pointer-coarse:min-h-11"
    />
  );
}

type AddProps = { onAdd: (s: Shortcut, onSaved?: () => void) => void };

function AddBang({ favicons, onAdd }: AddProps & { favicons: boolean }) {
  const [q, setQ] = useState("");
  // A bare "!" lists popular bangs.
  const term = useDeferredValue(q.trim()) || "!";
  const results = useQuery({
    queryKey: ["bangs", "shortcut", term],
    queryFn: ({ signal }) => searchBangs(term, 6, signal),
    placeholderData: keepPreviousData,
    staleTime: 5 * 60_000,
  });
  return (
    <>
      <input
        type="search"
        aria-label="Find a bang"
        value={q}
        onChange={(e) => setQ(e.target.value)}
        placeholder="Trigger, site or domain"
        autoCapitalize="off"
        autoCorrect="off"
        spellCheck={false}
        className={field}
      />
      <ul aria-label="Bangs to add" className="mt-2 grid gap-x-4 sm:grid-cols-2">
        {(results.data ?? []).map((b) => (
          <li key={`${b.source}:${b.trigger}`} className="min-w-0">
            <button
              type="button"
              aria-label={`Add ${b.name} (!${b.trigger})`}
              onClick={() =>
                onAdd({ kind: "bang", label: clip(b.name) || b.trigger, trigger: b.trigger })
              }
              className={choice}
            >
              <Favicon host={b.domain} enabled={favicons} size="sm" cachedOnly />
              <span className="truncate">{b.name}</span>
              <code className="ml-auto shrink-0 font-mono text-muted">!{b.trigger}</code>
            </button>
          </li>
        ))}
      </ul>
      {results.data?.length === 0 && (
        <p className="mt-2 text-sm text-muted">No bangs match “{q}”.</p>
      )}
      {results.isError && <p className="mt-2 text-sm text-danger">Couldn't load bangs.</p>}
    </>
  );
}

function AddLens({ onAdd }: AddProps) {
  const lenses = useQuery(lensesQuery);
  if (lenses.isError) return <p className="text-sm text-danger">Couldn't load lenses.</p>;
  if (!lenses.data) return <p className="text-sm text-muted">Loading lenses…</p>;
  if (lenses.data.length === 0)
    return <p className="text-sm text-muted">No lenses yet. Create one under Lenses below.</p>;
  return (
    <ul aria-label="Lenses to add" className="grid gap-x-4 sm:grid-cols-2">
      {lenses.data.map((lens) => (
        <li key={lens.id} className="min-w-0">
          <button
            type="button"
            aria-label={`Add ${lens.name}`}
            onClick={() => onAdd({ kind: "lens", label: lens.name, lensId: lens.id })}
            className={choice}
          >
            <ScanSearch aria-hidden className="size-4 shrink-0 text-muted" />
            <span className="truncate">{lens.name}</span>
          </button>
        </li>
      ))}
    </ul>
  );
}

function AddLink({ onAdd }: AddProps) {
  const [name, setName] = useState("");
  const [url, setURL] = useState("");
  function onSubmit(e: FormEvent) {
    e.preventDefault();
    const label = name.trim();
    if (!label) return;
    onAdd({ kind: "link", label, url: url.trim() }, () => {
      setName("");
      setURL("");
    });
  }
  return (
    <form
      onSubmit={onSubmit}
      aria-label="Add a link"
      className="grid gap-2 sm:grid-cols-[10rem_minmax(0,1fr)_auto]"
    >
      <input
        aria-label="Link name"
        required
        maxLength={MAX_SHORTCUT_LABEL}
        value={name}
        onChange={(e) => setName(e.target.value)}
        placeholder="Jellyfin"
        autoComplete="off"
        className={field}
      />
      <input
        type="url"
        maxLength={2048}
        aria-label="Link address"
        required
        value={url}
        onChange={(e) => setURL(e.target.value)}
        placeholder="http://nas:8096"
        autoComplete="off"
        className={`${field} font-mono`}
      />
      <button
        type="submit"
        className="h-10 rounded-xl bg-action px-4 text-sm font-medium text-on-action pointer-coarse:min-h-11"
      >
        Add
      </button>
    </form>
  );
}
