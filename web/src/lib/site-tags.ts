import { queryOptions } from "@tanstack/react-query";
import type { DomainTag, DomainTags, ListTag, Result, TagEffect } from "../gen/api";
import { listDomainTags, listTagLists } from "./api";

export const SITE_TAGS: {
  value: DomainTag;
  label: string;
  /** Shown for a dismissed list tag. */
  dismissedLabel: string;
  meaning: string;
  effects: TagEffect[];
  defaultEffect: TagEffect;
}[] = [
  {
    value: "paywall",
    label: "Paywall",
    dismissedLabel: "No paywall",
    meaning: "Usually requires payment to read.",
    effects: ["label", "lower", "hide"],
    defaultEffect: "label",
  },
  {
    value: "consent-wall",
    label: "Cookie wall",
    dismissedLabel: "No cookie wall",
    meaning: "Pushes consent, trackers or pay-or-accept prompts.",
    effects: ["label", "lower", "hide"],
    defaultEffect: "label",
  },
  {
    value: "unreliable",
    label: "Unreliable",
    dismissedLabel: "Not unreliable",
    meaning: "Often wrong, misleading or fabricated.",
    effects: ["label", "lower", "hide"],
    defaultEffect: "lower",
  },
  {
    value: "trusted",
    label: "Trusted",
    dismissedLabel: "Not trusted",
    meaning: "A source you rely on.",
    effects: ["label", "raise"],
    defaultEffect: "raise",
  },
];
export const DEFAULT_TAG_EFFECTS = Object.fromEntries(
  SITE_TAGS.map((t) => [t.value, t.defaultEffect]),
);
export const EFFECT_LABELS: Record<string, string> = {
  label: "Label only",
  lower: "Lower",
  hide: "Hide",
  raise: "Raise",
};
export const domainTagsQuery = queryOptions({ queryKey: ["domain-tags"], queryFn: listDomainTags });
// The bundled lists only change with a new build.
export const tagListsQuery = queryOptions({
  queryKey: ["tag-lists"],
  queryFn: listTagLists,
  staleTime: Infinity,
});

export const oppositeTag = (tag: DomainTag) =>
  tag === "trusted" ? "unreliable" : tag === "unreliable" ? "trusted" : undefined;

export function toggleTag(tags: DomainTag[], tag: DomainTag): DomainTag[] {
  if (tags.includes(tag)) return tags.filter((t) => t !== tag);
  return [...tags.filter((t) => t !== oppositeTag(tag)), tag];
}

/**
 * Policy keys already have their first "www." removed by the server.
 * Preserve any remaining label while normalizing IDNA and trailing dots.
 */
export function canonicalHost(host: string): string {
  const trimmed = host.trim();
  if (!trimmed) return "";
  let normalized = trimmed.toLowerCase();
  try {
    // WHATWG URL applies UTS #46 IDNA (punycode + fullwidth dot mapping).
    normalized = new URL(`https://${trimmed}`).hostname.toLowerCase();
  } catch {
    /* Fall back to basic normalization for invalid host strings. */
  }
  return normalized.replace(/\.$/, "");
}

/** Supply a stored key to an API that removes the first "www." from input. */
export function domainInput(key: string): string {
  return key.startsWith("www.") ? `www.${key}` : key;
}

export function matchingTags(
  host: string,
  sites: DomainTags[] | Map<string, DomainTag[]>,
): DomainTag[] {
  const byDomain =
    sites instanceof Map
      ? new Map([...sites].map(([d, tags]) => [canonicalHost(d), tags]))
      : new Map(sites.map((s) => [canonicalHost(s.domain), s.tags]));
  const tags = new Set<DomainTag>();
  for (
    let domain = canonicalHost(host);
    domain;
    domain = domain.includes(".") ? domain.slice(domain.indexOf(".") + 1) : ""
  ) {
    for (const tag of byDomain.get(domain) ?? []) tags.add(tag);
  }
  return SITE_TAGS.map((t) => t.value).filter((tag) => tags.has(tag));
}

export function tagAction(tags: DomainTag[], effects: Record<DomainTag, TagEffect>) {
  // SITE_TAGS uses the server's tie-breaking order, independent of display order.
  for (const [effect, action] of [
    ["hide", "block"],
    ["lower", "lower"],
    ["raise", "raise"],
  ] as const) {
    const winner = SITE_TAGS.find(({ value }) => tags.includes(value) && effects[value] === effect);
    if (winner) return { tag: winner.value, action };
  }
}

/**
 * The tags a result shows, mirroring applyDomainRules on the server: the
 * owner's tags, plus each list match that no owner tag, dismissal (on the
 * host or a parent) or opposite tag overrides. `listTags` are the matches
 * that apply; `dismissed` those suppressed by a dismissal.
 */
export function resultTags(
  result: Pick<Result, "host" | "listTags">,
  sites: DomainTags[],
): { tags: DomainTag[]; listTags: ListTag[]; dismissed: ListTag[] } {
  const owner = matchingTags(
    result.host,
    new Map(sites.map((s) => [canonicalHost(s.domain), s.tags])),
  );
  const dismissedTags = matchingTags(
    result.host,
    new Map(sites.map((s) => [canonicalHost(s.domain), s.dismissed])),
  );
  const all = new Set(owner);
  const listTags: ListTag[] = [];
  const dismissed: ListTag[] = [];
  for (const t of result.listTags ?? []) {
    if (all.has(t.tag)) continue;
    if (dismissedTags.includes(t.tag)) dismissed.push(t);
    else if (!all.has(oppositeTag(t.tag) ?? t.tag)) {
      all.add(t.tag);
      listTags.push(t);
    }
  }
  return {
    tags: SITE_TAGS.map((t) => t.value).filter((t) => all.has(t)),
    listTags,
    dismissed,
  };
}

/** The domain (the host or a parent) whose dismissal suppresses this tag. */
export function dismissalDomain(host: string, tag: DomainTag, sites: DomainTags[]) {
  for (
    let domain = canonicalHost(host);
    domain;
    domain = domain.includes(".") ? domain.slice(domain.indexOf(".") + 1) : ""
  ) {
    const site = sites.find((s) => canonicalHost(s.domain) === domain);
    if (site?.dismissed.includes(tag)) return site.domain;
  }
}
