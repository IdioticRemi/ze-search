import { useEffect, useRef } from "react";
import { SessionErrorScreen, SignInGate } from "../components/auth-views";
import { AlertsLink, Logo, SavedLink, SettingsLink } from "../components/chrome";
import { SearchBox, type SearchBoxHandle } from "../components/search-box";
import { useAuthSession } from "../lib/auth";
import { historyOwnerFromSession } from "../lib/history";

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
      <header className="safe-area-x flex justify-end gap-1 py-2 [--page-gutter:0.5rem] sm:py-3 sm:[--page-gutter:0.75rem]">
        <SavedLink />
        <AlertsLink />
        <SettingsLink />
      </header>
      <main className="safe-area-x flex flex-1 flex-col items-center pt-[12dvh] pb-6 sm:pt-[18dvh] [@media(max-height:500px)]:pt-2">
        <h1 className="sr-only">ze-search</h1>
        <div className="mb-7 sm:mb-9 [@media(max-height:500px)]:mb-4">
          <Logo size="lg" wordmark="always" />
        </div>
        <div className="w-full max-w-[40rem]">
          <SearchBox
            ref={box}
            size="lg"
            autoFocus
            historyOwner={historyOwnerFromSession(session)}
          />
          <nav
            aria-label="Bang shortcuts"
            className="mx-auto mt-5 grid max-w-sm grid-cols-2 gap-2 sm:flex sm:max-w-none sm:justify-center"
          >
            {SHORTCUTS.map((s) => (
              <button
                key={s.trigger}
                type="button"
                onClick={() => box.current?.insertBang(s.trigger)}
                className="group inline-flex min-h-11 items-center justify-between gap-2 rounded-lg border border-line bg-surface px-3 text-sm text-fg-soft hover:border-line-strong hover:bg-hover hover:text-fg sm:min-h-9 pointer-coarse:min-h-11"
              >
                {s.name}
                <span className="font-mono text-[0.8rem] text-muted group-hover:text-link">
                  !{s.trigger}
                </span>
              </button>
            ))}
          </nav>
          <p className="mt-3 text-center text-sm text-muted">
            Type <kbd className="font-mono font-medium text-fg">!</kbd> to search other sites
            directly.
          </p>
        </div>
      </main>
    </div>
  );
}
