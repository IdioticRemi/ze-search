import { ArrowDown, ArrowUp, Check, Pin, X } from "lucide-react";
import type { ReactNode } from "react";
import type { DomainTag, Result } from "../gen/api";
import { isRankEffect, RANK_LABELS } from "../lib/site-rules";
import { SITE_TAGS } from "../lib/site-tags";
import { Favicon } from "./favicon";
import { SiteMenu } from "./site-menu";

const rankIcons = { pin: Pin, raise: ArrowUp, lower: ArrowDown };
const tagOrder: DomainTag[] = ["unreliable", "trusted", "paywall", "consent-wall"];
const labelClass = "relative inline-flex shrink-0 items-center gap-1 whitespace-nowrap";

function Dot() {
  return (
    <span aria-hidden className="absolute -left-2 text-muted">
      ·
    </span>
  );
}

export function MetadataDetail({ children }: { children: ReactNode }) {
  return (
    <span className="relative min-w-0 max-w-full text-muted">
      <Dot />
      <span className="block truncate">{children}</span>
    </span>
  );
}

export function ResultMetadata({
  result,
  favicons,
  publisher,
  details,
  actions,
  video = false,
}: {
  result: Result;
  favicons: boolean;
  publisher?: string;
  details?: ReactNode;
  actions?: ReactNode;
  video?: boolean;
}) {
  const tags = tagOrder.flatMap((value) =>
    result.tags?.includes(value) ? SITE_TAGS.filter((tag) => tag.value === value) : [],
  );
  const effect = result.effect;
  const ranked = isRankEffect(effect);
  const RankIcon = ranked ? rankIcons[effect] : null;
  return (
    <div className="flex min-w-0 items-center gap-x-2 text-[0.8125rem] leading-[1.125rem]">
      {/* Clip the separator when its label starts a new line. */}
      <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-1 overflow-hidden">
        <span
          className={`inline-flex min-w-0 items-center gap-2 ${!video && (ranked || tags.length) ? "max-w-[min(65%,18rem)]" : "max-w-full"}`}
        >
          <Favicon host={result.host} enabled={favicons} size="sm" />
          <span className="truncate font-medium text-fg-soft">{publisher || result.host}</span>
        </span>
        {ranked && RankIcon && (
          <span className={`${labelClass} font-medium text-fg`}>
            <Dot />
            <RankIcon aria-hidden className="size-4" />
            {RANK_LABELS[effect]}
          </span>
        )}
        {tags.slice(0, 2).map((tag) => (
          <span
            key={tag.value}
            className={`${labelClass} ${tag.value === "unreliable" || tag.value === "trusted" ? "text-fg" : "text-muted"}`}
          >
            <Dot />
            {tag.value === "unreliable" && <X aria-hidden className="size-4 text-danger" />}
            {tag.value === "trusted" && <Check aria-hidden className="size-4 text-ok" />}
            {tag.label}
          </span>
        ))}
        {tags.length > 2 && (
          <span className="relative shrink-0 text-muted">
            <Dot />
            <span aria-hidden>+{tags.length - 2}</span>
            <span className="sr-only">
              {tags
                .slice(2)
                .map((t) => t.label)
                .join(", ")}
            </span>
          </span>
        )}
        {details}
      </div>
      {/* Use the row padding for touch targets so a single line stays compact. */}
      <div
        className={`flex shrink-0 items-center gap-2 ${
          video
            ? "max-sm:-mb-2.5 pointer-coarse:-mb-2.5"
            : "max-sm:-mt-3.5 max-sm:-mb-1 pointer-coarse:-mt-3.5 pointer-coarse:-mb-1"
        } max-sm:-mr-2.5 max-sm:self-start pointer-coarse:-mr-2.5 pointer-coarse:self-start`}
      >
        {actions}
        <SiteMenu result={result} />
      </div>
    </div>
  );
}
