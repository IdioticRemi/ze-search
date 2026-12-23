import { Link } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { SessionErrorScreen, SignInGate } from "../components/auth-views";
import { AlertsLink, Logo, SavedLink, SettingsLink } from "../components/chrome";
import { HomeShortcuts } from "../components/home-shortcuts";
import { SearchBox, type SearchBoxHandle } from "../components/search-box";
import type { Shortcut } from "../gen/api";
import { useAuthSession } from "../lib/auth";
import { historyOwnerFromSession, type HistoryOwner } from "../lib/history";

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
          <SearchWithShortcuts historyOwner={historyOwnerFromSession(session)} />
          <p className="mt-3 text-center text-sm text-muted">
            Type <kbd className="font-mono font-medium text-fg">!</kbd> to search other sites
            directly.{" "}
            <Link
              to="/settings"
              hash="shortcuts"
              aria-label="Edit shortcuts"
              className="relative ml-1 whitespace-nowrap text-link hover:underline pointer-coarse:before:absolute pointer-coarse:before:-inset-x-3 pointer-coarse:before:-inset-y-3"
            >
              Edit
            </Link>
          </p>
        </div>
      </main>
    </div>
  );
}

/** Mounted per profile, so a selected lens never carries over to another one. */
function SearchWithShortcuts({ historyOwner }: { historyOwner: HistoryOwner | null }) {
  const box = useRef<SearchBoxHandle>(null);
  const [lens, setLens] = useState<Shortcut | null>(null);
  return (
    <>
      <SearchBox
        ref={box}
        size="lg"
        autoFocus
        lens={lens?.lensId?.toString()}
        lensName={lens?.label}
        historyOwner={historyOwner}
      />
      <HomeShortcuts
        activeLens={lens?.lensId}
        onBang={(trigger) => {
          setLens(null);
          box.current?.insertBang(trigger);
        }}
        onLens={(shortcut) => {
          if (shortcut.lensId === lens?.lensId) {
            setLens(null);
            box.current?.focus({ select: false });
            return;
          }
          setLens(shortcut);
          box.current?.clearBang();
        }}
      />
    </>
  );
}
