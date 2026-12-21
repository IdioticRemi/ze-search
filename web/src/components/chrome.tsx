import { Link, useCanGoBack, useRouter } from "@tanstack/react-router";
import { ArrowLeft, Bell, Bookmark, Settings } from "lucide-react";
import { useUnreadAlerts } from "../lib/alerts";
import type { MouseEvent } from "react";

/**
 * Returns to wherever the user came from (usually their results page, with its
 * query, cache and scroll intact). Falls back to home when the page was opened
 * directly and there is no in-app entry to go back to.
 */
export function BackLink({ label }: { label: string }) {
  const router = useRouter();
  const canGoBack = useCanGoBack();
  const onClick = (e: MouseEvent) => {
    if (!canGoBack || e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
    e.preventDefault();
    router.history.back();
  };
  return (
    <Link
      to="/"
      onClick={onClick}
      aria-label={label}
      className="grid size-10 pointer-coarse:size-11 place-items-center rounded-xl text-muted hover:bg-raised hover:text-fg"
    >
      <ArrowLeft aria-hidden className="size-5" />
    </Link>
  );
}

/** The ZS mark plus the "ze-search" wordmark (heavy "ze", regular "search"). */
export function Logo({
  size = "sm",
  wordmark = "responsive",
  link = true,
}: {
  size?: "sm" | "lg";
  wordmark?: "responsive" | "always";
  /** False renders a plain mark (pages where home is not reachable yet). */
  link?: boolean;
}) {
  const lg = size === "lg";
  const mark = (
    <>
      <span
        aria-hidden
        className={[
          "grid place-items-center bg-accent font-semibold tracking-tight text-on-accent",
          lg ? "size-12 rounded-[0.7rem] text-[1.15rem]" : "size-8 rounded-[0.5rem] text-[0.78rem]",
        ].join(" ")}
      >
        ZS
      </span>
      <span
        aria-hidden
        className={[
          "tracking-[-0.03em] text-fg",
          lg ? "text-[2.1rem]" : "text-[1.15rem]",
          wordmark === "responsive" ? "hidden md:inline" : "",
        ].join(" ")}
      >
        <span className="font-[750]">ze</span>
        <span className="font-[350] text-fg-soft">-search</span>
      </span>
    </>
  );
  if (!link) {
    return (
      <span role="img" aria-label="ze-search" className="inline-flex shrink-0 items-center gap-2.5">
        {mark}
      </span>
    );
  }
  return (
    <Link
      to="/"
      aria-label="ze-search home"
      className="relative inline-flex shrink-0 items-center gap-2.5 rounded-lg pointer-coarse:before:absolute pointer-coarse:before:top-1/2 pointer-coarse:before:left-1/2 pointer-coarse:before:min-h-11 pointer-coarse:before:min-w-11 pointer-coarse:before:h-full pointer-coarse:before:w-full pointer-coarse:before:-translate-1/2"
    >
      {mark}
    </Link>
  );
}

export function SettingsLink() {
  return (
    <Link
      to="/settings"
      aria-label="Settings"
      title="Settings"
      className="grid size-11 shrink-0 place-items-center rounded-xl text-muted hover:bg-hover hover:text-fg"
    >
      <Settings aria-hidden className="size-[1.15rem]" />
    </Link>
  );
}

export function SavedLink() {
  return (
    <Link
      to="/saved"
      aria-label="Saved"
      title="Saved"
      className="grid size-11 shrink-0 place-items-center rounded-xl text-muted hover:bg-hover hover:text-fg"
    >
      <Bookmark aria-hidden className="size-[1.15rem]" />
    </Link>
  );
}

/** Alerts inbox. The unread badge is only fetched for profiles that watch something. */
export function AlertsLink() {
  const unread = useUnreadAlerts();
  const label = unread ? `Alerts, ${unread} unread` : "Alerts";
  return (
    <Link
      to="/alerts"
      aria-label={label}
      title={label}
      className="relative grid size-11 shrink-0 place-items-center rounded-xl text-muted hover:bg-hover hover:text-fg"
    >
      <Bell aria-hidden className="size-[1.15rem]" />
      {!!unread && (
        <span
          aria-hidden
          className="absolute top-1.5 right-1.5 grid h-4 min-w-4 place-items-center rounded-full bg-link px-1 text-[0.65rem] leading-none font-semibold text-on-accent"
        >
          {unread > 99 ? "99+" : unread}
        </span>
      )}
    </Link>
  );
}
