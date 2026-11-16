import { queryOptions, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useLayoutEffect, useRef, useState } from "react";
import type { DomainAction, DomainRule, Result, SearchResponse } from "../gen/api";
import { createDomainRule, deleteDomainRule, listDomainRules } from "./api";
import { invalidateResults } from "./ai";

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

export function matchingRule(host: string, rules: DomainRule[]) {
  const byDomain = new Map(rules.map((r) => [r.domain, r]));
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
function preview(results: Result[], rules: DomainRule[]): Result[] {
  return results
    .map((result, i) => {
      const rule = matchingRule(result.host, rules)?.action;
      return {
        result: { ...result, rule },
        tier: rule === "pin" ? 0 : rule === "lower" ? 2 : 1,
        key: (result.originalIndex ?? i) - (rule === "raise" ? 4.5 : 0),
      };
    })
    .filter(({ result }) => result.rule !== "block")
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
};
export function useSiteRules(searchKey: readonly unknown[], searchIdentity: string) {
  const qc = useQueryClient();
  const rulesQuery = useQuery(domainRulesQuery);
  const rules = rulesQuery.data ?? [];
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
      if (change.action) return createDomainRule({ domain: change.domain, action: change.action });
      if (change.previous) await deleteDomainRule(change.previous.id);
    },
    onMutate: async (change) => {
      await qc.cancelQueries({ queryKey: ["search"] });
      await qc.cancelQueries({ queryKey: domainRulesQuery.queryKey });
      const previousRules = qc.getQueryData(domainRulesQuery.queryKey) ?? [];
      const previousPage = qc.getQueryData<SearchResponse>(change.searchKey);
      const next = previousRules.filter((r) => r.domain !== change.domain);
      if (change.action)
        next.push({
          id: change.previous?.id ?? -1,
          domain: change.domain,
          action: change.action,
          createdAt: "",
        });
      qc.setQueryData(domainRulesQuery.queryKey, next);
      if (change.restorePage) qc.setQueryData(change.searchKey, change.restorePage);
      else if (previousPage)
        qc.setQueryData(change.searchKey, {
          ...previousPage,
          results: preview(previousPage.results, next),
          hidden:
            (previousPage.hidden ?? 0) +
            previousPage.results.filter((r) => matchingRule(r.host, next)?.action === "block")
              .length,
        });
      const verb: Record<string, string> = {
        pin: "Pinned",
        raise: "Raised",
        lower: "Lowered",
        block: "Blocked",
      };
      if (activeVisit.current === change.visit)
        setNotice({
          identity: change.identity,
          text: change.undo
            ? `Restored the rule for ${change.domain}`
            : `${change.action ? verb[change.action] : "Removed rule for"} ${change.domain}`,
          change: change.undo ? undefined : { ...change, restorePage: previousPage },
        });
      return { previousRules, previousPage };
    },
    onError: (_error, change, ctx) => {
      if (ctx) {
        qc.setQueryData(domainRulesQuery.queryKey, ctx.previousRules);
        qc.setQueryData(change.searchKey, ctx.previousPage);
      }
      if (activeVisit.current === change.visit)
        setNotice({
          identity: change.identity,
          text: `Couldn't save the rule for ${change.domain}`,
        });
    },
    onSuccess: (saved, change) => {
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
    pending: mutation.isPending || !rulesQuery.data,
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
        });
    },
  };
}
