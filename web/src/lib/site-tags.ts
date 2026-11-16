import { queryOptions } from "@tanstack/react-query";
import type { DomainTag, DomainTags, TagEffect } from "../gen/api";
import { listDomainTags } from "./api";

export const SITE_TAGS: {
  value: DomainTag;
  label: string;
  meaning: string;
  effects: TagEffect[];
  defaultEffect: TagEffect;
}[] = [
  {
    value: "paywall",
    label: "Paywall",
    meaning: "Usually requires payment to read.",
    effects: ["label", "lower", "hide"],
    defaultEffect: "label",
  },
  {
    value: "consent-wall",
    label: "Cookie wall",
    meaning: "Pushes consent, trackers or pay-or-accept prompts.",
    effects: ["label", "lower", "hide"],
    defaultEffect: "label",
  },
  {
    value: "unreliable",
    label: "Unreliable",
    meaning: "Often wrong, misleading or fabricated.",
    effects: ["label", "lower", "hide"],
    defaultEffect: "lower",
  },
  {
    value: "trusted",
    label: "Trusted",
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

export function toggleTag(tags: DomainTag[], tag: DomainTag): DomainTag[] {
  if (tags.includes(tag)) return tags.filter((t) => t !== tag);
  const opposite = tag === "trusted" ? "unreliable" : tag === "unreliable" ? "trusted" : "";
  return [...tags.filter((t) => t !== opposite), tag];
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
