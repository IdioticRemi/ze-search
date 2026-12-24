import { notifyManager, useQueryClient } from "@tanstack/react-query";
import { createContext, useSyncExternalStore } from "react";
import type { Frontend } from "../gen/api";
import { prefsQuery } from "./queries";

/** Limit enforced by the server. */
export const MAX_FRONTENDS = 20;

type Preset = {
  site: string;
  label: string;
  /** Asks for the destination in Settings. Never names a public instance. */
  hint: string;
  placeholder: string;
  /** Every domain of the site; the server maps the others to `site`. */
  domains: string[];
  /** Path and query at the front end, or null when it may not have the page. */
  map: (host: string, url: URL) => string | null;
};

/** Invidious and Nitter don't serve every page with a slash at the end. */
const trimSlash = (pathname: string) => pathname.replace(/\/+$/, "") || "/";

const TABS = "(/(videos|shorts|streams|live|playlists|community|posts|about))?$";
const YOUTUBE_PATHS = [
  /^\/$/,
  /^\/(shorts|embed|live|v|e)\/[\w-]{11}$/,
  /^\/hashtag\/[^/]+$/,
  new RegExp(`^/channel/UC[\\w-]{22}${TABS}`),
  new RegExp(`^/(@|c/|user/)[^/]+${TABS}`),
];

function mapYouTube(host: string, { pathname: path, search, searchParams }: URL): string | null {
  const pathname = trimSlash(path);
  const same = pathname + search;
  if (host === "youtu.be") {
    const id = /^\/([\w-]{11})$/.exec(pathname)?.[1];
    return id && !searchParams.has("v") ? `/watch?v=${id}${search.replace("?", "&")}` : null;
  }
  if (!["youtube.com", "m.youtube.com", "music.youtube.com", "youtube-nocookie.com"].includes(host))
    return null;
  if (pathname === "/watch") return /^[\w-]{11}$/.test(searchParams.get("v") ?? "") ? same : null;
  if (pathname === "/playlist") return searchParams.get("list") ? same : null;
  // The rest of YouTube Music has its own pages.
  if (host === "music.youtube.com") return null;
  if (pathname === "/results") return searchParams.get("search_query") ? same : null;
  return YOUTUBE_PATHS.some((p) => p.test(pathname)) ? same : null;
}

const REDDIT_PATHS = [
  /^\/((best|hot|new|top|rising|controversial|search)\/?)?$/,
  /^\/comments\/\w+(\/|$)/,
  /^\/r\/[\w+-]+\/?$/,
  /^\/r\/[\w+-]+\/(best|hot|new|top|rising|controversial|search)\/?$/,
  // Not /r/<sub>/s/<id>: old.reddit.com doesn't open share links.
  /^\/r\/[\w+-]+\/(comments|duplicates)\/\w+(\/|$)/,
  /^\/r\/[\w+-]+\/wiki(\/|$)/,
  /^\/user\/[\w-]+(\/?|\/(submitted|comments)(\/.*)?)$/,
];

function mapReddit(host: string, { pathname, search }: URL): string | null {
  if (host === "redd.it") {
    const id = /^\/(\w+)\/?$/.exec(pathname)?.[1];
    return id ? `/comments/${id}${search}` : null;
  }
  // Old, mobile and language addresses (de.reddit.com) show the same pages.
  if (!/^((old|new|np|amp|[a-z]{2}|m|i)\.)?reddit\.com$/.test(host)) return null;
  // Only the new Reddit has gallery pages; the post has the same id.
  const gallery = /^\/gallery\/(\w+)\/?$/.exec(pathname)?.[1];
  if (gallery) return `/comments/${gallery}${search}`;
  // Redlib has a user's lists only under /user/.
  const path = pathname.replace(/^\/u\//, "/user/");
  return REDDIT_PATHS.some((p) => p.test(path)) ? path + search : null;
}

/** First path segments of X that aren't user names. */
const X_PAGES =
  /^\/(about|account|compose|download|explore|hashtag|home|i|intent|jobs|login|logout|messages|notifications|oauth|privacy|search|settings|share|signup|tos|who_to_follow)(\/|$)/i;

function mapX(host: string, { pathname: path, search, searchParams }: URL): string | null {
  const pathname = trimSlash(path);
  if (!/^(mobile\.|m\.)?(x|twitter)\.com$/.test(host)) return null;
  const status = /^\/i\/(?:web\/)?status\/(\d+)$/.exec(pathname)?.[1];
  if (status) return `/i/status/${status}${search}`;
  if (pathname === "/search") return searchParams.get("q") ? pathname + search : null;
  if (pathname === "/" || /^\/hashtag\/[^/]+$/.test(pathname)) return pathname + search;
  if (X_PAGES.test(pathname)) return null;
  return /^\/\w{1,15}(\/(with_replies|media|status(es)?\/\d+(\/(photo|video)\/\d)?))?$/.test(
    pathname,
  )
    ? pathname + search
    : null;
}

export const PRESETS: readonly Preset[] = [
  {
    site: "youtube.com",
    label: "YouTube",
    hint: "The address of your Invidious instance.",
    placeholder: "https://invidious.example",
    domains: ["youtube.com", "youtu.be", "youtube-nocookie.com"],
    map: mapYouTube,
  },
  {
    site: "reddit.com",
    label: "Reddit",
    hint: "https://old.reddit.com, or the address of your Redlib instance.",
    placeholder: "https://old.reddit.com",
    domains: ["reddit.com", "redd.it"],
    map: mapReddit,
  },
  {
    site: "x.com",
    label: "X / Twitter",
    hint: "The address of your Nitter instance.",
    placeholder: "https://nitter.example",
    domains: ["x.com", "twitter.com"],
    map: mapX,
  },
];

export type Destination = { href: string; host: string };

function parse(url: string): URL | null {
  // Not URL.canParse: Safari 16 doesn't have it.
  try {
    const u = new URL(url);
    return u.protocol === "https:" || u.protocol === "http:" ? u : null;
  } catch {
    return null;
  }
}

/**
 * Where a link opens instead, or null for its own address. Only for the href
 * of a rendered link: saving, rules, alerts and requests need the original.
 */
export function destination(url: string, frontends: readonly Frontend[]): Destination | null {
  if (frontends.length === 0) return null;
  const from = parse(url);
  // Another port or a login is another service, not the site itself.
  if (!from || from.port || from.username || from.password) return null;
  const host = from.hostname.replace(/\.$/, "");
  let match: Frontend | undefined;
  let matched = "";
  for (const f of frontends) {
    for (const domain of PRESETS.find((p) => p.site === f.site)?.domains ?? [f.site]) {
      // The most specific rule wins.
      if ((host === domain || host.endsWith(`.${domain}`)) && domain.length > matched.length) {
        match = f;
        matched = domain;
      }
    }
  }
  const to = match && parse(match.origin);
  if (!match || !to || to.hostname === host) return null;
  const preset = PRESETS.find((p) => p.site === match.site);
  const path = preset ? preset.map(host.replace(/^www\./, ""), from) : from.pathname + from.search;
  return path === null ? null : { href: to.origin + path + from.hash, host: to.host };
}

const NONE: readonly Frontend[] = [];

/**
 * The signed-in user's rules, provided once by the root layout; undefined
 * while they load.
 */
export const FrontendsContext = createContext<readonly Frontend[] | undefined>(NONE);

/**
 * Reads the preferences that the page loads. It follows the cache rather than
 * one query, so clearing a profile's data drops its rules at once.
 */
export function useLoadedFrontends(): readonly Frontend[] | undefined {
  const qc = useQueryClient();
  return useSyncExternalStore(
    (changed) => qc.getQueryCache().subscribe(notifyManager.batchCalls(changed)),
    () => {
      const state = qc.getQueryState(prefsQuery.queryKey);
      if (state?.data) return state.data.frontends ?? NONE;
      // Links must keep working when the preferences can't be loaded.
      const loading =
        !state ||
        (state.fetchStatus === "fetching" && !state.fetchFailureCount && !state.errorUpdateCount);
      return loading ? undefined : NONE;
    },
  );
}
