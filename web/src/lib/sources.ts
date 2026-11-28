import type { Result } from "../gen/api";

// Matches built-in provider display names; Degraded.provider may also be a custom instance name in none mode.
export const PROVIDER_LABELS = new Map<string, string>([
  ["searxng", "SearXNG"],
  ["mojeek", "Mojeek"],
  ["brave", "Brave Search"],
  ["marginalia", "Marginalia"],
]);

export function providerLabel(id: string): string {
  return PROVIDER_LABELS.get(id.toLowerCase()) ?? id;
}

/** Engines for one provider, or providers with their engines when several contributed. */
export function sourceText(r: Result): { count: number; text: string } {
  const groups = new Map<string, string[]>();
  for (const s of r.sources) {
    const key = s.provider;
    let list = groups.get(key);
    if (!list) {
      list = [];
      groups.set(key, list);
    }
    for (const e of s.engines ?? []) {
      if (!list.includes(e)) list.push(e);
    }
  }
  let count = 0;
  for (const list of groups.values()) {
    count += Math.max(1, list.length);
  }
  if (groups.size === 1) {
    const [[provider, engines]] = groups;
    return { count, text: engines.length > 0 ? engines.join(" · ") : providerLabel(provider) };
  }
  const parts: string[] = [];
  for (const [provider, engines] of groups) {
    const label = providerLabel(provider);
    parts.push(engines.length > 0 ? `${label} (${engines.join(", ")})` : label);
  }
  return { count, text: parts.join(" · ") };
}

/** Like sourceText, but null for single-source results (no disclosure needed). */
export function sourceSummary(r: Result): { count: number; text: string } | null {
  const all = sourceText(r);
  return all.count <= 1 ? null : all;
}
