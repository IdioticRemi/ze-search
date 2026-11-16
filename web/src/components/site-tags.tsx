import type { DomainTag } from "../gen/api";
import { SITE_TAGS } from "../lib/site-tags";

export function SiteTags({ tags = [] }: { tags?: DomainTag[] }) {
  if (!tags.length) return null;
  const ordered = SITE_TAGS.filter((t) => tags.includes(t.value));
  return (
    <span className="inline-flex shrink-0 items-center gap-1.5 text-[0.8125rem] leading-[1.125rem] text-muted">
      {ordered.slice(0, 2).map((tag) => (
        <span key={tag.value} className={tag.value === "unreliable" ? "text-danger" : ""}>
          <span aria-hidden>· </span>
          {tag.label}
        </span>
      ))}
      {ordered.length > 2 && (
        <span>
          <span aria-hidden>· +{ordered.length - 2}</span>
          <span className="sr-only">
            {ordered
              .slice(2)
              .map((t) => t.label)
              .join(", ")}
          </span>
        </span>
      )}
    </span>
  );
}
