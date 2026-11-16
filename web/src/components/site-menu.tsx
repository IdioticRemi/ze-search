import { Menu } from "@base-ui/react/menu";
import { Check, MoreHorizontal } from "lucide-react";
import { useRef } from "react";
import type { DomainAction, Result } from "../gen/api";
import { RULE_ACTIONS } from "../lib/site-rules";

export function SiteMenu({
  result,
  query,
  disabled,
  onChange,
}: {
  result: Result;
  query: string;
  disabled: boolean;
  onChange: (domain: string, action?: DomainAction) => void;
}) {
  const trigger = useRef<HTMLButtonElement>(null);
  const nextLink = useRef<HTMLElement | null>(null);
  function choose(action?: DomainAction) {
    const articles = [...document.querySelectorAll("[data-result]")];
    const current = trigger.current?.closest("[data-result]");
    const index = current ? articles.indexOf(current) : -1;
    nextLink.current =
      (articles[index + 1] ?? articles[index - 1])?.querySelector<HTMLElement>(
        "[data-result-link]",
      ) ?? null;
    onChange(result.host, action);
    // The mutation may remove the trigger while the menu is closing.
    requestAnimationFrame(() => {
      if (trigger.current?.isConnected) trigger.current.focus();
      else if (nextLink.current?.isConnected) nextLink.current.focus();
      else document.querySelector<HTMLElement>("[data-rule-status]")?.focus();
    });
  }
  const itemClass =
    "flex min-h-9 w-full cursor-pointer items-center gap-2 rounded-lg px-2 text-sm text-fg-soft outline-none data-highlighted:bg-hover data-highlighted:text-fg pointer-coarse:min-h-11";
  return (
    <Menu.Root modal>
      <Menu.Trigger
        ref={trigger}
        aria-label={`Site rules for ${result.host}`}
        className="relative z-10 ml-auto grid size-6 shrink-0 cursor-pointer place-items-center rounded-md text-muted hover:bg-raised hover:text-fg data-popup-open:bg-raised pointer-coarse:before:absolute pointer-coarse:before:inset-x-[-10px] pointer-coarse:before:top-1/2 pointer-coarse:before:h-11 pointer-coarse:before:-translate-y-1/2"
      >
        <MoreHorizontal aria-hidden className="size-4" />
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Positioner
          align="end"
          sideOffset={6}
          collisionPadding={12}
          className="z-50 outline-none"
        >
          <Menu.Popup
            aria-label={`Site rules for ${result.host}`}
            className="max-h-[var(--available-height)] w-60 max-w-[calc(100vw-24px)] overflow-y-auto rounded-xl border border-line-strong bg-surface p-1 text-fg shadow-[var(--ze-shadow-lg)] outline-none"
            onKeyDown={(e) => {
              if (e.key === "Tab") {
                e.preventDefault();
                const items = [
                  ...e.currentTarget.querySelectorAll<HTMLElement>('[role^="menuitem"]'),
                ];
                const i = items.indexOf(document.activeElement as HTMLElement);
                items[(i + (e.shiftKey ? -1 : 1) + items.length) % items.length]?.focus();
              }
            }}
          >
            <Menu.Group>
              <Menu.GroupLabel className="truncate px-2 py-2 text-xs text-muted">
                {result.host}
              </Menu.GroupLabel>
              <Menu.RadioGroup
                value={result.rule ?? ""}
                onValueChange={(v) => choose(v as DomainAction)}
              >
                {RULE_ACTIONS.map((a) => (
                  <Menu.RadioItem
                    key={a.value}
                    value={a.value}
                    disabled={disabled}
                    className={itemClass}
                  >
                    <span className="size-4">
                      <Menu.RadioItemIndicator>
                        <Check aria-hidden className="size-4" />
                      </Menu.RadioItemIndicator>
                    </span>
                    {a.label}
                  </Menu.RadioItem>
                ))}
              </Menu.RadioGroup>
              {result.rule && (
                <Menu.Item disabled={disabled} className={itemClass} onClick={() => choose()}>
                  Remove rule
                </Menu.Item>
              )}
            </Menu.Group>
            <Menu.Separator className="my-1 border-t border-line" />
            <Menu.LinkItem
              className={itemClass}
              href={`/search?q=${encodeURIComponent(`site:${result.host} ${query}`)}`}
            >
              More from this site
            </Menu.LinkItem>
          </Menu.Popup>
        </Menu.Positioner>
      </Menu.Portal>
    </Menu.Root>
  );
}
