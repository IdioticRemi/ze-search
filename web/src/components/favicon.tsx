import { useState } from "react";
import { getActiveProfileHeader } from "../lib/api";

// Bound to the active profile (key mode) so a stale tab's icon loads are refused.
function faviconURL(host: string, cachedOnly: boolean | undefined): string {
  const params = new URLSearchParams();
  if (cachedOnly) params.set("cached", "1");
  const profile = getActiveProfileHeader();
  if (profile) params.set("_p", profile);
  const qs = params.toString();
  return `/fav/${encodeURIComponent(host)}${qs ? `?${qs}` : ""}`;
}

// Stable, muted hue per host so initials badges are distinguishable.
function hue(host: string): number {
  let h = 0;
  for (let i = 0; i < host.length; i++) h = (h * 31 + host.charCodeAt(i)) % 360;
  return h;
}

/**
 * Site icon fetched through the ze-search favicon proxy (never directly from
 * the site). Shows the host's initial while loading or when unavailable.
 */
export function Favicon({
  host,
  enabled,
  size = "md",
  cachedOnly = false,
}: {
  host: string;
  enabled: boolean;
  size?: "sm" | "md";
  /** Never make the server contact the site; show the icon only if cached. */
  cachedOnly?: boolean;
}) {
  const [state, setState] = useState<"loading" | "ok" | "failed">("loading");
  const letter = host
    .replace(/^www\./, "")
    .charAt(0)
    .toUpperCase();
  const h = hue(host);
  const loaded = enabled && state === "ok";

  return (
    <span
      aria-hidden
      className={`relative grid shrink-0 ${size === "sm" ? "size-5" : "size-[1.375rem]"} place-items-center overflow-hidden rounded-md border border-line text-[0.68rem] font-semibold ${loaded ? "bg-raised dark:border-transparent dark:bg-[oklch(0.92_0.005_260)]" : "bg-raised"}`}
      style={{ color: `oklch(0.55 0.09 ${h})` }}
    >
      {!loaded && letter}
      {enabled && state !== "failed" && (
        <img
          src={faviconURL(host, cachedOnly)}
          alt=""
          width={16}
          height={16}
          loading="lazy"
          decoding="async"
          onLoad={() => setState("ok")}
          onError={() => setState("failed")}
          className={`absolute size-4 ${state === "ok" ? "opacity-100" : "opacity-0"}`}
        />
      )}
    </span>
  );
}
