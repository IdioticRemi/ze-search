import { Link } from "@tanstack/react-router";
import type { SearchParams } from "../lib/api";

export function SearchAllSites({ q, time, type }: SearchParams) {
  return (
    <Link
      to="/search"
      search={{ q, time, type }}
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
      <SearchAllSites {...params} />
    </div>
  );
}
