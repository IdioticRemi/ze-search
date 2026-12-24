import { Link } from "@tanstack/react-router";
import { useEffect, useRef } from "react";
import type { SearchLanguage } from "../lib/languages";
import { VERTICALS, supportsLens, supportsOmit } from "../lib/verticals";

type Tab = { id: string; label: string; time: boolean };

export function VerticalTabs({
  q,
  time,
  lens,
  lang,
  omit,
  web,
  active,
  available,
  hidden,
  registry = VERTICALS,
}: {
  q: string;
  time?: string;
  lens?: string;
  lang?: SearchLanguage;
  omit?: string;
  /** Choosing a tab asks for a search, also when none was made yet. */
  web?: "1";
  active: string;
  available: readonly string[];
  hidden: readonly string[];
  registry?: readonly Tab[];
}) {
  const nav = useRef<HTMLElement>(null);
  const tabs = registry.filter(
    (v) =>
      (v.id === "web" || available.includes(v.id)) && (!hidden.includes(v.id) || v.id === active),
  );
  useEffect(() => {
    nav.current
      ?.querySelector('[aria-current="page"]')
      ?.scrollIntoView?.({ inline: "nearest", block: "nearest", behavior: "instant" });
  }, [active, tabs.length]);
  if (tabs.length < 2) return null;
  return (
    <nav
      ref={nav}
      aria-label="Search type"
      className="flex min-w-0 max-w-full items-center gap-0.5 overflow-x-auto overscroll-x-contain [scrollbar-width:none]"
    >
      {tabs.map((v) => (
        <Link
          key={v.id}
          to="/search"
          search={{
            q,
            time: v.time ? time : undefined,
            lens: supportsLens(v.id) ? lens : undefined,
            lang,
            omit: supportsOmit(v.id) ? omit : undefined,
            web: v.id === active ? undefined : web,
            type: v.id === "web" ? undefined : (v.id as (typeof VERTICALS)[number]["id"]),
          }}
          aria-current={v.id === active ? "page" : undefined}
          className={`inline-flex h-9 shrink-0 items-center whitespace-nowrap rounded-lg px-3 text-sm pointer-coarse:min-h-11 ${v.id === active ? "bg-raised font-medium text-fg" : "text-fg-soft hover:bg-hover hover:text-fg"}`}
        >
          {v.label}
        </Link>
      ))}
    </nav>
  );
}
