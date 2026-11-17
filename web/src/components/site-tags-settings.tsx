import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import type { DomainTag, DomainTags } from "../gen/api";
import { putDomainTags } from "../lib/api";
import { invalidateResults } from "../lib/ai";
import { prefsQuery, useUpdatePrefs } from "../lib/queries";
import {
  domainTagsQuery,
  EFFECT_LABELS,
  oppositeTag,
  SITE_TAGS,
  tagListsQuery,
} from "../lib/site-tags";
import { SwitchButton } from "./controls";
import { Select } from "./select";

export function SiteTagsSettings() {
  const qc = useQueryClient();
  const query = useQuery(domainTagsQuery);
  const sites = query.data ?? [];
  // Saving sends every pref, so effects wait for the real ones rather than
  // writing the defaults (lists off included) over them.
  const prefsResult = useQuery(prefsQuery);
  const prefs = prefsResult.data;
  const updatePrefs = useUpdatePrefs();
  const [domain, setDomain] = useState("");
  const [picked, setNote] = useState<Note>("paywall");
  // Dismissals only make sense for tags an enabled list can give.
  const listed = new Set(
    useQuery(tagListsQuery)
      .data?.filter((l) => prefs?.tagLists.includes(l.id))
      .flatMap((l) => l.tags),
  );
  const noteItems = (site?: DomainTags) => [
    ...SITE_TAGS.filter((t) => !site?.tags.includes(t.value)).map((t) => ({
      value: t.value as Note,
      label: t.label,
    })),
    ...SITE_TAGS.filter((t) => listed.has(t.value) && !site?.dismissed.includes(t.value)).map(
      (t) => ({ value: `not:${t.value}` as Note, label: t.dismissedLabel }),
    ),
  ];
  // A dismissal option disappears when its list is switched off.
  const note = noteItems().some((i) => i.value === picked) ? picked : "paywall";
  const save = useMutation({
    mutationFn: putDomainTags,
    onSuccess: (saved) => {
      qc.setQueryData<DomainTags[]>(domainTagsQuery.queryKey, (current = []) =>
        [
          ...current.filter((s) => s.domain !== saved.domain),
          ...(saved.tags.length || saved.dismissed.length ? [saved] : []),
        ].sort((a, b) => a.domain.localeCompare(b.domain)),
      );
      invalidateResults(qc);
      setDomain("");
    },
  });
  function add(e: FormEvent) {
    e.preventDefault();
    if (domain.trim()) {
      // Preserve existing notes when the typed domain already has tags.
      let host = domain.trim().toLowerCase();
      try {
        host = new URL(host.includes("://") ? host : `https://${host}`).hostname
          .replace(/^www\./, "")
          .replace(/\.$/, "");
      } catch {
        /* The server reports invalid domains. */
      }
      save.mutate({
        ...applyNote(
          sites.find((s) => s.domain === host),
          note,
        ),
        domain: domain.trim(),
      });
    }
  }
  return (
    <div className="mt-5 border-t border-line pt-5">
      <h3 className="font-medium text-fg">Tags</h3>
      <p className="mt-1 text-sm leading-relaxed text-muted">
        Tags are your own notes about a site. They show on results, and each tag can also move or
        hide those sites.
      </p>
      {!prefs &&
        (prefsResult.isError ? (
          <p role="alert" className="py-3 text-sm text-danger">
            Couldn't load tag effects.
          </p>
        ) : (
          <p className="py-3 text-sm text-muted">Loading…</p>
        ))}
      {prefs && (
        <div className="divide-y divide-line">
          {SITE_TAGS.map((t) => (
            <div key={t.value} className="flex items-center justify-between gap-3 py-3">
              <div className="min-w-0">
                <p className="text-sm font-medium text-fg">{t.label}</p>
                <p className="mt-0.5 text-sm text-muted">{t.meaning}</p>
              </div>
              <Select
                label={`${t.label} effect`}
                value={prefs.tagEffects[t.value] ?? t.defaultEffect}
                items={t.effects.map((value) => ({ value, label: EFFECT_LABELS[value] }))}
                onChange={(value) =>
                  updatePrefs.mutate({
                    ...prefs,
                    tagEffects: { ...prefs.tagEffects, [t.value]: value },
                  })
                }
                triggerClassName="shrink-0"
              />
            </div>
          ))}
        </div>
      )}
      <p role="status" className="text-sm text-muted">
        {updatePrefs.isPending ? "Saving…" : updatePrefs.isSuccess ? "Saved" : ""}
      </p>
      {updatePrefs.isError && (
        <p role="alert" className="py-2 text-sm text-danger">
          Couldn't save tag effects.
        </p>
      )}
      <TagLists />
      <h4 className="mt-5 text-sm font-medium text-fg">Tagged sites</h4>
      <form onSubmit={add} className="flex flex-wrap gap-2 py-3">
        <label htmlFor="tag-domain" className="sr-only">
          Site to tag
        </label>
        <input
          id="tag-domain"
          value={domain}
          onChange={(e) => {
            setDomain(e.target.value);
            save.reset();
          }}
          placeholder="example.com"
          autoCapitalize="off"
          autoCorrect="off"
          spellCheck={false}
          inputMode="url"
          className="h-10 min-w-0 flex-1 rounded-xl border border-line bg-bg px-3 text-base text-fg placeholder:text-muted sm:text-sm pointer-coarse:min-h-11"
        />
        <Select label="Tag for new site" value={note} onChange={setNote} items={noteItems()} />
        <button
          type="submit"
          disabled={!domain.trim() || save.isPending || !query.data}
          className="h-10 rounded-xl bg-fg px-4 text-sm font-medium text-bg disabled:opacity-50 pointer-coarse:min-h-11"
        >
          Add
        </button>
      </form>
      {query.isPending && <p className="py-3 text-sm text-muted">Loading tagged sites…</p>}
      {query.isError && (
        <p role="alert" className="py-3 text-sm text-danger">
          Couldn't load tagged sites.
        </p>
      )}
      {query.data && sites.length === 0 && (
        <p className="py-3 text-sm text-muted">No tagged sites yet.</p>
      )}
      {sites.map((site) => (
        <div key={site.domain} className="border-t border-line py-3">
          <p className="truncate font-mono text-sm text-fg">{site.domain}</p>
          <div className="mt-2 flex flex-wrap items-center gap-2">
            {SITE_TAGS.filter((t) => site.tags.includes(t.value)).map((t) => (
              <button
                key={t.value}
                type="button"
                disabled={save.isPending}
                aria-label={`Remove ${t.label} from ${site.domain}`}
                onClick={() =>
                  save.mutate({
                    domain: site.domain,
                    tags: site.tags.filter((tag) => tag !== t.value),
                    dismissed: site.dismissed,
                  })
                }
                className="min-h-9 rounded-lg border border-line px-2 text-sm text-fg-soft hover:bg-hover disabled:opacity-50 pointer-coarse:min-h-11"
              >
                {t.label} <span aria-hidden>×</span>
              </button>
            ))}
            {SITE_TAGS.filter((t) => site.dismissed.includes(t.value)).map((t) => (
              <button
                key={`dismissed-${t.value}`}
                type="button"
                disabled={save.isPending}
                aria-label={`Remove ${t.dismissedLabel} from ${site.domain}`}
                title="Overrides lists"
                onClick={() =>
                  save.mutate({
                    domain: site.domain,
                    tags: site.tags,
                    dismissed: site.dismissed.filter((tag) => tag !== t.value),
                  })
                }
                className="min-h-9 rounded-lg border border-dashed border-line px-2 text-sm text-muted hover:bg-hover disabled:opacity-50 pointer-coarse:min-h-11"
              >
                {t.dismissedLabel} <span aria-hidden>×</span>
              </button>
            ))}
            <Select
              label={`Add tag to ${site.domain}`}
              value=""
              onChange={(value) => {
                if (value && !save.isPending) save.mutate(applyNote(site, value));
              }}
              items={[{ value: "", label: "Add tag" }, ...noteItems(site)]}
            />
          </div>
        </div>
      ))}
      <p role="status" className="text-sm text-muted">
        {save.isPending ? "Saving…" : save.isSuccess ? "Saved" : ""}
      </p>
      {save.isError && (
        <p role="alert" className="py-2 text-sm text-danger">
          Couldn't save site tags.
        </p>
      )}
    </div>
  );
}

/** A tag id, or "not:<tag>" for a dismissal ("No paywall") that overrides lists. */
type Note = string;

function applyNote(site: DomainTags | undefined, note: Note): DomainTags {
  const tags = site?.tags ?? [];
  const dismissed = site?.dismissed ?? [];
  const domain = site?.domain ?? "";
  if (note.startsWith("not:")) {
    const tag = note.slice(4) as DomainTag;
    return {
      domain,
      tags: tags.filter((t) => t !== tag),
      dismissed: [...dismissed.filter((t) => t !== tag), tag],
    };
  }
  const tag = note as DomainTag;
  return {
    domain,
    tags: [...tags.filter((t) => t !== tag && t !== oppositeTag(tag)), tag],
    dismissed: dismissed.filter((t) => t !== tag),
  };
}

const DATE = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeZone: "UTC" });

/** Bundled lists: other people's judgements, each off until switched on. */
function TagLists() {
  const query = useQuery(tagListsQuery);
  // Saving sends every pref, so the switches wait for the real ones rather
  // than writing the defaults over them.
  const prefsResult = useQuery(prefsQuery);
  const prefs = prefsResult.data;
  const updatePrefs = useUpdatePrefs();
  function setEnabled(id: string, on: boolean) {
    if (!prefs) return;
    const tagLists = prefs.tagLists.filter((l) => l !== id);
    updatePrefs.mutate({ ...prefs, tagLists: on ? [...tagLists, id] : tagLists });
  }
  return (
    <>
      <h4 className="mt-5 text-sm font-medium text-fg">Lists</h4>
      <p className="mt-1 text-sm leading-relaxed text-muted">
        Lists are other people's judgements. They are off until you turn them on, and your own tags
        always win. They are bundled with ze-search, so turning one on contacts no one.
      </p>
      {(query.isPending || prefsResult.isPending) && !(query.isError || prefsResult.isError) && (
        <p className="py-3 text-sm text-muted">Loading lists…</p>
      )}
      {(query.isError || prefsResult.isError) && (
        <p role="alert" className="py-3 text-sm text-danger">
          Couldn't load lists.
        </p>
      )}
      <div className="divide-y divide-line">
        {prefs &&
          query.data?.map((list) => (
            <div key={list.id} className="flex items-start justify-between gap-4 py-3">
              <div className="min-w-0">
                <p className="text-sm font-medium text-fg">{list.name}</p>
                <p className="mt-0.5 text-sm text-muted">{list.description}</p>
                <p className="mt-1 text-xs text-muted">
                  {list.domains.toLocaleString()} sites · {list.licence} · updated{" "}
                  {DATE.format(new Date(list.generated))} ·{" "}
                  <a
                    href={list.source}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="relative underline decoration-line-strong underline-offset-2 hover:text-fg pointer-coarse:before:absolute pointer-coarse:before:-inset-x-2 pointer-coarse:before:-inset-y-3"
                  >
                    Source
                  </a>
                </p>
              </div>
              <SwitchButton
                checked={prefs.tagLists.includes(list.id)}
                onChange={(on) => setEnabled(list.id, on)}
                label={list.name}
                className="mt-0.5"
              />
            </div>
          ))}
      </div>
      <p role="status" className="text-sm text-muted">
        {updatePrefs.isPending ? "Saving…" : updatePrefs.isSuccess ? "Saved" : ""}
      </p>
      {updatePrefs.isError && (
        <p role="alert" className="py-2 text-sm text-danger">
          Couldn't save lists.
        </p>
      )}
    </>
  );
}
