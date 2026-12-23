import type { ComponentProps } from "react";
import { useDestination } from "../lib/frontends";
import { linkProps } from "../lib/links";

/**
 * Every link to a page found by a search, so that all of them open in the
 * user's preferred front end. `url` is the original address.
 */
export function OutLink({
  url,
  newTab,
  title,
  ...props
}: Omit<ComponentProps<"a">, "href" | "target" | "rel"> & { url: string; newTab: boolean }) {
  const to = useDestination(url);
  // Small links have no room for a label, so each one says it here too.
  const hint = to ? `${title ? `${title} – opens` : "Opens"} in ${to.host}` : title;
  return <a {...props} href={to?.href ?? url} title={hint} {...linkProps(newTab)} />;
}

/** Names the front end a link opens in; nothing for links that open as they are. */
export function OpensIn({ url, className = "" }: { url: string; className?: string }) {
  const to = useDestination(url);
  return to && <span className={`wrap-anywhere text-muted ${className}`}>opens in {to.host}</span>;
}
