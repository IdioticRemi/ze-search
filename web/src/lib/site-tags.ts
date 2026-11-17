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

export function matchingTags(
  host: string,
  sites: DomainTags[] | Map<string, DomainTag[]>,
): DomainTag[] {
  const byDomain = sites instanceof Map ? sites : new Map(sites.map((s) => [s.domain, s.tags]));
  const tags = new Set<DomainTag>();
  for (
    let domain = host;
    domain;
    domain = domain.includes(".") ? domain.slice(domain.indexOf(".") + 1) : ""
  ) {
    for (const tag of byDomain.get(domain) ?? []) tags.add(tag);
  }
  return SITE_TAGS.map((t) => t.value).filter((tag) => tags.has(tag));
}

export function tagAction(tags: DomainTag[], effects: Record<DomainTag, TagEffect>) {
  const values = tags.map((t) => effects[t]);
  return values.includes("hide")
    ? "block"
    : values.includes("lower")
      ? "lower"
      : values.includes("raise")
        ? "raise"
        : undefined;
}

/**
 * The tags a result shows, mirroring the server: the owner's tags, plus list
 * tags that no owner tag, dismissal or opposite owner tag overrides.
 */
export function resultTags(
  result: Pick<Result, "host" | "listTags">,
  sites: DomainTags[],
): { tags: DomainTag[]; listTags: ListTag[] } {
  const owner = matchingTags(result.host, new Map(sites.map((s) => [s.domain, s.tags])));
  const dismissed = matchingTags(result.host, new Map(sites.map((s) => [s.domain, s.dismissed])));
  const listTags = (result.listTags ?? []).filter(
    (t) =>
      !owner.includes(t.tag) &&
      !dismissed.includes(t.tag) &&
      !owner.includes(oppositeTag(t.tag) ?? t.tag),
  );
  const all = new Set([...owner, ...listTags.map((t) => t.tag)]);
  return { tags: SITE_TAGS.map((t) => t.value).filter((t) => all.has(t)), listTags };
}
