import { useQuery } from "@tanstack/react-query";
import { ScanSearch } from "lucide-react";
import type { Shortcut } from "../gen/api";
import { prefsQuery } from "../lib/queries";
import { iconHost, useShortcutStates } from "../lib/shortcuts";
import { Favicon } from "./favicon";

const item =
  "group inline-flex min-h-11 min-w-0 max-w-full items-center justify-between gap-2 rounded-lg border px-3 text-sm sm:min-h-9 pointer-coarse:min-h-11";
const idle =
  "border-line bg-surface text-fg-soft hover:border-line-strong hover:bg-hover hover:text-fg";

export function HomeShortcuts({
  activeLens,
  onBang,
  onLens,
}: {
  activeLens?: number;
  onBang: (trigger: string) => void;
  onLens: (shortcut: Shortcut) => void;
}) {
  const { data: prefs, isPending } = useQuery(prefsQuery);
  const shortcuts = prefs?.shortcuts ?? [];
  const states = useShortcutStates(shortcuts);

  // Hold the default row's height so the page doesn't shift when it arrives.
  if (isPending || states.includes("loading"))
    return <div aria-hidden className="mt-5 min-h-24 sm:min-h-9 pointer-coarse:sm:min-h-11" />;

  const visible = shortcuts.filter((_, i) => states[i] === "ready");
  if (visible.length === 0) return null;
  return (
    <nav
      aria-label="Shortcuts"
      className="mx-auto mt-5 grid max-w-sm grid-cols-2 gap-2 sm:flex sm:max-w-none sm:flex-wrap sm:justify-center"
    >
      {visible.map((s, i) => {
        const label = <span className="truncate">{s.label}</span>;
        if (s.kind === "link") {
          const url = s.url ?? "";
          const host = iconHost(url);
          return (
            <a key={i} href={url} title={url} rel="noreferrer" className={`${item} ${idle}`}>
              {label}
              {/* Cached only: opening the home page must not contact linked sites. */}
              <Favicon
                key={host}
                host={host ?? s.label}
                enabled={!!host && !!prefs?.favicons}
                size="sm"
                cachedOnly
              />
            </a>
          );
        }
        if (s.kind === "lens") {
          const active = s.lensId === activeLens;
          return (
            <button
              key={i}
              type="button"
              aria-pressed={active}
              title={`Search in ${s.label}`}
              onClick={() => onLens(s)}
              className={`${item} ${active ? "border-control bg-control/10 text-fg" : idle}`}
            >
              {label}
              <ScanSearch
                aria-hidden
                className={`size-4 shrink-0 ${active ? "text-control" : "text-muted group-hover:text-link"}`}
              />
            </button>
          );
        }
        return (
          <button
            key={i}
            type="button"
            onClick={() => onBang(s.trigger ?? "")}
            className={`${item} ${idle}`}
          >
            {label}
            <span className="max-w-1/2 shrink-0 truncate sm:max-w-none sm:shrink font-mono text-[0.8rem] text-muted group-hover:text-link">
              !{s.trigger}
            </span>
          </button>
        );
      })}
    </nav>
  );
}
