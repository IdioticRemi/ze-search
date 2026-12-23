import { queryOptions, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useEffect, useState, useSyncExternalStore } from "react";
import type { Result, SavedInput, SavedItem, SavedKind, SavedLibrary, SavedRef } from "../gen/api";
import {
  ApiError,
  createSaved,
  createSavedCollection,
  deleteSaved,
  getAuthEpoch,
  listSaved,
  lookupSaved,
  updateSaved,
} from "./api";
import { onAuthReset, useProfileMutation } from "./auth";
import { useSavedInResults } from "./device";

/** The address a result is saved under: the original image for images. */
export function savedKeyFor(r: Result): string {
  return r.kind === "image" && r.image?.originalUrl ? r.image.originalUrl : r.url;
}

export function savedKindFor(r: Result, news = false): SavedKind {
  if (r.kind === "image" || r.kind === "place" || r.kind === "video") return r.kind;
  return news ? "news" : "web";
}

/**
 * The durable part of a result. Thumbnails and image `src` are signed,
 * expiring proxy URLs and are never sent; the server decides from `sources`
 * whether the provider's text may be kept at all.
 */
export function savedInputFor(r: Result, kind: SavedKind): SavedInput {
  const input: SavedInput = { kind, url: r.url, title: r.title, sources: r.sources };
  if (r.snippet) input.snippet = r.snippet;
  if (r.publisher) input.publisher = r.publisher;
  if (r.published) input.published = r.published;
  if (r.image?.originalUrl) {
    input.image = { originalUrl: r.image.originalUrl };
    if (r.image.width && r.image.height) {
      input.image.width = r.image.width;
      input.image.height = r.image.height;
    }
  }
  if (r.place) {
    const p = r.place;
    input.place = {
      lat: p.lat,
      lon: p.lon,
      category: p.category,
      address: p.address,
      openingHours: p.openingHours,
      phone: p.phone,
      website: p.website,
    };
  }
  if (r.video && (r.video.durationSec || r.video.author)) {
    input.video = { durationSec: r.video.durationSec, author: r.video.author };
  }
  return input;
}

export const savedLibraryQuery = queryOptions({
  queryKey: ["saved", "library"],
  queryFn: ({ signal }) => listSaved(signal),
  staleTime: 30_000,
});

// ---- batched saved-state lookup ----

type Waiter = {
  url: string;
  resolve: (ref: SavedRef | null) => void;
  reject: (e: unknown) => void;
};
type Batch = { epoch: number; waiters: Waiter[] };
let batch: Batch | null = null;
const LOOKUP_CHUNK = 200;

async function flush(b: Batch) {
  if (batch === b) batch = null;
  const urls = [...new Set(b.waiters.map((w) => w.url))];
  try {
    if (b.epoch !== getAuthEpoch()) {
      throw new ApiError(409, "profile_mismatch", "profile changed before lookup could run");
    }
    const found = new Map<string, SavedRef>();
    for (let i = 0; i < urls.length; i += LOOKUP_CHUNK) {
      const res = await lookupSaved(urls.slice(i, i + LOOKUP_CHUNK));
      for (const ref of res.saved) found.set(ref.url, ref);
    }
    for (const w of b.waiters) w.resolve(found.get(w.url) ?? null);
  } catch (err) {
    for (const w of b.waiters) w.reject(err);
  }
}

/**
 * Resolves one result's saved state. Every lookup made in the same task (a
 * page of results rendering) shares a single request.
 */
function loadSavedRef(url: string): Promise<SavedRef | null> {
  const epoch = getAuthEpoch();
  return new Promise((resolve, reject) => {
    if (!batch || batch.epoch !== epoch) {
      const b: Batch = { epoch, waiters: [] };
      batch = b;
      setTimeout(() => void flush(b), 0);
    }
    batch.waiters.push({ url, resolve, reject });
  });
}

export const savedRefKey = (url: string) => ["saved", "ref", url] as const;

export const savedRefQuery = (url: string) =>
  queryOptions({
    queryKey: savedRefKey(url),
    queryFn: () => loadSavedRef(url),
    staleTime: 5 * 60_000,
    retry: (count, err) => err instanceof ApiError && err.status === 0 && count < 1,
  });

export function refFromItem(url: string, it: SavedItem): SavedRef {
  return {
    url,
    id: it.id,
    collectionIds: it.collectionIds,
    annotated: !!it.notes || it.tags.length > 0,
  };
}

/** Refreshes every saved view except the ref the caller just set exactly. */
export function invalidateSaved(qc: QueryClient, exceptUrl?: string) {
  void qc.invalidateQueries({
    queryKey: ["saved"],
    predicate: (q) => !(q.queryKey[1] === "ref" && q.queryKey[2] === exceptUrl),
  });
}

// ---- tiny announcement store (rendered once by <SavedNotices />) ----

export type SavedNotice = { id: number; text: string; error: boolean };
let notice: SavedNotice | null = null;
let noticeSeq = 0;
let noticeTimer: ReturnType<typeof setTimeout> | undefined;
const noticeListeners = new Set<() => void>();

function setNotice(next: SavedNotice | null, ms = 0) {
  notice = next;
  clearTimeout(noticeTimer);
  if (next) noticeTimer = setTimeout(() => setNotice(null), ms);
  for (const fn of noticeListeners) fn();
}

export function announceSaved(text: string, error = false) {
  setNotice({ id: ++noticeSeq, text, error }, error ? 6000 : 2500);
}

// A notice names the previous profile's items: drop it on sign-out or switch.
onAuthReset(() => setNotice(null));

export function useSavedNotice(): SavedNotice | null {
  return useSyncExternalStore(
    (cb) => {
      noticeListeners.add(cb);
      return () => noticeListeners.delete(cb);
    },
    () => notice,
  );
}

function failure(err: unknown, fallback: string): string {
  if (err instanceof ApiError && err.code !== "internal" && err.status !== 0) return err.message;
  if (err instanceof ApiError && err.status === 0) return `${fallback} Check your connection.`;
  return fallback;
}

// ---- mutations for one result's toggle ----

type RefCtx = { prev: SavedRef | null | undefined };

/**
 * Optimistic save/remove/collections for one result. Each change shows at
 * once, is rolled back if the server refuses it, and is bound to the profile
 * that started it.
 */
export function useSavedToggle(url: string) {
  const qc = useQueryClient();
  const key = savedRefKey(url);
  const snapshot = async (): Promise<RefCtx> => {
    await qc.cancelQueries({ queryKey: key, exact: true });
    return { prev: qc.getQueryData<SavedRef | null>(key) };
  };
  const rollback = (ctx: RefCtx | undefined) => {
    // Nothing known before (lookup failed or was cancelled): ask again rather
    // than caching a guess.
    if (ctx?.prev === undefined) void qc.resetQueries({ queryKey: key, exact: true });
    else qc.setQueryData(key, ctx.prev);
  };
  // After a failure the ref itself is refetched too.
  const settle = (err: unknown) => invalidateSaved(qc, err ? undefined : url);
  const scope = { id: `saved:${url}` };

  const save = useProfileMutation({
    scope,
    mutationFn: (input: SavedInput) => createSaved(input),
    onMutate: async () => {
      const ctx = await snapshot();
      const optimistic: SavedRef = { url, id: 0, collectionIds: [], annotated: false };
      qc.setQueryData(key, optimistic);
      announceSaved("Saved to All saved");
      return ctx;
    },
    onSuccess: (item) => qc.setQueryData(key, refFromItem(url, item)),
    onError: (err, _input, ctx) => {
      rollback(ctx);
      announceSaved(failure(err, "Couldn't save."), true);
    },
    onSettled: (_d, err) => settle(err),
  });

  const remove = useProfileMutation({
    scope,
    mutationFn: (id: number) => deleteSaved(id),
    onMutate: async () => {
      const ctx = await snapshot();
      qc.setQueryData(key, null);
      announceSaved("Removed from saved");
      return ctx;
    },
    // A change queued before this one may have written the ref back; a
    // re-save started since (id 0, or a new id) is left alone.
    onSuccess: (_d, id) =>
      qc.setQueryData<SavedRef | null>(key, (ref) => (ref?.id === id ? null : ref)),
    onError: (err, _id, ctx) => {
      // Already gone elsewhere is what the user asked for.
      if (err instanceof ApiError && err.status === 404) return;
      rollback(ctx);
      announceSaved(failure(err, "Couldn't remove."), true);
    },
    onSettled: (_d, err) => settle(err),
  });

  // Membership changes send only what changed, so a change made in another
  // tab (or still pending here) is never overwritten.
  const setMembership = useProfileMutation({
    scope,
    mutationFn: ({ id, collectionId, on }: { id: number; collectionId: number; on: boolean }) =>
      updateSaved(
        id,
        on ? { addCollectionIds: [collectionId] } : { removeCollectionIds: [collectionId] },
      ),
    onMutate: async ({ collectionId, on }) => {
      const ctx = await snapshot();
      if (ctx.prev) {
        const rest = ctx.prev.collectionIds.filter((c) => c !== collectionId);
        qc.setQueryData(key, { ...ctx.prev, collectionIds: on ? [...rest, collectionId] : rest });
      }
      return ctx;
    },
    onSuccess: (item) => qc.setQueryData(key, refFromItem(url, item)),
    onError: (err, _v, ctx) => {
      rollback(ctx);
      announceSaved(failure(err, "Couldn't change collections."), true);
    },
    onSettled: (_d, err) => settle(err),
  });

  // Creating and filing is one request (one server transaction) owned by the
  // toggle, so it completes even if the popover is closed while it runs.
  const fileInNew = useProfileMutation({
    scope,
    mutationFn: ({ id, name }: { id: number; name: string }) => createSavedCollection(name, id),
    onSuccess: (collection) => {
      qc.setQueryData<SavedRef | null>(key, (ref) =>
        ref && !ref.collectionIds.includes(collection.id)
          ? { ...ref, collectionIds: [...ref.collectionIds, collection.id] }
          : ref,
      );
      qc.setQueryData(savedLibraryQuery.queryKey, (lib) =>
        lib && !lib.collections.some((c) => c.id === collection.id)
          ? { ...lib, collections: [...lib.collections, collection] }
          : lib,
      );
      announceSaved(`Added to ${collection.name}`);
    },
    onError: (err) => announceSaved(failure(err, "Couldn't add the collection."), true),
    // Refetch the ref too: only the collection came back, and notes may have
    // changed elsewhere (they decide whether removal asks first).
    onSettled: () => invalidateSaved(qc),
  });

  return { save, remove, setMembership, fileInNew };
}

export function useCreateCollection() {
  const qc = useQueryClient();
  return useProfileMutation({
    mutationFn: (name: string) => createSavedCollection(name),
    onSuccess: (c) => {
      qc.setQueryData(savedLibraryQuery.queryKey, (lib) =>
        lib ? { ...lib, collections: [...lib.collections, c] } : lib,
      );
    },
    onSettled: () => void qc.invalidateQueries({ queryKey: savedLibraryQuery.queryKey }),
  });
}

/** Lowercased text used by the library's local search (never sent anywhere). */
export function savedSearchText(it: SavedItem, collectionNames: string[]): string {
  return [
    it.title,
    it.url,
    it.host,
    it.snippet,
    it.publisher,
    it.notes,
    it.place?.address,
    it.place?.category,
    it.video?.author,
    ...it.tags,
    ...collectionNames,
  ]
    .filter(Boolean)
    .join("\n")
    .toLowerCase();
}

/**
 * Every whitespace-separated term must appear somewhere in the item. With
 * `wordStart`, "rust" finds "rustls" but not "trust".
 */
export function matchesSavedQuery(text: string, q: string, wordStart = false): boolean {
  const terms = q
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean)
    .map((t) => t.replace(/^#/, ""));
  return terms.every((t) => (wordStart ? startsWord(text, t) : text.includes(t)));
}

// Scripts without letter case (Chinese, Japanese, ...) don't space their words,
// so any position there counts as a word start, and two characters is a word.
const CASED = /^[\p{Lu}\p{Ll}\p{N}]/u;

function startsWord(text: string, term: string): boolean {
  for (let i = text.indexOf(term); i !== -1; i = text.indexOf(term, i + 1)) {
    if (i === 0 || !CASED.test(text[i - 1]) || !CASED.test(term)) return true;
  }
  return false;
}

export function savedTitle(it: SavedItem): string {
  if (it.title) return it.title;
  try {
    const u = new URL(it.url);
    const path = u.pathname === "/" ? "" : decodeURI(u.pathname);
    return `${it.host}${path}`;
  } catch {
    return it.url;
  }
}

// ---- matches on the results page ----

const OPERATORS =
  /(^|\s)(?:-?(?:site|inurl|allinurl|intitle|allintitle|intext|allintext|filetype|ext|lang|before|after|related|cache):(?:"[^"]*"|\S*)|-"[^"]*"|-\S+)/gi;

// Left out on both sides, or "https" would match every item.
const URL_PREFIX = /^https?:\/\/(www\.)?|^www\./i;

// Words a question adds around its subject; the item rarely repeats them.
const FILLER = new Set(
  "and are can did does for from has how into not the was what when where which who why will with you your".split(
    " ",
  ),
);

/** The words of a web search worth looking up in the library, without operators. */
export function savedQueryTerms(q: string): string[] {
  const words = q
    .replace(OPERATORS, " ")
    .split(/\s+/)
    .map((w) => w.toLowerCase().replace(/^[+#"'“”‘’()[\].,;:?!]+|["'“”‘’()[\].,;:?!]+$/g, ""))
    .map((w) => w.replace(URL_PREFIX, "").replace(/['’]s$|\/+$/, ""))
    .filter((w) => /[\p{L}\p{N}]/u.test(w) && !FILLER.has(w) && !/^\p{L}+n['’]t$/u.test(w))
    .filter((w) => w.length > (CASED.test(w) ? 2 : 1));
  return [...new Set(words)];
}

const TRACKING = /^(?:utm_.*|(?:fb|g|d|y)clid|msclkid|mc_[ce]id|igshid|ref_src)$/i;

/** Mirrors the server's saved identity (urlnorm.Parse), to spot a page already in the results. */
function pageKey(raw: string): string {
  try {
    const u = new URL(raw);
    const host = u.hostname.replace(/\.$/, "").replace(/^www\./, "");
    const query = [...u.searchParams]
      .filter(([k]) => !TRACKING.test(k))
      .map((pair) => new URLSearchParams([pair]).toString())
      .sort();
    return `${host}:${u.port}${u.pathname.replace(/\/+$/, "")}?${query.join("&")}`;
  } catch {
    return raw;
  }
}

export const MAX_SAVED_MATCHES = 3;
export type SavedMatches = {
  items: SavedItem[];
  /** Finds these items, and any others that match, in the Saved route. */
  q: string;
};

/** The saved items to show beside `results`, best first, or null for none. */
export function findSavedMatches(
  lib: SavedLibrary,
  q: string,
  results: Result[],
  omittedHosts: string[] = [],
): SavedMatches | null {
  const terms = savedQueryTerms(q);
  if (terms.length === 0) return null;
  const query = terms.join(" ");
  const names = new Map(lib.collections.map((c) => [c.id, c.name]));
  const visible = new Set(results.map((r) => pageKey(savedKeyFor(r))));
  const omitted = omittedHosts.map((h) => h.replace(/^www\./, ""));
  const items = lib.items
    .filter(
      (it) =>
        // Its save toggle already shows it is saved; only a note adds something.
        (it.notes.trim() ||
          !visible.has(pageKey((it.kind === "image" && it.image?.originalUrl) || it.url))) &&
        !omitted.some((h) => it.host === h || it.host.endsWith(`.${h}`)) &&
        matchesSavedQuery(
          savedSearchText(
            { ...it, url: it.url.replace(URL_PREFIX, "") },
            it.collectionIds.map((id) => names.get(id) ?? ""),
          ),
          query,
          true,
        ),
    )
    .map((it) => {
      const own = [it.title, it.notes, ...it.tags].join("\n").toLowerCase();
      return { it, score: terms.filter((t) => matchesSavedQuery(own, t, true)).length };
    })
    .sort((a, b) => b.score - a.score) // stable: newest first within a score
    .slice(0, MAX_SAVED_MATCHES)
    .map(({ it }) => it);
  return items.length ? { items, q: query } : null;
}

/**
 * Library matches for the results on screen. They are decided once, when a
 * search's results first render, so a library or switch that changes later
 * (even in another tab) never moves results under the pointer.
 */
export function useSavedMatches({
  searchKey,
  q,
  eligible,
  results,
  placeholder,
  omittedHosts,
}: {
  searchKey: string;
  q: string;
  eligible: boolean;
  /** This search's own results, once they render. */
  results: Result[] | undefined;
  /** The previous search's results are still on screen, so its matches stay too. */
  placeholder: boolean;
  omittedHosts: string[];
}): SavedMatches | null {
  const qc = useQueryClient();
  const enabled = useSavedInResults() && eligible;
  const library = useQuery({ ...savedLibraryQuery, enabled });
  // The observer outlives a search, so each one retries a failed or stale library.
  useEffect(() => {
    if (enabled) void qc.prefetchQuery(savedLibraryQuery);
  }, [qc, enabled, searchKey]);
  const [shown, setShown] = useState<{ key: string | null; matches: SavedMatches | null }>({
    key: null,
    matches: null,
  });
  if (results && shown.key !== searchKey) {
    const lib = enabled && !library.isError ? library.data : undefined;
    setShown({
      key: searchKey,
      matches: lib ? findSavedMatches(lib, q, results, omittedHosts) : null,
    });
  } else if (!results && !placeholder && shown.key !== null) {
    setShown({ key: null, matches: null });
  }
  return shown.matches;
}
