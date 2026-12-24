import { Menu } from "@base-ui/react/menu";
import { useQuery } from "@tanstack/react-query";
import { Check, MoreHorizontal } from "lucide-react";
import {
  createContext,
  useContext,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import type { DomainAction, DomainTags, Result } from "../gen/api";
import {
  boundSearchURL,
  getActiveProfileHeader,
  searchQueryString,
  type SearchParams,
} from "../lib/api";
import { LEGACY_HISTORY_OWNER, markInternalSearchNavigation } from "../lib/history";
import { destination, FrontendsContext } from "../lib/frontends";
import { linkProps } from "../lib/links";
import { usePrefs } from "../lib/queries";
import {
  isRankEffect,
  matchingRule,
  RANK_LABELS,
  RULE_ACTIONS,
  type SiteRules,
} from "../lib/site-rules";
import {
  canonicalHost,
  matchingTags,
  resultTags,
  SITE_TAGS,
  tagListsQuery,
} from "../lib/site-tags";

const MenuContext = createContext<Menu.Handle<Result> | null>(null);

export function SiteMenu({ result }: { result: Result }) {
  const menu = useContext(MenuContext);
  if (!menu) return null;
  return (
    <Menu.Trigger
      handle={menu}
      payload={result}
      data-site-menu={result.host}
      aria-label={`Site rules for ${result.host}`}
      className="relative z-10 grid size-6 shrink-0 cursor-pointer place-items-center rounded-md text-muted hover:bg-raised hover:text-fg data-popup-open:bg-raised max-sm:size-11 pointer-coarse:size-11"
    >
      <MoreHorizontal aria-hidden className="size-4" />
    </Menu.Trigger>
  );
}

function InheritedTags({ host, sites }: { host: string; sites: DomainTags[] }) {
  const hostKey = canonicalHost(host);
  const inherited = matchingTags(
    hostKey,
    sites.filter((s) => canonicalHost(s.domain) !== hostKey),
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

export function SiteRuleNotice({
  siteRules,
  disabled = false,
}: {
  siteRules: SiteRules;
  disabled?: boolean;
}) {
  if (!siteRules.notice) return null;
  return (
    <p role="status" data-rule-status tabIndex={-1} className="mb-3 text-sm text-muted">
      {siteRules.notice.text}
      {siteRules.notice.change && (
        <>
          {" · "}
          <button
            type="button"
            disabled={siteRules.pending || disabled}
            onClick={siteRules.undo}
            className="text-link hover:underline max-sm:min-h-11 max-sm:min-w-11 pointer-coarse:min-h-11 pointer-coarse:min-w-11"
          >
            Undo
          </button>
        </>
      )}
    </p>
  );
}

/** Keep the menu mounted when a tag hides its originating result. */
export function SiteMenuProvider({
  children,
  query,
  siteRules,
  disabled: editsDisabled,
  findResult,
  otherCoverage,
  onNavigateSearch,
}: {
  children: ReactNode;
  query: string;
  siteRules: SiteRules;
  disabled?: boolean;
  findResult: (id: string) => { result: Result; index?: number } | undefined;
  otherCoverage?: (result: Result) => SearchParams | null;
  onNavigateSearch?: (search: SearchParams) => void;
}) {
  const { rules, sites, pending, saving } = siteRules;
  const disabled = pending || editsDisabled;
  const [handle] = useState(() => Menu.createHandle<Result>());
  const statusId = useId();
  // List names only label list tags, which need an enabled list.
  const prefs = usePrefs();
  const enabled = prefs.tagLists.length > 0;
  const frontends = useContext(FrontendsContext) ?? [];
  const lists = useQuery({ ...tagListsQuery, enabled }).data ?? [];
  const origin = useRef<HTMLElement | null>(null);
  const nextLinks = useRef<HTMLElement[]>([]);
  const pendingRuleEdit = useRef(false);
  function prepare(trigger: HTMLElement) {
    pendingRuleEdit.current = false;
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
  function finalFocus() {
    return origin.current?.isConnected
      ? origin.current
      : (nextLinks.current.find((link) => link.isConnected) ??
          document.querySelector<HTMLElement>("[data-rule-status]"));
  }
  function recoverFocus() {
    if (!origin.current || origin.current.isConnected) return;
    const target = finalFocus();
    origin.current = null;
    nextLinks.current = [];
    if (document.activeElement === document.body) target?.focus();
  }
  useLayoutEffect(() => {
    // A rule may hide a row or move it beyond the visible video batch after close.
    if (handle.isOpen || !pendingRuleEdit.current) return;
    recoverFocus();
    if (!saving) pendingRuleEdit.current = false;
  });
  function chooseRule(host: string, action?: DomainAction) {
    pendingRuleEdit.current = true;
    siteRules.change(host, action);
  }
  const itemClass =
    "flex min-h-9 w-full cursor-pointer items-center gap-2 rounded-lg px-2 text-sm text-fg-soft outline-none data-highlighted:bg-hover data-highlighted:text-fg max-sm:min-h-11 pointer-coarse:min-h-11";
  return (
    <MenuContext.Provider value={handle}>
      <Menu.Root
        handle={handle}
        modal
        onOpenChange={(open, { trigger }) => {
          if (open && trigger instanceof HTMLElement) prepare(trigger);
        }}
        onOpenChangeComplete={(open) => {
          if (!open) recoverFocus();
        }}
      >
        {({ payload }) => {
          const row = payload && findResult(payload.id);
          const result = row?.result ?? payload;
          const coverage = result && otherCoverage ? otherCoverage(result) : null;
          const rule = result && matchingRule(result.host, rules);
          const listedTags = result ? resultTags(result, sites).listTags : [];
          const effect = row?.result.effect;
          let status: string | undefined;
          if (row && isRankEffect(effect)) {
            const { effectTag, effectSource, originalIndex } = row.result;
            const tag = SITE_TAGS.find((t) => t.value === effectTag);
            const listName = lists.find((l) => l.id === effectSource)?.shortName;
            const source = tag
              ? effectSource
                ? `${tag.label} (${listName ?? effectSource})`
                : `your ${tag.label} tag`
              : effectSource
                ? `your rule on ${effectSource}`
                : undefined;
            status = source ? `${RANK_LABELS[effect]} by ${source}` : RANK_LABELS[effect];
            if (
              originalIndex !== undefined &&
              row.index !== undefined &&
              originalIndex !== row.index
            )
              status += ` · Originally #${originalIndex + 1} on this page`;
          }
          return (
            <>
              {children}
              <Menu.Portal>
                <Menu.Positioner
                  align="end"
                  sideOffset={6}
                  collisionPadding={12}
                  className="z-50 outline-none"
                >
                  <Menu.Popup
                    aria-label={`Site rules for ${result?.host ?? "site"}`}
                    aria-describedby={status ? statusId : undefined}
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
                          {status && (
                            <p
                              id={statusId}
                              className="px-2 pb-2 text-xs leading-4 break-words text-fg"
                            >
                              {status}
                            </p>
                          )}
                          <Menu.RadioGroup
                            value={rule?.action ?? ""}
                            onValueChange={(v) => chooseRule(result.host, v as DomainAction)}
                          >
                            {RULE_ACTIONS.map((a) => (
                              <Menu.RadioItem
                                key={a.value}
                                value={a.value}
                                disabled={disabled}
                                closeOnClick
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
                          {rule && (
                            <Menu.Item
                              disabled={disabled}
                              className={itemClass}
                              onClick={() => chooseRule(result.host)}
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
                            const hostKey = canonicalHost(result.host);
                            const own =
                              sites
                                .find((s) => canonicalHost(s.domain) === hostKey)
                                ?.tags.includes(tag.value) ?? false;
                            // Recomputed from live tags so a dismissal unchecks at once.
                            const listed = own
                              ? undefined
                              : listedTags.find((t) => t.tag === tag.value);
                            const listName = lists.find((l) => l.id === listed?.list)?.shortName;
                            return (
                              <Menu.CheckboxItem
                                key={tag.value}
                                checked={own || listed !== undefined}
                                disabled={disabled}
                                closeOnClick={false}
                                onCheckedChange={() => siteRules.toggleTag(result, tag.value)}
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
                        {destination(result.url, frontends) && (
                          <Menu.LinkItem
                            className={itemClass}
                            href={result.url}
                            {...linkProps(prefs.openInNewTab)}
                            closeOnClick
                          >
                            Open original
                          </Menu.LinkItem>
                        )}
                        <Menu.LinkItem
                          className={itemClass}
                          href={`/search?${new URLSearchParams({ q: `site:${result.host} ${query}` }).toString()}`}
                          onClick={(e) => {
                            // Keep the visible/copyable link clean; bind only this tab's navigation.
                            if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey)
                              return;
                            e.preventDefault();
                            // Key-mode navigations already bind `_p`, which excludes them;
                            // only none-mode needs the query-less skip flag.
                            if (!getActiveProfileHeader()) {
                              markInternalSearchNavigation(LEGACY_HISTORY_OWNER);
                            }
                            window.location.assign(
                              boundSearchURL(
                                new URLSearchParams({
                                  q: `site:${result.host} ${query}`,
                                }).toString(),
                              ),
                            );
                          }}
                        >
                          More from this site
                        </Menu.LinkItem>
                        {coverage && (
                          <Menu.LinkItem
                            className={itemClass}
                            href={`/search?${searchQueryString(coverage)}`}
                            onClick={(e) => {
                              if (
                                !onNavigateSearch ||
                                e.button !== 0 ||
                                e.metaKey ||
                                e.ctrlKey ||
                                e.shiftKey ||
                                e.altKey
                              )
                                return;
                              e.preventDefault();
                              onNavigateSearch(coverage);
                            }}
                          >
                            Find other coverage
                          </Menu.LinkItem>
                        )}
                      </>
                    )}
                  </Menu.Popup>
                </Menu.Positioner>
              </Menu.Portal>
            </>
          );
        }}
      </Menu.Root>
    </MenuContext.Provider>
  );
}
