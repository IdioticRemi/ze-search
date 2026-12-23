import { keepPreviousData, useQuery, useQueryClient } from "@tanstack/react-query";
import { Search, Trash2 } from "lucide-react";
import { useDeferredValue, useState, type FormEvent } from "react";
import type { Bang } from "../gen/api";
import {
  ApiError,
  deleteCustomBang,
  listCustomBangs,
  putCustomBang,
  searchBangs,
} from "../lib/api";
import { useProfileMutation } from "../lib/auth";
import { usePrefs } from "../lib/queries";
import { Favicon } from "./favicon";
import { Section } from "./settings-section";

export function BangsSection() {
  const qc = useQueryClient();
  const prefs = usePrefs();
  const [q, setQ] = useState("");
  const deferred = useDeferredValue(q.trim());
  const results = useQuery({
    queryKey: ["bangs", "search", deferred],
    queryFn: ({ signal }) => searchBangs(deferred, 30, signal),
    placeholderData: keepPreviousData,
    staleTime: 5 * 60_000,
  });
  const custom = useQuery({ queryKey: ["bangs", "custom"], queryFn: listCustomBangs });

  const [draft, setDraft] = useState({ trigger: "", name: "", url: "" });
  const onChanged = (data?: Bang[]) => {
    if (data) qc.setQueryData(["bangs", "custom"], data);
    void qc.invalidateQueries({ queryKey: ["bangs", "search"] });
    // A shortcut to this trigger may have been unavailable until now.
    void qc.invalidateQueries({ queryKey: ["bangs", "lookup"] });
    void qc.invalidateQueries({ queryKey: ["bangs", "shortcut"] });
  };
  const add = useProfileMutation({
    mutationFn: putCustomBang,
    onSuccess: (data) => {
      setDraft({ trigger: "", name: "", url: "" });
      onChanged(data);
    },
  });
  const remove = useProfileMutation({
    mutationFn: deleteCustomBang,
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["bangs"] });
    },
  });

  function onSubmit(e: FormEvent) {
    e.preventDefault();
    add.mutate(draft);
  }

  return (
    <Section
      id="bangs"
      title="Bangs"
      description="Start or end a search with a bang to jump straight to a site, e.g. “!w ada lovelace”. Includes ~11,000 bangs from Kagi's community list."
    >
      <div className="py-4">
        <h3 className="mb-2 text-sm font-medium text-fg">Your bangs</h3>
        {custom.data && custom.data.length > 0 && (
          <ul className="mb-3">
            {custom.data.map((b) => (
              <li key={b.trigger} className="flex items-center gap-3 py-1.5">
                <code className="max-w-[45%] min-w-20 shrink-0 font-mono break-all text-sm text-fg">
                  !{b.trigger}
                </code>
                <span className="min-w-0 flex-1 truncate text-sm text-muted">
                  {b.name} · <span className="font-mono text-[0.78rem]">{b.url}</span>
                </span>
                <button
                  type="button"
                  aria-label={`Delete !${b.trigger}`}
                  onClick={() => remove.mutate(b.trigger)}
                  className="grid size-8 shrink-0 place-items-center rounded-lg text-muted hover:bg-raised hover:text-danger pointer-coarse:size-11"
                >
                  <Trash2 aria-hidden className="size-4" />
                </button>
              </li>
            ))}
          </ul>
        )}
        {remove.isError && (
          <p role="alert" className="mb-3 text-sm text-danger">
            Couldn't delete this bang.
          </p>
        )}
        <form onSubmit={onSubmit} className="grid gap-2 sm:grid-cols-[7rem_minmax(0,1fr)_auto]">
          <label className="sr-only" htmlFor="bang-trigger">
            Trigger
          </label>
          <div className="flex h-10 pointer-coarse:min-h-11 items-center rounded-xl border border-line bg-bg pl-3 focus-within:border-link focus-within:outline-2 focus-within:outline-offset-2 focus-within:outline-link">
            <span aria-hidden className="font-mono text-sm text-muted">
              !
            </span>
            <input
              id="bang-trigger"
              required
              value={draft.trigger}
              onChange={(e) => {
                add.reset();
                setDraft({ ...draft, trigger: e.target.value.toLowerCase().replace(/^!/, "") });
              }}
              placeholder="hn"
              autoCapitalize="off"
              autoCorrect="off"
              spellCheck={false}
              className="h-full min-w-0 flex-1 bg-transparent pr-2 font-mono text-base sm:text-sm text-fg outline-none placeholder:text-muted pointer-coarse:min-h-11"
            />
          </div>
          <label className="sr-only" htmlFor="bang-url">
            URL with {"{q}"}
          </label>
          <input
            id="bang-url"
            required
            type="url"
            inputMode="url"
            value={draft.url}
            onChange={(e) => {
              add.reset();
              setDraft({ ...draft, url: e.target.value });
            }}
            placeholder="https://hn.algolia.com/?q={q}"
            className="h-10 pointer-coarse:min-h-11 min-w-0 rounded-xl border border-line bg-bg px-3 font-mono text-base sm:text-sm text-fg placeholder:text-muted focus-visible:border-link"
          />
          <button
            type="submit"
            disabled={add.isPending}
            className="h-10 pointer-coarse:min-h-11 rounded-xl bg-action px-4 text-sm font-medium text-on-action disabled:opacity-50"
          >
            Add
          </button>
        </form>
        {add.isError ? (
          <p role="alert" className="mt-2 text-sm text-danger">
            {add.error instanceof ApiError ? add.error.message : "Couldn't save this bang."}
          </p>
        ) : (
          <p className="mt-2 text-[0.78rem] text-muted">
            Your bangs override built-in ones with the same trigger.
          </p>
        )}
      </div>

      <div className="py-4">
        <label htmlFor="bang-search" className="mb-2 block text-sm font-medium text-fg">
          Browse all bangs
        </label>
        <div className="flex h-10 pointer-coarse:min-h-11 items-center gap-2 rounded-xl border border-line bg-bg px-3 focus-within:border-link focus-within:outline-2 focus-within:outline-offset-2 focus-within:outline-link">
          <Search aria-hidden className="size-4 text-muted" />
          <input
            id="bang-search"
            type="search"
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder="Trigger, site or domain"
            autoCapitalize="off"
            autoCorrect="off"
            spellCheck={false}
            className="h-full min-w-0 flex-1 bg-transparent text-base sm:text-sm text-fg outline-none placeholder:text-muted pointer-coarse:min-h-11"
          />
        </div>
        <ul
          className={`mt-3 grid gap-x-6 sm:grid-cols-2 ${results.isPlaceholderData ? "opacity-60" : ""}`}
        >
          {(results.data ?? []).map((b) => (
            <li
              key={`${b.source}:${b.trigger}`}
              className="flex min-w-0 items-center gap-2.5 py-1.5"
            >
              <Favicon host={b.domain} enabled={prefs.favicons} cachedOnly />
              <code className="max-w-[50%] shrink-0 font-mono break-all text-sm text-fg">
                !{b.trigger}
              </code>
              <span className="min-w-0 truncate text-sm text-muted">{b.name}</span>
            </li>
          ))}
        </ul>
        {results.data?.length === 0 && (
          <p className="mt-3 text-sm text-muted">No bangs match “{q}”.</p>
        )}
      </div>
    </Section>
  );
}
