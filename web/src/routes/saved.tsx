import { useQuery } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { List, Map as MapIcon } from "lucide-react";
import { useEffect, useMemo } from "react";
import { SessionErrorScreen, SignInGate } from "../components/auth-views";
import { Logo, SettingsLink } from "../components/chrome";
import { ErrorState } from "../components/results";
import {
  ClearFilters,
  CollectionHeader,
  CollectionsNav,
  SavedEmpty,
  SavedFilters,
  SavedList,
  SavedPlaces,
} from "../components/saved-library";
import type { SavedKind } from "../gen/api";
import { ApiError } from "../lib/api";
import { useAuthSession } from "../lib/auth";
import { matchesSavedQuery, savedLibraryQuery, savedSearchText } from "../lib/saved";
import type { SavedRouteParams } from "../router";

export function SavedPage() {
  const {
    session,
    keyMode,
    modeKnown,
    authenticated,
    waitingForSession,
    error,
    isFetching,
    refetch,
  } = useAuthSession();
  if (waitingForSession) return <div className="min-h-dvh" />;
  if (!modeKnown) {
    return (
      <SessionErrorScreen error={error} retrying={isFetching} onRetry={() => void refetch()} />
    );
  }
  if (keyMode && !authenticated) {
    return <SignInGate returnTo={`${window.location.pathname}${window.location.search}`} />;
  }
  // Key by profile so a switch discards drafts and cached views at once.
  return <Library key={session?.profileId ?? "none"} />;
}

function Library() {
  const params = useSearch({ from: "/saved" });
  const navigate = useNavigate({ from: "/saved" });
  const library = useQuery(savedLibraryQuery);
  const set = (patch: Partial<SavedRouteParams>) =>
    void navigate({ search: (prev) => ({ ...prev, ...patch }), replace: true });

  useEffect(() => {
    document.title = "Saved – ze-search";
  }, []);

  const lib = library.data;
  const activeId = params.c ? Number(params.c) : null;
  const collection = lib?.collections.find((c) => c.id === activeId) ?? null;
  const names = useMemo(() => new Map(lib?.collections.map((c) => [c.id, c.name]) ?? []), [lib]);

  // Narrow step by step: collection → (text, tag) → type, so type counts
  // describe the rest of the selection.
  const inCollection = useMemo(
    () =>
      (lib?.items ?? []).filter((it) => !collection || it.collectionIds.includes(collection.id)),
    [lib, collection],
  );
  const q = params.q ?? "";
  const matching = useMemo(
    () =>
      inCollection.filter(
        (it) =>
          (!params.tag || it.tags.some((t) => t.toLowerCase() === params.tag!.toLowerCase())) &&
          (!q.trim() ||
            matchesSavedQuery(
              savedSearchText(
                it,
                it.collectionIds.map((id) => names.get(id) ?? ""),
              ),
              q,
            )),
      ),
    [inCollection, params.tag, q, names],
  );
  const kinds = useMemo(() => {
    const m = new Map<SavedKind, number>();
    for (const it of matching) m.set(it.kind, (m.get(it.kind) ?? 0) + 1);
    return m;
  }, [matching]);
  const visible = params.kind ? matching.filter((it) => it.kind === params.kind) : matching;
  const tags = useMemo(() => {
    const seen = new Map<string, string>();
    for (const it of inCollection) for (const t of it.tags) seen.set(t.toLowerCase(), t);
    // The active tag stays visible (and can be turned off) even with no matches.
    if (params.tag && !seen.has(params.tag.toLowerCase()))
      seen.set(params.tag.toLowerCase(), params.tag);
    return [...seen.values()].sort((a, b) => a.localeCompare(b));
  }, [inCollection, params.tag]);
  const placeCount = visible.filter((it) => it.place).length;
  const places = params.view === "places";
  const filtered = !!(q.trim() || params.tag || params.kind);

  return (
    <div className="min-h-dvh">
      <header className="sticky top-0 z-20 border-b border-line bg-bg">
        <div className="safe-area-x mx-auto flex max-w-[80rem] items-center gap-3 py-2.5 [--page-gutter:0.75rem] sm:[--page-gutter:1.5rem] md:gap-8">
          <div className="shrink-0 md:w-48">
            <Logo />
          </div>
          <h1 className="min-w-0 flex-1 truncate text-lg font-semibold text-fg">Saved</h1>
          <SettingsLink />
        </div>
      </header>
      <div className="safe-area-x mx-auto flex max-w-[80rem] flex-col gap-4 pt-4 pb-16 sm:[--page-gutter:1.5rem] md:flex-row md:gap-8">
        {lib && (
          <aside className="min-w-0 md:sticky md:top-20 md:w-48 md:shrink-0 md:self-start">
            <CollectionsNav
              library={lib}
              active={collection?.id ?? null}
              hrefFor={(id) => ({ c: id === null ? undefined : String(id) })}
            />
          </aside>
        )}
        <main className={`min-w-0 flex-1 ${places ? "" : "md:max-w-[46rem]"}`}>
          {library.isPending && (
            <p role="status" className="py-6 text-sm text-muted">
              Loading your saved items…
            </p>
          )}
          {library.isError && !lib && (
            <ErrorState
              title="Couldn't load your saved items"
              message={
                library.error instanceof ApiError
                  ? library.error.message
                  : "Something went wrong. Try again."
              }
              onRetry={() => void library.refetch()}
              retrying={library.isFetching}
            />
          )}
          {lib && (
            <div className="space-y-4">
              {collection && (
                <CollectionHeader
                  key={collection.id}
                  collection={collection}
                  count={inCollection.length}
                  onDeleted={() => set({ c: undefined })}
                />
              )}
              {lib.items.length === 0 ? (
                <SavedEmpty
                  title="Nothing saved yet"
                  action={
                    // Filters left in the address would hide the next item saved.
                    filtered && (
                      <ClearFilters
                        onClear={() => set({ q: undefined, tag: undefined, kind: undefined })}
                      />
                    )
                  }
                >
                  Use the bookmark on any result to keep it here. Your library stays on this server
                  and searching it never reaches a search provider.
                </SavedEmpty>
              ) : (
                <>
                  <SavedFilters
                    text={q}
                    onText={(v) => set({ q: v || undefined })}
                    kind={params.kind}
                    kinds={kinds}
                    onKind={(kind) =>
                      set({ kind, view: kind && kind !== "place" ? undefined : params.view })
                    }
                    tags={tags}
                    tag={params.tag}
                    onTag={(tag) => set({ tag })}
                  />
                  <div className="flex min-h-11 items-center justify-between gap-3">
                    <p className="text-sm text-muted" role="status" aria-live="polite">
                      {visible.length} {visible.length === 1 ? "item" : "items"}
                      {places && ` · ${placeCount} on the map`}
                    </p>
                    {(placeCount > 0 || places) && (
                      <div
                        role="group"
                        aria-label="View"
                        className="flex rounded-lg border border-line p-0.5"
                      >
                        {[
                          { id: undefined, label: "List", icon: List },
                          { id: "places" as const, label: "Map", icon: MapIcon },
                        ].map((v) => (
                          <button
                            key={v.label}
                            type="button"
                            aria-pressed={params.view === v.id}
                            onClick={() => set({ view: v.id })}
                            className={`inline-flex min-h-8 items-center gap-1.5 rounded-md px-2.5 text-sm pointer-coarse:min-h-11 ${params.view === v.id ? "bg-raised font-medium text-fg" : "text-fg-soft hover:text-fg"}`}
                          >
                            <v.icon aria-hidden className="size-3.5" />
                            {v.label}
                          </button>
                        ))}
                      </div>
                    )}
                  </div>
                  {visible.length === 0 ? (
                    collection && inCollection.length === 0 ? (
                      <SavedEmpty title="This collection is empty">
                        Add results with the arrow next to the bookmark on any saved result, or from
                        Edit on an item in All saved.
                      </SavedEmpty>
                    ) : (
                      <SavedEmpty
                        title="Nothing matches"
                        action={
                          filtered && (
                            <ClearFilters
                              onClear={() => set({ q: undefined, tag: undefined, kind: undefined })}
                            />
                          )
                        }
                      >
                        Try other words, or clear the filters.
                      </SavedEmpty>
                    )
                  ) : places ? (
                    <SavedPlaces items={visible} />
                  ) : (
                    <SavedList
                      items={visible}
                      collections={lib.collections}
                      onTag={(tag) => set({ tag })}
                    />
                  )}
                </>
              )}
            </div>
          )}
        </main>
      </div>
    </div>
  );
}
