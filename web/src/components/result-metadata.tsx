import { Popover } from "@base-ui/react/popover";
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
  restricted = false,
  restrictedAfterDetails = false,
  details,
  actions,
  video = false,
}: {
  result: Result;
  favicons: boolean;
  publisher?: string;
  restricted?: boolean;
  restrictedAfterDetails?: boolean;
  details?: ReactNode;
  actions?: ReactNode;
  video?: boolean;
}) {
  const tags = tagOrder.flatMap((value) =>
    result.tags?.includes(value) ? SITE_TAGS.filter((tag) => tag.value === value) : [],
  );
  const showRestricted = restricted && !result.tags?.includes("paywall");
  const effect = result.effect;
  const ranked = isRankEffect(effect);
  const RankIcon = ranked ? rankIcons[effect] : null;
  // Keep checked rows strictly single-line with stable host width so async
  // Restricted access labels never wrap or shift titles after initial paint.
  // Share the tag budget with Restricted access (and on <640px screens collapse
  // rank labels to icon-only and fold all tags into +N) so crowded 390px rows
  // never clip the badge even alongside 2+ sources and publication dates.
  const stableRow = !video && (!!result.paywallCheck || showRestricted);
  const visibleTags = showRestricted ? tags.slice(0, ranked ? 0 : 1) : tags.slice(0, 2);
  const hiddenTags = tags.slice(visibleTags.length);
  const mobileFoldsVisibleTags = showRestricted && visibleTags.length > 0;
  const restrictedBadge = showRestricted ? (
    <span className={labelClass}>
      <Dot />
      <Popover.Root>
        <Popover.Trigger className="relative z-10 cursor-pointer rounded-sm text-muted underline decoration-line-strong decoration-dotted underline-offset-2 hover:text-fg focus-visible:text-fg max-sm:before:absolute max-sm:before:-inset-x-2 max-sm:before:-top-[18px] max-sm:before:-bottom-2 max-sm:before:h-11 pointer-coarse:before:absolute pointer-coarse:before:-inset-x-2 pointer-coarse:before:-top-[18px] pointer-coarse:before:-bottom-2 pointer-coarse:before:h-11">
          Restricted access
        </Popover.Trigger>
        <Popover.Portal>
          <Popover.Positioner
            side="top"
            align="start"
            sideOffset={6}
            collisionPadding={12}
            className="z-50 outline-none"
          >
            <Popover.Popup
              aria-label="Restricted access"
              className="max-w-72 rounded-xl border border-line-strong bg-surface px-3 py-2 text-xs leading-relaxed text-fg shadow-[var(--ze-shadow-lg)] outline-none"
            >
              <Popover.Description>
                The publisher marks all or part of this article as restricted.
              </Popover.Description>
            </Popover.Popup>
          </Popover.Positioner>
        </Popover.Portal>
      </Popover.Root>
    </span>
  ) : null;
  return (
    <div className="flex min-w-0 items-center gap-x-2 text-[0.8125rem] leading-[1.125rem]">
      {/* Clip the separator horizontally when a label starts a new line, without clipping touch targets vertically. */}
      <div
        className={`flex min-w-0 flex-1 items-center gap-x-3 gap-y-1 overflow-x-clip ${stableRow ? "h-[1.125rem] flex-nowrap" : "flex-wrap"}`}
      >
        <span
          className={`inline-flex min-w-0 items-center gap-2 ${!video && (ranked || tags.length || stableRow) ? "max-w-[min(65%,18rem)]" : "max-w-full"}`}
        >
          <Favicon host={result.host} enabled={favicons} size="sm" />
          <span className="truncate font-medium text-fg-soft">{publisher || result.host}</span>
        </span>
        {ranked && RankIcon && (
          <span
            title={showRestricted ? RANK_LABELS[effect] : undefined}
            className={`${labelClass} font-medium text-fg`}
          >
            <Dot />
            <RankIcon aria-hidden className="size-4" />
            <span className={showRestricted ? "max-sm:sr-only" : undefined}>
              {RANK_LABELS[effect]}
            </span>
          </span>
        )}
        {visibleTags.map((tag) => (
          <span
            key={tag.value}
            className={`${labelClass} ${mobileFoldsVisibleTags ? "max-sm:hidden" : ""} ${tag.value === "unreliable" || tag.value === "trusted" ? "text-fg" : "text-muted"}`}
          >
            <Dot />
            {tag.value === "unreliable" && <X aria-hidden className="size-4 text-danger" />}
            {tag.value === "trusted" && <Check aria-hidden className="size-4 text-ok" />}
            {tag.label}
          </span>
        ))}
        {hiddenTags.length > 0 && (
          <span
            className={`relative shrink-0 text-muted ${mobileFoldsVisibleTags ? "max-sm:hidden" : ""}`}
          >
            <Dot />
            <span aria-hidden>+{hiddenTags.length}</span>
            <span className="sr-only">{hiddenTags.map((t) => t.label).join(", ")}</span>
          </span>
        )}
        {mobileFoldsVisibleTags && (
          <span className="relative shrink-0 text-muted sm:hidden">
            <Dot />
            <span aria-hidden>+{tags.length}</span>
            <span className="sr-only">{tags.map((t) => t.label).join(", ")}</span>
          </span>
        )}
        {!restrictedAfterDetails && restrictedBadge}
        {details}
        {restrictedAfterDetails && restrictedBadge}
      </div>
      {/* Use the row padding for touch targets so a single line stays compact. */}
      <div
        className={`flex shrink-0 items-center gap-2 max-sm:gap-0 ${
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
