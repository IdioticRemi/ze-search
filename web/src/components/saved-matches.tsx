import { Link } from "@tanstack/react-router";
import { savedTitle, type SavedMatches } from "../lib/saved";
import { OpensIn, OutLink } from "./out-link";

/**
 * Saved items that match the search. No favicons: fetching one would tell the
 * icon source which sites are in the library.
 */
export function SavedMatchesCard({ matches, newTab }: { matches: SavedMatches; newTab: boolean }) {
  return (
    <section
      aria-labelledby="saved-matches"
      className="mb-2 min-w-0 rounded-xl border border-line bg-surface px-4 py-2"
    >
      <header className="flex items-center justify-between gap-3 text-sm">
        <h2 id="saved-matches" className="font-medium text-fg">
          From your library
        </h2>
        <Link
          to="/saved"
          search={{ q: matches.q }}
          className="inline-flex min-h-8 shrink-0 items-center text-link hover:underline pointer-coarse:min-h-11"
        >
          All matches
        </Link>
      </header>
      <ul>
        {matches.items.map((it) => (
          <li
            key={it.id}
            className="relative -mx-2 flex min-h-8 flex-col justify-center rounded-lg px-2 py-1 hover:bg-hover has-[[data-result-link]:focus-visible]:bg-hover pointer-coarse:min-h-11 before:absolute before:inset-y-2 before:left-0 before:w-0.5 before:rounded-full before:bg-accent before:opacity-0 has-[[data-result-link]:focus-visible]:before:opacity-100"
          >
            <div className="flex min-w-0 items-baseline gap-2">
              {/* j/k step through these rows before the web results below. */}
              <OutLink
                url={it.url}
                newTab={newTab}
                data-result-link
                className="min-w-0 truncate text-[0.9375rem] font-medium text-link underline-offset-[3px] visited:text-visited after:absolute after:inset-0 hover:underline focus-visible:underline focus-visible:outline-none"
              >
                {savedTitle(it)}
              </OutLink>
              <span className="max-w-[40%] shrink-0 truncate text-[0.8125rem] text-muted">
                {it.host}
              </span>
            </div>
            <OpensIn url={it.url} className="truncate text-[0.8125rem]" />
            {it.notes.trim() && <p className="truncate text-sm text-fg-soft">{it.notes}</p>}
          </li>
        ))}
      </ul>
    </section>
  );
}
