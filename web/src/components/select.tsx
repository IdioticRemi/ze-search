import { Select as S } from "@base-ui/react/select";
import { Check, ChevronDown } from "lucide-react";
import type { ReactNode } from "react";

export type SelectItem<V extends string> = { value: V; label: string };

/**
 * Themed, accessible select (Base UI). Native <select> popups ignore our
 * theme (white popups in dark mode on Windows/Chromium), so we never use them.
 */
export function Select<V extends string>({
  value,
  onChange,
  items,
  label,
  id,
  icon,
  valueLabel,
  triggerClassName = "",
  align = "start",
}: {
  value: V;
  onChange: (v: V) => void;
  items: readonly SelectItem<V>[];
  /** Accessible name when there's no visible <label for>. */
  label?: string;
  id?: string;
  icon?: ReactNode;
  valueLabel?: ReactNode;
  triggerClassName?: string;
  align?: "start" | "end";
}) {
  return (
    <S.Root<V>
      items={items}
      value={value}
      onValueChange={(v) => {
        if (v !== null) onChange(v);
      }}
      modal={false}
    >
      <S.Trigger
        id={id}
        aria-label={label}
        className={[
          "inline-flex h-9 cursor-pointer items-center gap-1.5 rounded-lg border border-line bg-surface px-2.5 text-sm text-fg select-none pointer-coarse:min-h-11",
          "hover:border-line-strong data-popup-open:border-line-strong",
          triggerClassName,
        ].join(" ")}
      >
        {icon}
        {valueLabel !== undefined ? (
          <S.Value className="truncate">{() => valueLabel}</S.Value>
        ) : (
          <S.Value className="truncate" />
        )}
        <S.Icon className="ml-auto text-muted">
          <ChevronDown aria-hidden className="size-3.5" />
        </S.Icon>
      </S.Trigger>
      <S.Portal>
        <S.Positioner
          alignItemWithTrigger={false}
          sideOffset={6}
          collisionPadding={12}
          align={align}
          className="z-50 outline-none"
        >
          <S.Popup
            // While it fades out, hide the closing list so opening another
            // select never exposes two listboxes at once.
            render={(props, state) => {
              const closing = state.transitionStatus === "ending" || undefined;
              return <div {...props} inert={closing} aria-hidden={closing} />;
            }}
            className={[
              "min-w-[var(--anchor-width)] max-w-[calc(100vw-1.5rem)] origin-[var(--transform-origin)] overflow-hidden rounded-xl border border-line-strong bg-surface p-1 text-fg",
              "shadow-[var(--ze-shadow-lg)] outline-none transition-[scale,opacity] duration-100",
              "data-starting-style:scale-95 data-starting-style:opacity-0 data-ending-style:scale-95 data-ending-style:opacity-0",
            ].join(" ")}
          >
            <S.List className="max-h-[min(26rem,var(--available-height))] overflow-y-auto outline-none pointer-coarse:max-h-[min(32rem,var(--available-height))]">
              {items.map((it) => (
                <S.Item
                  key={it.value}
                  value={it.value}
                  className={[
                    "grid cursor-pointer grid-cols-[1rem_1fr] items-center gap-2 rounded-lg py-2 pr-3 pl-2 text-sm text-fg-soft outline-none select-none pointer-coarse:min-h-11",
                    "data-highlighted:bg-hover data-highlighted:text-fg data-selected:font-medium data-selected:text-fg",
                  ].join(" ")}
                >
                  <S.ItemIndicator className="col-start-1">
                    <Check aria-hidden className="size-3.5 text-link" />
                  </S.ItemIndicator>
                  <S.ItemText className="col-start-2 min-w-0 truncate">{it.label}</S.ItemText>
                </S.Item>
              ))}
            </S.List>
          </S.Popup>
        </S.Positioner>
      </S.Portal>
    </S.Root>
  );
}
