import {
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
  type InfiniteData,
} from "@tanstack/react-query";
import { useLayoutEffect, useRef, useState } from "react";
import type {
  DomainAction,
  DomainRule,
  DomainTag,
  DomainTags,
  Result,
  SearchResponse,
  TagEffect,
} from "../gen/api";
import {
  ApiError,
  createDomainRule,
  deleteDomainRule,
  getActiveProfileHeader,
  getAuthEpoch,
  listDomainRules,
  putDomainTags,
  withProfileHeader,
} from "./api";
import { invalidateResults } from "./ai";
import {
  canonicalHost,
  domainInput,
  dismissalDomain,
  domainTagsQuery,
  resultTags,
  SITE_TAGS,
  tagAction,
  toggleTag,
} from "./site-tags";
import { usePrefs } from "./queries";

export const RULE_ACTIONS: { value: DomainAction; label: string }[] = [
  { value: "pin", label: "Pin" },
  { value: "raise", label: "Raise" },
  { value: "lower", label: "Lower" },
  { value: "block", label: "Block" },
];
export const RANK_LABELS = { pin: "Pinned", raise: "Raised", lower: "Lowered" };
export function isRankEffect(effect?: string): effect is keyof typeof RANK_LABELS {
  return effect === "pin" || effect === "raise" || effect === "lower";
}
export const domainRulesQuery = queryOptions({
  queryKey: ["domain-rules"],
  queryFn: listDomainRules,
});

export function matchingRule(host: string, rules: DomainRule[] | Map<string, DomainRule>) {
  const byDomain =
    rules instanceof Map
      ? new Map([...rules].map(([d, r]) => [canonicalHost(d), r]))
      : new Map(rules.map((r) => [canonicalHost(r.domain), r]));
  for (
    let domain = canonicalHost(host);
    domain;
    domain = domain.includes(".") ? domain.slice(domain.indexOf(".") + 1) : ""
  ) {
    const rule = byDomain.get(domain);
    if (rule) return rule;
  }
}

function affected(result: Result, domain: string) {
  const host = canonicalHost(result.host);
  const target = canonicalHost(domain);
  return (
    result.kind !== "place" &&
    host !== "" &&
    target !== "" &&
    (host === target || host.endsWith(`.${target}`))
  );
}

/** Use the provider page positions, even when the visible page is already ranked. */
function preview(
  results: Result[],
  domain: string,
  rules: DomainRule[],
  sites: DomainTags[],
  effects: Record<DomainTag, TagEffect>,
): Result[] {
  const byDomain = new Map(rules.map((r) => [canonicalHost(r.domain), r]));
  return results
    .map((result) => {
      if (!affected(result, domain)) return result;
      const rule = matchingRule(result.host, byDomain);
      // listTags stay as the server sent them: every list match.
      const { tags, listTags } = resultTags(result, sites);
      const cause = rule ? undefined : tagAction(tags, effects);
      const action = rule?.action ?? cause?.action;
      return {
        ...result,
        rule: rule?.action,
        tags,
        effect: action,
        effectTag: cause?.tag,
        effectSource: rule?.domain ?? listTags.find((match) => match.tag === cause?.tag)?.list,
      };
    })
    .map((result, i) => {
      const index = result.originalIndex ?? i;
      const action = result.effect;
      return {
        result,
        action,
        tier: action === "pin" ? 0 : action === "lower" ? 2 : 1,
        key: index - (action === "raise" ? 4.5 : 0),
      };
    })
    .filter(({ action }) => action !== "block")
    .sort((a, b) => a.tier - b.tier || a.key - b.key)
    .map(({ result }) => result);
}

type ResultPages = SearchResponse | InfiniteData<SearchResponse>;
type HiddenPages = Map<unknown, Result[]>;
type HiddenSnapshot = { revision: number | undefined; pages: HiddenPages };

function previewPage(
  page: SearchResponse,
  candidates: Result[],
  domain: string,
  rules: DomainRule[],
  sites: DomainTags[],
  effects: Record<DomainTag, TagEffect>,
): { response: SearchResponse; hidden: Result[] } {
  const all = [...page.results, ...candidates.filter((r) => affected(r, domain))];
  const results = preview(all, domain, rules, sites, effects);
  const shown = new Set(results.map((r) => r.id));
  return {
    response: { ...page, results, hidden: page.hidden + page.results.length - results.length },
    hidden: [
      ...candidates.filter((r) => !affected(r, domain)),
      ...all.filter((r) => !shown.has(r.id)),
    ],
  };
}

type Change = {
  domain: string;
  action?: DomainAction;
  previous?: DomainRule;
  undo?: boolean;
  searchKey: readonly unknown[];
  identity: string;
  visit: number;
  tags?: DomainTag[];
  previousTags?: DomainTag[];
  dismissed?: DomainTag[];
  previousDismissed?: DomainTag[];
  tag?: DomainTag;
  /** Set when the click didn't change what the result shows. */
  outcome?: string;
  /** Bound synchronously when the mutation is queued so profile switches cannot retarget it. */
  epoch: number;
  profileId: string | null;
};
function tagNotice(change: Change) {
  const tag = change.tag ?? "";
  const label = SITE_TAGS.find((t) => t.value === tag)?.label;
  const dismissedNow = change.dismissed?.includes(tag);
  const dismissedBefore = change.previousDismissed?.includes(tag);
  if (change.undo) return `Restored tags for ${change.domain}`;
  if (change.outcome) return change.outcome;
  if (dismissedNow && !dismissedBefore) return `Dismissed ${label} for ${change.domain}`;
  if (change.tags?.includes(tag)) return `Tagged ${change.domain} as ${label}`;
  if (dismissedBefore) return `Showing ${label} from lists again for ${change.domain}`;
  return `Removed ${label} tag from ${change.domain}`;
}

export function useSiteRules(searchKey: readonly unknown[], searchIdentity: string) {
  const qc = useQueryClient();
  const rulesQuery = useQuery(domainRulesQuery);
  const rules = rulesQuery.data ?? [];
  const tagsQuery = useQuery(domainTagsQuery);
  const sites = tagsQuery.data ?? [];
  const prefs = usePrefs();
  const [notice, setNotice] = useState<{ identity: string; text: string; change?: Change }>();
  const [visit, setVisit] = useState({ identity: searchIdentity, number: 0 });
  if (visit.identity !== searchIdentity) {
    setVisit({ identity: searchIdentity, number: visit.number + 1 });
    setNotice(undefined);
  }
  const activeVisit = useRef(0);
  // The response omits hidden rows. Keep the ones this visit observed so a
  // later edit can restore all of them in their own pages, even during a refresh.
  const knownHidden = useRef<HiddenSnapshot | undefined>(undefined);
  useLayoutEffect(() => {
    activeVisit.current = visit.number;
    knownHidden.current = undefined;
  }, [visit.number]);
  const mutation = useMutation({
    networkMode: "always",
    scope: { id: "site-rules" },
    mutationFn: async (change: Change) => {
      if (change.epoch !== getAuthEpoch()) {
        throw new ApiError(409, "profile_mismatch", "profile changed before save could run");
      }
      if (change.tags !== undefined) {
        const body = {
          domain: domainInput(change.domain),
          tags: change.tags,
          dismissed: change.dismissed ?? [],
        };
        return withProfileHeader(change.profileId, () => putDomainTags(body));
      }
      if (change.action) {
        const body = { domain: domainInput(change.domain), action: change.action };
        return withProfileHeader(change.profileId, () => createDomainRule(body));
      }
      if (change.previous) {
        await withProfileHeader(change.profileId, () => deleteDomainRule(change.previous!.id));
      }
    },
    onMutate: async (change) => {
      const epoch = change.epoch;
      if (epoch !== getAuthEpoch()) {
        return {
          epoch,
          aborted: true as const,
          previousRules: [] as DomainRule[],
          previousSites: [] as DomainTags[],
          previousPage: undefined as ResultPages | undefined,
          previousHidden: undefined as Map<unknown, Result[]> | undefined,
        };
      }
      await qc.cancelQueries({ queryKey: ["search"] });
      await qc.cancelQueries({ queryKey: ["paywall-checks"] });
      await qc.cancelQueries({ queryKey: domainRulesQuery.queryKey });
      await qc.cancelQueries({ queryKey: domainTagsQuery.queryKey });
      if (epoch !== getAuthEpoch()) {
        return {
          epoch,
          aborted: true as const,
          previousRules: [] as DomainRule[],
          previousSites: [] as DomainTags[],
          previousPage: undefined as ResultPages | undefined,
          previousHidden: undefined as Map<unknown, Result[]> | undefined,
        };
      }
      const previousRules = qc.getQueryData(domainRulesQuery.queryKey) ?? [];
      const previousSites = qc.getQueryData(domainTagsQuery.queryKey) ?? [];
      const previousPage = qc.getQueryData<ResultPages>(change.searchKey);
      const revision = qc.getQueryState(change.searchKey)?.dataUpdateCount;
      // A fresh server response may hide a different set of rows behind the same cursor.
      const previousHidden =
        activeVisit.current === change.visit && knownHidden.current?.revision === revision
          ? knownHidden.current?.pages
          : undefined;
      const changeDomain = canonicalHost(change.domain);
      const next =
        change.tags !== undefined
          ? previousRules
          : previousRules.filter((r) => canonicalHost(r.domain) !== changeDomain);
      if (change.tags === undefined && change.action)
        next.push({
          id: change.previous?.id ?? -1,
          domain: changeDomain,
          action: change.action,
          createdAt: "",
        });
      qc.setQueryData(domainRulesQuery.queryKey, next);
      const nextSites =
        change.tags === undefined
          ? previousSites
          : previousSites.filter((s) => canonicalHost(s.domain) !== changeDomain);
      if (change.tags?.length || change.dismissed?.length)
        nextSites.push({
          domain: changeDomain,
          tags: change.tags ?? [],
          dismissed: change.dismissed ?? [],
        });
      qc.setQueryData(domainTagsQuery.queryKey, nextSites);
      if (previousPage) {
        const nextHidden: HiddenPages = new Map();
        const previewOne = (page: SearchResponse, pageParam?: unknown) => {
          const { response, hidden } = previewPage(
            page,
            previousHidden?.get(pageParam) ?? [],
            change.domain,
            next,
            nextSites,
            prefs.tagEffects,
          );
          if (hidden.length) nextHidden.set(pageParam, hidden);
          return response;
        };
        qc.setQueryData(
          change.searchKey,
          "pages" in previousPage
            ? {
                ...previousPage,
                pages: previousPage.pages.map((page, i) =>
                  previewOne(page, previousPage.pageParams[i]),
                ),
              }
            : previewOne(previousPage),
        );
        if (activeVisit.current === change.visit)
          knownHidden.current = {
            revision: qc.getQueryState(change.searchKey)?.dataUpdateCount,
            pages: nextHidden,
          };
      }
      const verb: Record<string, string> = {
        pin: "Pinned",
        raise: "Raised",
        lower: "Lowered",
        block: "Blocked",
      };
      if (activeVisit.current === change.visit)
        setNotice({
          identity: change.identity,
          text:
            change.tags !== undefined
              ? tagNotice(change)
              : change.undo
                ? `Restored the rule for ${change.domain}`
                : `${change.action ? verb[change.action] : "Removed rule for"} ${change.domain}`,
          change: change.undo ? undefined : change,
        });
      return {
        epoch,
        aborted: false as const,
        previousRules,
        previousSites,
        previousPage,
        previousHidden,
      };
    },
    onError: (_error, change, ctx) => {
      if (!ctx || ctx.aborted || ctx.epoch !== getAuthEpoch()) return;
      qc.setQueryData(domainRulesQuery.queryKey, ctx.previousRules);
      qc.setQueryData(domainTagsQuery.queryKey, ctx.previousSites);
      qc.setQueryData(change.searchKey, ctx.previousPage);
      if (activeVisit.current === change.visit)
        knownHidden.current = ctx.previousHidden && {
          revision: qc.getQueryState(change.searchKey)?.dataUpdateCount,
          pages: ctx.previousHidden,
        };
      if (activeVisit.current === change.visit)
        setNotice({
          identity: change.identity,
          text: `Couldn't save ${change.tags !== undefined ? "tags" : "the rule"} for ${change.domain}`,
        });
    },
    onSuccess: (saved, change, ctx) => {
      if (!ctx || ctx.aborted || ctx.epoch !== getAuthEpoch()) return;
      if (saved && "tags" in saved) {
        const savedDomain = canonicalHost(saved.domain);
        qc.setQueryData<DomainTags[]>(domainTagsQuery.queryKey, (current = []) => [
          ...current.filter((s) => canonicalHost(s.domain) !== savedDomain),
          ...(saved.tags.length || saved.dismissed.length ? [saved] : []),
        ]);
        invalidateResults(qc);
        return;
      }
      const changeDomain = canonicalHost(change.domain);
      const savedDomain = saved ? canonicalHost(saved.domain) : "";
      qc.setQueryData<DomainRule[]>(domainRulesQuery.queryKey, (current = []) =>
        saved
          ? [...current.filter((r) => canonicalHost(r.domain) !== savedDomain), saved]
          : current.filter((r) => canonicalHost(r.domain) !== changeDomain),
      );
      invalidateResults(qc);
    },
  });
  return {
    rules,
    sites,
    saving: mutation.isPending,
    pending: mutation.isPending || !rulesQuery.data || !tagsQuery.data,
    toggleTag: (result: Result, tag: DomainTag) => {
      // The box shows the owner's tag on this host or a list's tag that
      // applies. Unchecking a list's tag dismisses it where the list matched,
      // so it stays off for that domain and its subdomains. Checking a
      // dismissed one removes the dismissal when that is enough to bring it
      // back; otherwise (another dismissal, or the owner's opposite tag) the
      // owner's own tag on this host is set, which beats both.
      const hostKey = canonicalHost(result.host);
      const at = (domain: string, from = sites) => {
        const key = canonicalHost(domain);
        return (
          from.find((s) => canonicalHost(s.domain) === key) ?? {
            domain: key,
            tags: [],
            dismissed: [],
          }
        );
      };
      const shown = (from: DomainTags[]) =>
        at(hostKey, from).tags.includes(tag) ||
        resultTags(result, from).listTags.some((t) => t.tag === tag);
      const own = at(hostKey).tags.includes(tag);
      const listed = own
        ? undefined
        : resultTags(result, sites).listTags.find((t) => t.tag === tag);
      const restored = dismissalDomain(hostKey, tag, sites);
      let next: DomainTags;
      if (listed) {
        const site = at(listed.domain);
        next = {
          ...site,
          domain: canonicalHost(site.domain),
          dismissed: [...site.dismissed, tag],
        };
      } else {
        const site = restored && !own ? at(restored) : undefined;
        const restore = site && {
          ...site,
          domain: canonicalHost(site.domain),
          dismissed: site.dismissed.filter((t) => t !== tag),
        };
        if (
          restore &&
          shown([...sites.filter((s) => canonicalHost(s.domain) !== restore.domain), restore])
        ) {
          next = restore;
        } else {
          const host = at(hostKey);
          next = {
            domain: hostKey,
            tags: toggleTag(host.tags, tag),
            dismissed: host.dismissed.filter((t) => t !== tag),
          };
        }
      }
      const { domain, tags, dismissed } = next;
      const previous = at(domain);
      const previousTags = previous.tags;
      const previousDismissed = previous.dismissed;
      // Removing the owner's tag can leave a list's tag showing.
      const label = SITE_TAGS.find((t) => t.value === tag)?.label;
      const outcome =
        own && shown([...sites.filter((s) => canonicalHost(s.domain) !== domain), next])
          ? `Removed your ${label} tag, but a list still tags ${result.host}`
          : undefined;
      if (rulesQuery.data && tagsQuery.data)
        mutation.mutate({
          domain,
          tags,
          previousTags,
          dismissed,
          previousDismissed,
          tag,
          outcome,
          searchKey,
          identity: searchIdentity,
          visit: visit.number,
          epoch: getAuthEpoch(),
          profileId: getActiveProfileHeader(),
        });
    },
    change: (host: string, action?: DomainAction) => {
      const norm = canonicalHost(host);
      const domain = action ? norm : (matchingRule(norm, rules)?.domain ?? norm);
      const domainKey = canonicalHost(domain);
      if (rulesQuery.data)
        mutation.mutate({
          domain: domainKey,
          action,
          previous: rules.find((r) => canonicalHost(r.domain) === domainKey),
          searchKey,
          identity: searchIdentity,
          visit: visit.number,
          epoch: getAuthEpoch(),
          profileId: getActiveProfileHeader(),
        });
    },
    notice: notice?.identity === searchIdentity ? notice : undefined,
    undo: () => {
      const change = notice?.change;
      if (change)
        mutation.mutate({
          domain: canonicalHost(change.domain),
          action: change.previous?.action,
          previous: rules.find((r) => canonicalHost(r.domain) === canonicalHost(change.domain)),
          undo: true,
          searchKey: change.searchKey,
          identity: change.identity,
          visit: change.visit,
          tags: change.tags !== undefined ? (change.previousTags ?? []) : undefined,
          previousTags: change.tags,
          dismissed: change.previousDismissed,
          previousDismissed: change.dismissed,
          tag: change.tag,
          epoch: getAuthEpoch(),
          profileId: getActiveProfileHeader(),
        });
    },
  };
}

export type SiteRules = ReturnType<typeof useSiteRules>;
