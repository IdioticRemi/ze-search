import { Link } from "@tanstack/react-router";
import { Settings } from "lucide-react";

/** The ZS mark plus the "ze-search" wordmark (heavy "ze", regular "search"). */
export function Logo({
  size = "sm",
  wordmark = "responsive",
}: {
  size?: "sm" | "lg";
  wordmark?: "responsive" | "always";
}) {
  const lg = size === "lg";
  return (
    <Link
      to="/"
      aria-label="ze-search home"
      className="inline-flex shrink-0 items-center gap-2.5 rounded-lg"
    >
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
