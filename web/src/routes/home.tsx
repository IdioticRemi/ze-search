import { useEffect, useRef } from "react";
import { SessionErrorScreen, SignInGate } from "../components/auth-views";
import { Logo, SettingsLink } from "../components/chrome";
import { SearchBox, type SearchBoxHandle } from "../components/search-box";
import { useAuthSession } from "../lib/auth";

const SHORTCUTS = [
  { trigger: "w", name: "Wikipedia" },
  { trigger: "yt", name: "YouTube" },
  { trigger: "gh", name: "GitHub" },
  { trigger: "r", name: "Reddit" },
];

export function HomePage() {
  const {
    session,
    keyMode,
    modeKnown,
    authenticated,
    waitingForSession,
    error,
    isFetching,
    refetch,
  } = useAuthSession();
  const box = useRef<SearchBoxHandle>(null);
  useEffect(() => {
    document.title = "ze-search";
  }, []);

  if (waitingForSession) {
    return <div className="min-h-dvh" />;
  }
  if (!modeKnown) {
    return (
      <SessionErrorScreen error={error} retrying={isFetching} onRetry={() => void refetch()} />
    );
  }
  if (keyMode && !authenticated) {
    return <SignInGate />;
  }

  return (
    <div key={session?.profileId ?? "none"} className="flex min-h-dvh flex-col">
      <header className="safe-area-x flex justify-end py-2 [--page-gutter:0.5rem] sm:py-3 sm:[--page-gutter:0.75rem]">
        <SettingsLink />
      </header>
      <main className="safe-area-x flex flex-1 flex-col items-center pt-[12vh] sm:pt-[18vh]">
        <h1 className="sr-only">ze-search</h1>
        <div className="mb-9">
          <Logo size="lg" wordmark="always" />
        </div>
        <div className="w-full max-w-[40rem]">
          <SearchBox ref={box} size="lg" autoFocus />
          <nav
            aria-label="Bang shortcuts"
            className="mt-5 flex flex-wrap items-center justify-center gap-2"
          >
            {SHORTCUTS.map((s) => (
              <button
                key={s.trigger}
                type="button"
                onClick={() => box.current?.insertBang(s.trigger)}
                className="inline-flex h-9 items-center gap-1.5 rounded-lg border border-line bg-surface px-3 text-sm text-fg-soft hover:border-line-strong hover:text-fg pointer-coarse:min-h-11"
              >
                {s.name}
                <span className="font-mono text-[0.8rem] text-muted">!{s.trigger}</span>
              </button>
            ))}
          </nav>
        </div>
      </main>
    </div>
  );
}
