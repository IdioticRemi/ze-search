import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import type { Lens, LensInput } from "../gen/api";
import { ApiError, createLens, deleteLens, getAuthEpoch, updateLens } from "../lib/api";
import { invalidateResults } from "../lib/ai";
import { lensesQuery } from "../lib/queries";
import { Section } from "./settings-section";

const STARTERS: LensInput[] = [
  {
    name: "Forums",
    domains: ["reddit.com", "news.ycombinator.com", "lobste.rs", "stackexchange.com"],
  },
  {
    name: "Docs",
    domains: ["developer.mozilla.org", "pkg.go.dev", "docs.python.org", "learn.microsoft.com"],
  },
];
const control =
  "min-h-11 w-full rounded-lg border border-line bg-bg px-3 py-2 text-base text-fg sm:text-sm";
const button =
  "min-h-11 rounded-lg border border-line px-3 text-sm text-fg-soft hover:border-line-strong disabled:opacity-50";

export function LensesSection() {
  const qc = useQueryClient();
  const lenses = useQuery(lensesQuery);
  const [editing, setEditing] = useState<number | null>(null);
  const [name, setName] = useState("");
  const [domains, setDomains] = useState("");
  const [notice, setNotice] = useState("");
  const nameRef = useRef<HTMLInputElement>(null);
  const domainsRef = useRef<HTMLTextAreaElement>(null);
  const changed = () => {
    void qc.invalidateQueries({ queryKey: lensesQuery.queryKey });
    invalidateResults(qc);
  };
  const save = useMutation({
    mutationFn: ({ id, input }: { id: number | null; input: LensInput; starter?: boolean }) =>
      id === null ? createLens(input) : updateLens(id, input),
    onMutate: () => {
      setNotice("");
      return { epoch: getAuthEpoch() };
    },
    onSuccess: (_data, { starter }, ctx) => {
      if (ctx && ctx.epoch !== getAuthEpoch()) return;
      if (!starter) {
        setEditing(null);
        setName("");
        setDomains("");
      }
      setNotice("Saved");
      changed();
    },
  });
  const remove = useMutation({
    mutationFn: deleteLens,
    onMutate: () => {
      save.reset();
      setNotice("");
      return { epoch: getAuthEpoch() };
    },
    onSuccess: (_data, id, ctx) => {
      if (ctx && ctx.epoch !== getAuthEpoch()) return;
      if (editing === id) {
        setEditing(null);
        setName("");
        setDomains("");
        save.reset();
      }
      changed();
      setNotice("Deleted");
    },
  });
  function edit(lens: Lens) {
    save.reset();
    setNotice("");
    setEditing(lens.id);
    setName(lens.name);
    setDomains(lens.domains.join("\n"));
    nameRef.current?.focus();
  }
  const code = save.error instanceof ApiError ? save.error.code : undefined;
  const nameInvalid = code === "invalid_name" || code === "duplicate_name";
  const domainsInvalid = code === "invalid_domains";
  useEffect(() => {
    // The fields must be enabled again before focus can announce the error.
    if (nameInvalid) nameRef.current?.focus();
    if (domainsInvalid) domainsRef.current?.focus();
  }, [nameInvalid, domainsInvalid]);
  return (
    <Section id="lenses" title="Lenses" description="Saved sets of sites to search within.">
      <div className="space-y-4 py-4">
        <p className="text-sm text-muted">
          Lens searches send your query and selected sites to your search providers.
        </p>
        {lenses.isPending && (
          <p role="status" className="text-sm text-muted">
            Loading lenses…
          </p>
        )}
        {lenses.isError && (
          <p role="alert" className="text-sm text-danger">
            Couldn't load lenses.{" "}
            <button
              type="button"
              onClick={() => void lenses.refetch()}
              className="min-h-11 text-link hover:underline"
            >
              Try again
            </button>
          </p>
        )}
        {lenses.data?.length === 0 && (
          <div className="space-y-2">
            <p className="text-sm text-muted">
              No lenses yet. Start with a set of forums or documentation sites.
            </p>
            <div className="flex flex-wrap gap-2">
              {STARTERS.map((starter) => (
                <button
                  key={starter.name}
                  type="button"
                  className={button}
                  disabled={save.isPending || remove.isPending}
                  onClick={() => save.mutate({ id: null, input: starter, starter: true })}
                >
                  Add {starter.name}
                </button>
              ))}
            </div>
          </div>
        )}
        {!!lenses.data?.length && (
          <ul className="divide-y divide-line">
            {lenses.data.map((lens) => (
              <li key={lens.id} className="flex flex-wrap items-start gap-2 py-3">
                <div className="min-w-0 flex-1">
                  <p className="text-sm font-medium text-fg">{lens.name}</p>
                  <p className="mt-1 font-mono text-xs break-words text-muted">
                    {lens.domains.join(", ")}
                  </p>
                </div>
                <button
                  type="button"
                  className={button}
                  aria-label={`Edit ${lens.name}`}
                  disabled={save.isPending || remove.isPending}
                  onClick={() => edit(lens)}
                >
                  Edit
                </button>
                <button
                  type="button"
                  className={button}
                  aria-label={`Delete ${lens.name}`}
                  disabled={remove.isPending || save.isPending}
                  onClick={() => remove.mutate(lens.id)}
                >
                  {remove.isPending && remove.variables === lens.id ? "Deleting…" : "Delete"}
                </button>
              </li>
            ))}
          </ul>
        )}
        {remove.isError && (
          <p role="alert" className="text-sm text-danger">
            Couldn't delete this lens.
          </p>
        )}
        <form
          aria-label={editing === null ? "Create lens" : "Edit lens"}
          method="post"
          onSubmit={(event) => {
            event.preventDefault();
            if (save.isPending || remove.isPending) return;
            save.mutate({
              id: editing,
              input: {
                name,
                domains: domains
                  .split(/\r?\n/)
                  .map((domain) => domain.trim())
                  .filter(Boolean),
              },
            });
          }}
          className="space-y-3"
        >
          <div>
            <label htmlFor="lens-name" className="mb-1 block text-sm font-medium">
              Name (required)
            </label>
            <input
              ref={nameRef}
              id="lens-name"
              name="name"
              required
              disabled={save.isPending || remove.isPending}
              maxLength={30}
              value={name}
              aria-invalid={nameInvalid}
              aria-describedby={nameInvalid ? "lens-error" : "lens-name-hint"}
              onChange={(event) => {
                save.reset();
                setNotice("");
                setName(event.target.value);
              }}
              className={control}
            />
            <p id="lens-name-hint" className="mt-1 text-xs text-muted">
              1 to 30 characters.
            </p>
          </div>
          <div>
            <label htmlFor="lens-domains" className="mb-1 block text-sm font-medium">
              Domains (required)
            </label>
            <p id="lens-domains-hint" className="mb-1 text-xs text-muted">
              1 to 10 domains, one per line. Pasted URLs work too. Subdomains are included.
            </p>
            <textarea
              ref={domainsRef}
              id="lens-domains"
              name="domains"
              required
              disabled={save.isPending || remove.isPending}
              rows={4}
              value={domains}
              autoCapitalize="none"
              autoCorrect="off"
              spellCheck={false}
              aria-invalid={domainsInvalid}
              aria-describedby={
                domainsInvalid ? "lens-domains-hint lens-error" : "lens-domains-hint"
              }
              onChange={(event) => {
                save.reset();
                setNotice("");
                setDomains(event.target.value);
              }}
              className={`${control} font-mono`}
            />
          </div>
          {save.isError && (
            <p id="lens-error" role="alert" className="text-sm text-danger">
              {save.error instanceof ApiError ? save.error.message : "Couldn't save this lens."}
            </p>
          )}
          <div className="flex flex-wrap items-center gap-3">
            <button
              type="submit"
              disabled={save.isPending || remove.isPending}
              className="min-h-11 rounded-lg bg-fg px-4 text-sm font-medium text-bg disabled:opacity-50"
            >
              {save.isPending ? "Saving…" : editing === null ? "Create lens" : "Save lens"}
            </button>
            {editing !== null && (
              <button
                type="button"
                className={button}
                disabled={save.isPending || remove.isPending}
                onClick={() => {
                  setEditing(null);
                  setName("");
                  setDomains("");
                  save.reset();
                  setNotice("");
                }}
              >
                Cancel
              </button>
            )}
            <span role="status" className="text-sm text-muted">
              {notice}
            </span>
          </div>
        </form>
      </div>
    </Section>
  );
}
