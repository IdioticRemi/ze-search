import { Link, useNavigate } from "@tanstack/react-router";
import { Languages, Search } from "lucide-react";
import { lazy, Suspense, useEffect, useState } from "react";
import type { Translation } from "../gen/api";
import type { SearchParams } from "../lib/api";

// Only fetched for a translation. Without it, the web search is still a press
// away, so a failed download mustn't take the page down.
const TranslationCard = lazy(() =>
  import("./translation-card").catch(() => ({ default: CardUnavailable })),
);

function CardUnavailable() {
  return (
    <p role="alert" className="rounded-xl border border-line bg-surface px-5 py-4 text-fg-soft">
      The translation couldn&apos;t be loaded. Check your connection and reload the page.
    </p>
  );
}

function Card(props: { translation: Translation; focus?: boolean }) {
  return (
    <Suspense
      fallback={<div className="min-h-52 rounded-xl border border-line bg-surface" aria-hidden />}
    >
      <TranslationCard {...props} />
    </Suspense>
  );
}

/** Replaces the results of a search that wasn't made. Set key to the query. */
export function HeldTranslation({
  translation,
  search,
}: {
  translation: Translation;
  search: SearchParams;
}) {
  return (
    <>
      <Card translation={translation} />
      <div className="mt-4 flex flex-wrap items-center gap-x-4 gap-y-2">
        <Link
          to="/search"
          search={{ ...search, web: "1" }}
          className="inline-flex h-9 items-center gap-1.5 rounded-lg border border-line-strong px-3 text-sm font-medium text-fg hover:bg-raised pointer-coarse:min-h-11"
        >
          <Search aria-hidden className="size-3.5" />
          Search the web
        </Link>
        <p className="min-w-0 flex-1 basis-52 text-sm text-muted">
          Nothing was sent to your search providers.
        </p>
      </div>
    </>
  );
}

/** For searches that may or may not ask for a translation. Set key to the query. */
export function TranslationOffer({ translation }: { translation: Translation }) {
  const [open, setOpen] = useState(false);
  if (open) return <Card translation={translation} focus />;
  return (
    <button
      type="button"
      onClick={() => setOpen(true)}
      className="inline-flex h-9 max-w-full items-center gap-1.5 rounded-lg border border-line px-3 text-sm text-fg-soft hover:border-line-strong hover:text-fg pointer-coarse:min-h-11"
    >
      <Languages aria-hidden className="size-3.5 shrink-0 text-accent" />
      <span className="truncate">Translate “{translation.text}”</span>
    </button>
  );
}

/** Translations are shown on the Web tab, whichever tab they were asked on. */
export function ShowTranslation({ q }: { q: string }) {
  const navigate = useNavigate();
  useEffect(() => {
    void navigate({ to: "/search", search: { q }, replace: true });
  }, [navigate, q]);
  return null;
}
