import { Link } from "@tanstack/react-router";
import type { SearchLanguage } from "../lib/languages";
import type { VerticalId } from "../lib/verticals";

export function EmptyResults({
  q,
  page,
  time,
  lang,
  omit,
  omittedHosts = [],
  type,
  onEditQuery,
}: {
  q: string;
  page?: string;
  time?: string;
  lang?: SearchLanguage;
  omit?: string;
  omittedHosts?: string[];
  type?: VerticalId;
  onEditQuery: () => void;
}) {
  const heading =
    type === "images"
      ? "No images for "
      : type === "videos"
        ? "No videos found for "
        : type === "maps"
          ? "No places found for "
          : page
            ? "No more results for "
            : "No results for ";
  const action =
    "inline-flex min-h-9 items-center rounded-lg border border-line bg-surface px-3 text-sm text-fg-soft hover:border-line-strong hover:bg-hover hover:text-fg pointer-coarse:min-h-11";
  return (
    <div className="py-6 [overflow-wrap:anywhere]">
      <p className="text-lg text-fg">
        {heading}
        <span className="font-semibold">&ldquo;{q}&rdquo;</span>
      </p>
      <p className="mt-1 text-sm text-muted">
        {type === "maps" ? "Try adding a city or region." : "Try fewer or more general words."}
      </p>
      {omittedHosts.length === 1 && (
        <p className="mt-1 text-sm text-muted">Excluding {omittedHosts[0]}.</p>
      )}
      <div className="mt-4 flex flex-wrap gap-2">
        <button type="button" onClick={onEditQuery} className={action + " font-medium"}>
          {type === "news" ? "Edit the headline" : "Edit the search"}
        </button>
        {page && (
          <Link to="/search" search={{ q, time, type, lang, omit }} className={action}>
            Back to first page
          </Link>
        )}
        {omittedHosts.length > 0 && (
          <Link to="/search" search={{ q, page, time, type, lang }} className={action}>
            {omittedHosts.length === 1 ? "Remove exclusion" : "Remove exclusions"}
          </Link>
        )}
        {time && (
          <Link to="/search" search={{ q, type, lang, omit }} className={action}>
            Search any time
          </Link>
        )}
        {lang && (
          <Link to="/search" search={{ q, type, time, omit }} className={action}>
            Use my default language
          </Link>
        )}
        {type && type !== "web" && (
          <Link to="/search" search={{ q, time, lang, omit }} className={action}>
            Search Web
          </Link>
        )}
      </div>
    </div>
  );
}
