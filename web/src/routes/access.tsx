import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { Loader2, TriangleAlert } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Logo } from "../components/chrome";
import { ApiError, exchangeAccessKey, getAuthSession } from "../lib/api";
import {
  applyAuthSession,
  captureAccessFragment,
  clearCapturedAccess,
  clearProfileClientState,
  purgeProfileHistoryOrWarn,
} from "../lib/auth";

type AccessState =
  | { kind: "working" }
  | { kind: "confirm_switch"; currentProfileId: string; targetProfileId: string }
  | { kind: "error"; message: string };

/**
 * `/access` fragment bootstrap shell.
 *
 * Reads `#k=<account-key>[&q=<query>]` synchronously from the fragment,
 * immediately strips the fragment from history with `replaceState`, and
 * exchanges the key in a same-origin POST body. Never prefetches, never
 * redirects bangs or renders prior-account data before auth succeeds.
 */
export function AccessPage() {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [captured] = useState(captureAccessFragment);
  const [state, setState] = useState<AccessState>(() =>
    captured.key
      ? { kind: "working" }
      : { kind: "error", message: "No account key was found in this link." },
  );
  const [switching, setSwitching] = useState(false);
  const started = useRef(false);

  useEffect(() => {
    document.title = "Signing in – ze-search";
  }, []);

  async function finishAuthenticated(q: string, expectedProfileId?: string) {
    clearCapturedAccess();
    try {
      const sess = await getAuthSession();
      // The exchange may already have set a new cookie: other tabs must drop the
      // previous profile's state too, so these failure paths broadcast.
      if (!sess.authenticated || (expectedProfileId && sess.profileId !== expectedProfileId)) {
        clearProfileClientState(qc, true);
        setSwitching(false);
        setState({
          kind: "error",
          message:
            "Your browser session changed before search could run. Open your setup link again.",
        });
        return;
      }
      applyAuthSession(qc, sess, true);
    } catch {
      clearProfileClientState(qc, true);
      setSwitching(false);
      setState({
        kind: "error",
        message: "Could not verify the signed-in profile before running your search. Try again.",
      });
      return;
    }
    if (q.trim()) {
      // Full navigation to the normal search entry point so custom bangs resolve
      // for the newly authenticated profile and `/access` is replaced in history.
      // Pass the non-secret profile ID as `_p` precondition so the server aborts
      // if another tab switches the cookie before `/search` arrives.
      const qs = new URLSearchParams({ q });
      if (expectedProfileId) qs.set("_p", expectedProfileId);
      window.location.replace(`/search?${qs.toString()}`);
      return;
    }
    void navigate({ to: "/", replace: true });
  }

  useEffect(() => {
    if (started.current || !captured.key) return;
    started.current = true;
    void exchangeAccessKey(captured.key, false)
      .then((res) => {
        if (res.status === "confirm_switch") {
          clearCapturedAccess();
          setState({
            kind: "confirm_switch",
            currentProfileId: res.currentProfileId ?? "",
            targetProfileId: res.targetProfileId ?? "",
          });
          return;
        }
        return finishAuthenticated(captured.q, res.profileId);
      })
      .catch((err: unknown) => {
        clearCapturedAccess();
        // A dropped connection can lose the body after Set-Cookie already
        // landed: tell other tabs to recheck. An API refusal set no cookie.
        if (!(err instanceof ApiError) || err.status === 0) clearProfileClientState(qc, true);
        setState({
          kind: "error",
          message:
            err instanceof ApiError
              ? err.message
              : "Could not sign in with this private setup link.",
        });
      });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  async function confirmSwitch() {
    if (!captured.key || switching || state.kind !== "confirm_switch") return;
    setSwitching(true);
    try {
      const res = await exchangeAccessKey(captured.key, true, state.currentProfileId);
      if (res.status === "confirm_switch") {
        // Another tab switched to a different profile before the user clicked confirm:
        // re-prompt with the newly active profile instead of silently switching away from it.
        setSwitching(false);
        setState({
          kind: "confirm_switch",
          currentProfileId: res.currentProfileId ?? "",
          targetProfileId: res.targetProfileId ?? "",
        });
        return;
      }
      // Cold /access tabs have no activeProfileHeader yet, so purge the outgoing profile explicitly.
      purgeProfileHistoryOrWarn(state.currentProfileId);
      clearProfileClientState(qc, true);
      await finishAuthenticated(captured.q, res.profileId);
    } catch (err) {
      if (!(err instanceof ApiError) || err.status === 0) {
        const outgoing = state.currentProfileId;
        clearProfileClientState(qc, true);
        // Server may have committed the switch before the response body was lost.
        void getAuthSession()
          .then((sess) => {
            if (!sess.authenticated || sess.profileId !== outgoing) {
              purgeProfileHistoryOrWarn(outgoing);
            }
          })
          .catch(() => {
            purgeProfileHistoryOrWarn(outgoing);
          });
      }
      setSwitching(false);
      setState({
        kind: "error",
        message: err instanceof ApiError ? err.message : "Could not switch profiles.",
      });
    }
  }

  return (
    <div className="safe-area-x flex min-h-dvh flex-col items-center justify-center py-12">
      <div className="w-full max-w-[26rem] space-y-6">
        <div className="flex justify-center">
          <Logo size="lg" wordmark="always" />
        </div>

        <div className="rounded-2xl border border-line bg-surface p-5 sm:p-6">
          {state.kind === "working" && (
            <div className="flex items-center justify-center gap-2.5 py-6 text-sm text-fg-soft">
              <Loader2 aria-hidden className="size-4 animate-spin text-muted" />
              Signing in…
            </div>
          )}

          {state.kind === "confirm_switch" && (
            <div className="space-y-4">
              <div className="flex items-start gap-2.5">
                <TriangleAlert aria-hidden className="mt-0.5 size-5 shrink-0 text-warn" />
                <div>
                  <h1 className="text-base font-semibold text-fg">Switch active profile?</h1>
                  <p className="mt-1 text-sm text-muted">
                    This browser is already signed in to{" "}
                    <code className="font-mono text-xs text-fg">{state.currentProfileId}</code>.
                    Continuing will sign out that session and switch to{" "}
                    <code className="font-mono text-xs text-fg">{state.targetProfileId}</code>.
                  </p>
                </div>
              </div>
              <div className="flex flex-wrap gap-2.5 pt-1">
                <button
                  type="button"
                  disabled={switching}
                  onClick={() => void confirmSwitch()}
                  className="inline-flex h-10 items-center gap-2 rounded-xl bg-fg px-4 text-sm font-medium text-bg disabled:opacity-50 pointer-coarse:min-h-11"
                >
                  {switching && <Loader2 aria-hidden className="size-4 animate-spin" />}
                  Switch profile
                </button>
                <Link
                  to="/"
                  replace
                  onClick={clearCapturedAccess}
                  className="inline-flex h-10 items-center rounded-xl border border-line-strong px-4 text-sm font-medium text-fg hover:bg-raised pointer-coarse:min-h-11"
                >
                  Stay signed in
                </Link>
              </div>
            </div>
          )}

          {state.kind === "error" && (
            <div className="space-y-4">
              <h1 className="text-base font-semibold text-fg">Could not sign in</h1>
              <p role="alert" className="text-sm text-danger">
                {state.message}
              </p>
              <Link
                to="/"
                replace
                onClick={clearCapturedAccess}
                className="inline-flex h-10 items-center rounded-xl bg-fg px-4 text-sm font-medium text-bg pointer-coarse:min-h-11"
              >
                Go to sign in
              </Link>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
