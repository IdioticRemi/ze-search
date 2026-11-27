import { Link } from "@tanstack/react-router";
import type { SearchParams } from "../lib/api";

export function SearchAllSites({ q, time, type, lang, omit }: SearchParams) {
  return (
    <Link
      to="/search"
      search={{ q, time, type, lang, omit }}
      className="inline-flex min-h-11 items-center text-sm text-link hover:underline"
    >
      Search all sites
    </Link>
  );
}

export function LensEmpty({ name, ...params }: SearchParams & { name: string }) {
  return (
    <div className="py-6">
      <p className="text-fg">
        No results for “{params.q}” in {name}.
      </p>
      <div className="flex flex-wrap gap-x-4">
        <SearchAllSites {...params} />
        {params.lang && (
          <Link
            to="/search"
            search={{
              q: params.q,
              time: params.time,
              type: params.type,
              lens: params.lens,
              omit: params.omit,
            }}
            className="inline-flex min-h-11 items-center text-sm text-link hover:underline"
          >
            Use my default language
          </Link>
        )}
      </div>
    </div>
  );
}
