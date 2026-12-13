import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import type { ArticlePaywallCheck, DomainTag, DomainTags } from "../gen/api";
import { putDomainTags } from "../lib/api";
import { invalidateResults } from "../lib/ai";
import { useProfileMutation } from "../lib/auth";
import { prefsQuery, useUpdatePrefs } from "../lib/queries";
import {
  domainInput,
  domainTagsQuery,
  EFFECT_LABELS,
  oppositeTag,
  SITE_TAGS,
  tagListsQuery,
} from "../lib/site-tags";
import { SwitchButton } from "./controls";
import { Select } from "./select";

const PAYWALL_CHECK_OPTIONS: { value: ArticlePaywallCheck; label: string }[] = [
  { value: "off", label: "Off" },
  { value: "news", label: "News only" },
  { value: "web_and_news", label: "Web and News" },
];

export function SiteTagsSettings() {
  const qc = useQueryClient();
  const query = useQuery(domainTagsQuery);
  const sites = query.data ?? [];
  const prefsResult = useQuery(prefsQuery);
  const prefs = prefsResult.data;
  const updateEffects = useUpdatePrefs();
  const updatePaywalls = useUpdatePrefs();
  const [domain, setDomain] = useState("");
  const [picked, setNote] = useState<Note>("paywall");
  // Dismissals apply to tags an enabled list can give, plus Paywall when
  // per-article paywall checks are turned on.
  const dismissable = new Set(
    useQuery(tagListsQuery)
      .data?.filter((l) => prefs?.tagLists.includes(l.id))
      .flatMap((l) => l.tags),
  );
  if (prefs?.articlePaywallCheck && prefs.articlePaywallCheck !== "off") {
    dismissable.add("paywall");
  }
  const noteItems = (site?: DomainTags) => [
    ...SITE_TAGS.filter((t) => !site?.tags.includes(t.value)).map((t) => ({
      value: t.value as Note,
      label: t.label,
    })),
    ...SITE_TAGS.filter((t) => dismissable.has(t.value) && !site?.dismissed.includes(t.value)).map(
      (t) => ({ value: `not:${t.value}` as Note, label: t.dismissedLabel }),
    ),
  ];
  // A dismissal option disappears when its list is switched off.
  const note = noteItems().some((i) => i.value === picked) ? picked : "paywall";
  const save = useProfileMutation({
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
    <div className="pt-4">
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
                onChange={(value) => {
                  updateEffects.mutate({ tagEffects: { [t.value]: value } });
                }}
                triggerClassName="shrink-0"
              />
            </div>
          ))}
        </div>
      )}
      <p role="status" className="text-sm text-muted">
        {updateEffects.isPending ? "Saving…" : updateEffects.isSuccess ? "Saved" : ""}
      </p>
      {updateEffects.isError && (
        <p role="alert" className="py-2 text-sm text-danger">
          Couldn't save tag effects.
        </p>
      )}
      {prefs && (
        <div className="mt-4 border-t border-line pt-4">
          <div className="flex flex-wrap items-start justify-between gap-3 py-1">
            <div className="w-full sm:w-auto sm:min-w-0 sm:flex-1">
              <p className="text-sm font-medium text-fg">Check articles for paywalls</p>
              <p className="mt-0.5 text-sm leading-relaxed text-muted">
                Your server automatically opens up to three eligible result links per page to check
                publisher markup. Those sites can see the article URL and your server's IP address,
                even if you never open the result. Some publishers don't mark restricted articles.
              </p>
            </div>
            <Select
              label="Check articles for paywalls"
              align="end"
              value={prefs.articlePaywallCheck ?? "off"}
              items={PAYWALL_CHECK_OPTIONS}
              onChange={(value) => {
                updatePaywalls.mutate({ articlePaywallCheck: value as ArticlePaywallCheck });
              }}
              triggerClassName="mt-0.5 shrink-0"
            />
          </div>
          <p role="status" className="text-sm text-muted">
            {updatePaywalls.isPending ? "Saving…" : updatePaywalls.isSuccess ? "Saved" : ""}
          </p>
          {updatePaywalls.isError && (
            <p role="alert" className="py-2 text-sm text-danger">
              Couldn't save article paywall checks.
            </p>
          )}
        </div>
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
        <Select
          label="Tag for new site"
          value={note}
          onChange={setNote}
          items={noteItems()}
          triggerClassName="min-h-10"
        />
        <button
          type="submit"
          disabled={!domain.trim() || save.isPending || !query.data}
          aria-label="Add tagged site"
          className="h-10 rounded-xl bg-action px-4 text-sm font-medium text-on-action disabled:opacity-50 pointer-coarse:min-h-11"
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
                    domain: domainInput(site.domain),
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
                title="Overrides lists and automatic checks"
                onClick={() =>
                  save.mutate({
                    domain: domainInput(site.domain),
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
                if (value && !save.isPending)
                  save.mutate({ ...applyNote(site, value), domain: domainInput(site.domain) });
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
    updatePrefs.mutate({ tagLists: on ? [...tagLists, id] : tagLists });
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
