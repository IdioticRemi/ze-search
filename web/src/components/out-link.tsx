import { useContext, type ComponentProps } from "react";
import { destination, FrontendsContext } from "../lib/frontends";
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
  const frontends = useContext(FrontendsContext);
  const to = frontends && destination(url, frontends);
  // Small links have no room for a label, so each one says it here too.
  const hint = to ? `${title ? `${title} – opens` : "Opens"} in ${to.host}` : title;
  // Until the rules load, a link must not open the site the user avoids.
  const href = frontends && (to?.href ?? url);
  return <a {...props} href={href} title={hint} {...linkProps(newTab)} />;
}

/** Names the front end a link opens in; nothing for links that open as they are. */
export function OpensIn({ url, className = "" }: { url: string; className?: string }) {
  const to = destination(url, useContext(FrontendsContext) ?? []);
  return to && <span className={`wrap-anywhere text-muted ${className}`}>opens in {to.host}</span>;
}
