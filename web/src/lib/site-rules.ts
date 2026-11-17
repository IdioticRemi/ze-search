import { queryOptions, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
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
import { createDomainRule, deleteDomainRule, listDomainRules, putDomainTags } from "./api";
import { invalidateResults } from "./ai";
import {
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
export const domainRulesQuery = queryOptions({
  queryKey: ["domain-rules"],
  queryFn: listDomainRules,
});

export function matchingRule(host: string, rules: DomainRule[] | Map<string, DomainRule>) {
  const byDomain = rules instanceof Map ? rules : new Map(rules.map((r) => [r.domain, r]));
  for (
    let domain = host;
    domain;
    domain = domain.includes(".") ? domain.slice(domain.indexOf(".") + 1) : ""
  ) {
    const rule = byDomain.get(domain);
    if (rule) return rule;
  }
}

/** Use the provider page positions, even when the visible page is already ranked. */
function preview(
  results: Result[],
  rules: DomainRule[],
  sites: DomainTags[],
  effects: Record<DomainTag, TagEffect>,
): Result[] {
  const byDomain = new Map(rules.map((r) => [r.domain, r]));
  return results
    .map((result, i) => {
      const rule = matchingRule(result.host, byDomain)?.action;
      // listTags stay as the server sent them: every list match.
      const { tags } = resultTags(result, sites);
      const action = rule ?? tagAction(tags, effects);
      return {
        result: { ...result, rule, tags },
        action,
        tier: action === "pin" ? 0 : action === "lower" ? 2 : 1,
        key: (result.originalIndex ?? i) - (action === "raise" ? 4.5 : 0),
      };
    })
    .filter(({ action }) => action !== "block")
    .sort((a, b) => a.tier - b.tier || a.key - b.key)
    .map(({ result }) => result);
}

type Change = {
  domain: string;
  action?: DomainAction;
  previous?: DomainRule;
  undo?: boolean;
  restorePage?: SearchResponse;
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
  candidates?: Result[];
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
  useLayoutEffect(() => {
    activeVisit.current = visit.number;
  }, [visit.number]);
  const mutation = useMutation({
    mutationFn: async (change: Change) => {
      if (change.tags !== undefined)
        return putDomainTags({
          domain: change.domain,
          tags: change.tags,
          dismissed: change.dismissed ?? [],
        });
      if (change.action) return createDomainRule({ domain: change.domain, action: change.action });
      if (change.previous) await deleteDomainRule(change.previous.id);
    },
    onMutate: async (change) => {
      await qc.cancelQueries({ queryKey: ["search"] });
      await qc.cancelQueries({ queryKey: domainRulesQuery.queryKey });
      await qc.cancelQueries({ queryKey: domainTagsQuery.queryKey });
      const previousRules = qc.getQueryData(domainRulesQuery.queryKey) ?? [];
      const previousSites = qc.getQueryData(domainTagsQuery.queryKey) ?? [];
      const previousPage = qc.getQueryData<SearchResponse>(change.searchKey);
      const next =
        change.tags !== undefined
          ? previousRules
          : previousRules.filter((r) => r.domain !== change.domain);
      if (change.tags === undefined && change.action)
        next.push({
          id: change.previous?.id ?? -1,
          domain: change.domain,
          action: change.action,
          createdAt: "",
        });
      qc.setQueryData(domainRulesQuery.queryKey, next);
      const nextSites =
        change.tags === undefined
          ? previousSites
          : previousSites.filter((s) => s.domain !== change.domain);
      if (change.tags?.length || change.dismissed?.length)
        nextSites.push({
          domain: change.domain,
          tags: change.tags ?? [],
          dismissed: change.dismissed ?? [],
        });
      qc.setQueryData(domainTagsQuery.queryKey, nextSites);
      if (change.restorePage) qc.setQueryData(change.searchKey, change.restorePage);
      else if (previousPage) {
        const candidates = [...previousPage.results];
        for (const candidate of change.candidates ?? []) {
          if (!candidates.some((r) => r.id === candidate.id)) candidates.push(candidate);
        }
        const results = preview(candidates, next, nextSites, prefs.tagEffects);
        qc.setQueryData(change.searchKey, {
          ...previousPage,
          results,
          hidden: Math.max(
            0,
            (previousPage.hidden ?? 0) + previousPage.results.length - results.length,
          ),
        });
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
          change: change.undo ? undefined : { ...change, restorePage: previousPage },
        });
      return { previousRules, previousSites, previousPage };
    },
    onError: (_error, change, ctx) => {
      if (ctx) {
        qc.setQueryData(domainRulesQuery.queryKey, ctx.previousRules);
        qc.setQueryData(domainTagsQuery.queryKey, ctx.previousSites);
        qc.setQueryData(change.searchKey, ctx.previousPage);
      }
      if (activeVisit.current === change.visit)
        setNotice({
          identity: change.identity,
          text: `Couldn't save ${change.tags !== undefined ? "tags" : "the rule"} for ${change.domain}`,
        });
    },
    onSuccess: (saved, change) => {
      if (saved && "tags" in saved) {
        qc.setQueryData<DomainTags[]>(domainTagsQuery.queryKey, (current = []) => [
          ...current.filter((s) => s.domain !== saved.domain),
          ...(saved.tags.length || saved.dismissed.length ? [saved] : []),
        ]);
        invalidateResults(qc);
        return;
      }
      qc.setQueryData<DomainRule[]>(domainRulesQuery.queryKey, (current = []) =>
        saved
          ? [...current.filter((r) => r.domain !== saved.domain), saved]
          : current.filter((r) => r.domain !== change.domain),
      );
      invalidateResults(qc);
    },
  });
  return {
    rules,
    sites,
    pending: mutation.isPending || !rulesQuery.data || !tagsQuery.data,
    toggleTag: (result: Result, tag: DomainTag) => {
      // Unchecking a list's tag dismisses it where the list matched, so it
      // stays off for that domain and its subdomains; checking it again
      // removes that dismissal. Otherwise the owner's own tag on this host
      // is toggled.
      const own = sites.find((s) => s.domain === result.host)?.tags ?? [];
      const applied = own.includes(tag) ? undefined : resultTags(result, sites);
      const listed = applied?.listTags.find((t) => t.tag === tag);
      const restored = applied?.dismissed.some((t) => t.tag === tag)
        ? dismissalDomain(result.host, tag, sites)
        : undefined;
      const domain = listed?.domain ?? restored ?? result.host;
      const site = sites.find((s) => s.domain === domain);
      const previousTags = site?.tags ?? [];
      const previousDismissed = site?.dismissed ?? [];
      const tags = listed || restored ? previousTags : toggleTag(previousTags, tag);
      const dismissed = listed
        ? [...previousDismissed, tag]
        : previousDismissed.filter((t) => t !== tag);
      // A dismissal on another parent, or a list behind the owner's own tag,
      // can keep the box as it was: say so instead of claiming a change.
      const nextSites = [...sites.filter((s) => s.domain !== domain), { domain, tags, dismissed }];
      const wasOn = own.includes(tag) || !!listed;
      const isOn = resultTags(result, nextSites).tags.includes(tag);
      const label = SITE_TAGS.find((t) => t.value === tag)?.label;
      const outcome =
        wasOn === isOn
          ? isOn
            ? `Removed your ${label} tag, but a list still tags ${result.host}`
            : `${label} is still dismissed on ${dismissalDomain(result.host, tag, nextSites)}`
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
          candidates: [
            ...(notice?.change?.restorePage?.results.filter((r) => r.host === domain) ?? []),
            result,
          ],
        });
    },
    change: (host: string, action?: DomainAction) => {
      const domain = action ? host : (matchingRule(host, rules)?.domain ?? host);
      if (rulesQuery.data)
        mutation.mutate({
          domain,
          action,
          previous: rules.find((r) => r.domain === domain),
          searchKey,
          identity: searchIdentity,
          visit: visit.number,
          candidates: notice?.change?.restorePage?.results.filter((r) => r.host === host),
        });
    },
    notice: notice?.identity === searchIdentity ? notice : undefined,
    undo: () => {
      const change = notice?.change;
      if (change)
        mutation.mutate({
          domain: change.domain,
          action: change.previous?.action,
          previous: rules.find((r) => r.domain === change.domain),
          undo: true,
          restorePage: change.restorePage,
          searchKey: change.searchKey,
          identity: change.identity,
          visit: change.visit,
          tags: change.tags !== undefined ? (change.previousTags ?? []) : undefined,
          previousTags: change.tags,
          dismissed: change.previousDismissed,
          previousDismissed: change.dismissed,
          tag: change.tag,
        });
    },
  };
}
