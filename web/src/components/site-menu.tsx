import { Menu } from "@base-ui/react/menu";
import { useQuery } from "@tanstack/react-query";
import { Check, MoreHorizontal } from "lucide-react";
import { createContext, useContext, useRef, useState, type ReactNode } from "react";
import type { DomainAction, DomainRule, DomainTag, DomainTags, Result } from "../gen/api";
import { usePrefs } from "../lib/queries";
import { matchingRule, RULE_ACTIONS } from "../lib/site-rules";
import { matchingTags, resultTags, SITE_TAGS, tagListsQuery } from "../lib/site-tags";

const MenuContext = createContext<{
  handle: Menu.Handle<Result>;
  prepare: (trigger: HTMLElement) => void;
} | null>(null);

export function SiteMenu({ result }: { result: Result }) {
  const menu = useContext(MenuContext);
  if (!menu) return null;
  return (
    <Menu.Trigger
      handle={menu.handle}
      payload={result}
      data-site-menu={result.host}
      aria-label={`Site rules for ${result.host}`}
      onClick={(e) => menu.prepare(e.currentTarget)}
      onKeyDown={(e) => {
        if (["ArrowDown", "Enter", " "].includes(e.key)) menu.prepare(e.currentTarget);
      }}
      className="relative z-10 ml-auto grid size-6 shrink-0 cursor-pointer place-items-center rounded-md text-muted hover:bg-raised hover:text-fg data-popup-open:bg-raised pointer-coarse:before:absolute pointer-coarse:before:inset-x-[-10px] pointer-coarse:before:top-1/2 pointer-coarse:before:h-11 pointer-coarse:before:-translate-y-1/2"
    >
      <MoreHorizontal aria-hidden className="size-4" />
    </Menu.Trigger>
  );
}

function InheritedTags({ host, sites }: { host: string; sites: DomainTags[] }) {
  const inherited = matchingTags(
    host,
    sites.filter((s) => s.domain !== host),
  );
  if (!inherited.length) return null;
  return (
    <p className="px-2 pb-2 text-xs text-muted">
      Inherited:{" "}
      {SITE_TAGS.filter((t) => inherited.includes(t.value))
        .map((t) => t.label)
        .join(", ")}
      . Change parent sites in Settings.
    </p>
  );
}

/** Keep the menu mounted when a tag hides its originating result. */
export function SiteMenuProvider({
  children,
  query,
  rules,
  sites,
  disabled,
  onChange,
  onToggleTag,
}: {
  children: ReactNode;
  query: string;
  rules: DomainRule[];
  sites: DomainTags[];
  disabled: boolean;
  onChange: (domain: string, action?: DomainAction) => void;
  onToggleTag: (result: Result, tag: DomainTag) => void;
}) {
  const [handle] = useState(() => Menu.createHandle<Result>());
  // List names only label list tags, which need an enabled list.
  const enabled = usePrefs().tagLists.length > 0;
  const lists = useQuery({ ...tagListsQuery, enabled }).data ?? [];
  const origin = useRef<HTMLElement | null>(null);
  const nextLinks = useRef<HTMLElement[]>([]);
  function prepare(trigger: HTMLElement) {
    origin.current = trigger;
    const articles = [...document.querySelectorAll("[data-result]")];
    const current = trigger.closest("[data-result]");
    const index = current ? articles.indexOf(current) : -1;
    nextLinks.current = [
      ...articles.slice(index + 1),
      ...articles.slice(0, index).reverse(),
    ].flatMap((article) => {
      const link = article.querySelector<HTMLElement>("[data-result-link]");
      return link ? [link] : [];
    });
  }
  const finalFocus = () =>
    origin.current?.isConnected
      ? origin.current
      : (nextLinks.current.find((link) => link.isConnected) ??
        document.querySelector<HTMLElement>("[data-rule-status]"));
  function choose(host: string, action?: DomainAction) {
    onChange(host, action);
    requestAnimationFrame(() => finalFocus()?.focus());
  }
  const itemClass =
    "flex min-h-9 w-full cursor-pointer items-center gap-2 rounded-lg px-2 text-sm text-fg-soft outline-none data-highlighted:bg-hover data-highlighted:text-fg pointer-coarse:min-h-11";
  return (
    <MenuContext.Provider value={{ handle, prepare }}>
      <Menu.Root handle={handle} modal>
        {({ payload: result }) => (
          <>
            <div className="min-h-dvh">{children}</div>
            <Menu.Portal>
              <Menu.Positioner
                align="end"
                sideOffset={6}
                collisionPadding={12}
                className="z-50 outline-none"
              >
                <Menu.Popup
                  aria-label={`Site rules for ${result?.host ?? "site"}`}
                  finalFocus={finalFocus}
                  className="max-h-[var(--available-height)] w-60 max-w-[calc(100vw-24px)] overflow-y-auto rounded-xl border border-line-strong bg-surface p-1 text-fg shadow-[var(--ze-shadow-lg)] outline-none"
                  onKeyDown={(e) => {
                    if (e.key === "Tab") {
                      e.preventDefault();
                      const items = [
                        ...e.currentTarget.querySelectorAll<HTMLElement>(
                          '[role^="menuitem"]:not([aria-disabled="true"])',
                        ),
                      ];
                      const i = items.indexOf(document.activeElement as HTMLElement);
                      items[(i + (e.shiftKey ? -1 : 1) + items.length) % items.length]?.focus();
                    }
                  }}
                >
                  {result && (
                    <>
                      <Menu.Group>
                        <Menu.GroupLabel className="truncate px-2 py-2 text-xs text-muted">
                          {result.host}
                        </Menu.GroupLabel>
                        <Menu.RadioGroup
                          value={matchingRule(result.host, rules)?.action ?? ""}
                          onValueChange={(v) => choose(result.host, v as DomainAction)}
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
                        {matchingRule(result.host, rules) && (
                          <Menu.Item
                            disabled={disabled}
                            className={itemClass}
                            onClick={() => choose(result.host)}
                          >
                            Remove rule
                          </Menu.Item>
                        )}
                      </Menu.Group>
                      <Menu.Separator className="my-1 border-t border-line" />
                      <Menu.Group>
                        <Menu.GroupLabel className="px-2 py-2 text-xs text-muted">
                          Tags
                        </Menu.GroupLabel>
                        <InheritedTags host={result.host} sites={sites} />
                        {SITE_TAGS.map((tag) => {
                          const own =
                            sites.find((s) => s.domain === result.host)?.tags.includes(tag.value) ??
                            false;
                          // Recomputed from live tags so a dismissal unchecks at once.
                          const listed = own
                            ? undefined
                            : resultTags(result, sites).listTags.find((t) => t.tag === tag.value);
                          const listName = lists.find((l) => l.id === listed?.list)?.shortName;
                          return (
                            <Menu.CheckboxItem
                              key={tag.value}
                              checked={own || listed !== undefined}
                              disabled={disabled}
                              closeOnClick={false}
                              onCheckedChange={() => onToggleTag(result, tag.value)}
                              className={itemClass}
                            >
                              <span className="size-4 shrink-0">
                                <Menu.CheckboxItemIndicator>
                                  <Check aria-hidden className="size-4" />
                                </Menu.CheckboxItemIndicator>
                              </span>
                              {tag.label}
                              {listed && (
                                <span className="ml-auto min-w-0 truncate text-xs text-muted">
                                  <span className="sr-only">, from </span>
                                  {listName ?? "a list"}
                                </span>
                              )}
                            </Menu.CheckboxItem>
                          );
                        })}
                      </Menu.Group>
                      <Menu.Separator className="my-1 border-t border-line" />
                      <Menu.LinkItem
                        className={itemClass}
                        href={`/search?q=${encodeURIComponent(`site:${result.host} ${query}`)}`}
                      >
                        More from this site
                      </Menu.LinkItem>
                    </>
                  )}
                </Menu.Popup>
              </Menu.Positioner>
            </Menu.Portal>
          </>
        )}
      </Menu.Root>
    </MenuContext.Provider>
  );
}
