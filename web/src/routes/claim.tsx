import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Loader2, TriangleAlert } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { IssuedKeyCard, PrivacyLimitsNote } from "../components/auth-views";
import { Logo } from "../components/chrome";
import type { AuthSession, ClaimPreviewResponse, IssuedKeyResponse } from "../gen/api";
import {
  ApiError,
  getAuthEpoch,
  getAuthSession,
  previewClaim,
  redeemClaim,
  type ClaimKind,
} from "../lib/api";
import {
  applyAuthSession,
  authSessionQuery,
  captureClaimToken,
  clearCapturedClaim,
  clearProfileClientState,
  onAuthReset,
  purgeProfileHistoryOrWarn,
  useAuthSession,
} from "../lib/auth";

const COPY: Record<
  ClaimKind,
  {
    pageTitle: string;
    heading: string;
    description: string;
    button: string;
    issuedTitle: string;
    issuedSubtitle: string;
  }
> = {
  owner_claim: {
    pageTitle: "Claim profile – ze-search",
    heading: "Claim your personal profile",
    description:
      "This one-time link issues a permanent account key for your personal search profile only. It grants no installation management privileges.",
    button: "Claim profile",
    issuedTitle: "Your personal profile is ready",
    issuedSubtitle: "Your settings are preserved under this profile.",
  },
  invite: {
    pageTitle: "Accept invitation – ze-search",
    heading: "Create your private profile",
    description:
      "Accepting this one-time invitation creates a private search profile with neutral defaults. Optional outbound features (suggestions, automatic AI, places, currency rates) start off until you enable them in Settings.",
    button: "Create private profile",
    issuedTitle: "Your private profile is ready",
    issuedSubtitle: "Use this permanent key to sign in on any device.",
  },
  recovery: {
    pageTitle: "Recover profile – ze-search",
    heading: "Recover your profile",
    description:
      "Redeeming this one-time link generates a fresh permanent account key for your existing encrypted settings. Any previous key and sessions have already been revoked.",
    button: "Generate new account key",
    issuedTitle: "New account key issued",
    issuedSubtitle: "Your encrypted settings remain intact.",
  },
};

/** Base back-off between failed session checks after a redemption. */
export const CLAIM_RETRY_MS = 400;

export function ClaimPage({ kind }: { kind: ClaimKind }) {
  const qc = useQueryClient();
  const copy = COPY[kind];
  const [token] = useState(() => captureClaimToken(kind));

  const [preview, setPreview] = useState<ClaimPreviewResponse | null>(null);
  const [previewErr, setPreviewErr] = useState<string>(() =>
    token ? "" : "No one-time token was found in this link.",
  );
  const [loadingPreview, setLoadingPreview] = useState<boolean>(!!token);
  const [confirmedForProfile, setConfirmedForProfile] = useState<string | null>(null);
  const [issued, setIssued] = useState<IssuedKeyResponse | null>(null);
  const [sessionChanged, setSessionChanged] = useState(false);
  // Set when a redeemed key had to stay hidden: "switched" when the live session
  // is another profile or signed out, "unconfirmed" when it couldn't be checked.
  // "lost" when the redeem response itself never arrived.
  const [keyHidden, setKeyHidden] = useState<{
    reason: "switched" | "unconfirmed" | "lost";
    profileId: string;
  } | null>(null);
  const selfResetting = useRef(false);
  const hasIssued = useRef(false);
  const { session } = useAuthSession();

  useEffect(() => {
    return onAuthReset(() => {
      // Ignore only our own synchronous reset calls, and do not tear down an
      // unredeemed claim/invite preview if another tab signs out of an old session.
      if (selfResetting.current || !hasIssued.current) return;
      hasIssued.current = false;
      setIssued(null);
      setPreview(null);
      setSessionChanged(true);
    });
  }, []);

  // Hide any issued-key or preview state immediately if another tab signs out,
  // deletes this profile, or switches to a different profile.
  const sessionMismatch = Boolean(
    issued && session && (!session.authenticated || session.profileId !== issued.profileId),
  );
  const showSessionChanged = sessionChanged || sessionMismatch;
  const visibleIssued = !showSessionChanged ? issued : null;
  // Always prefer live session state once loaded so cross-tab switches or
  // sign-outs immediately update (or clear) the switch confirmation target.
  const activeProfileId =
    session !== undefined
      ? session.authenticated && session.profileId && session.profileId !== preview?.profileId
        ? session.profileId
        : ""
      : (preview?.currentProfileId ?? "");
  // Bind switch confirmation strictly to the exact profile ID the user confirmed
  // so a cross-tab switch from Profile A to Profile B automatically unchecks it.
  const confirmSwitch = Boolean(activeProfileId && confirmedForProfile === activeProfileId);

  useEffect(() => {
    document.title = copy.pageTitle;
  }, [copy.pageTitle]);

  useEffect(() => {
    if (!token) return;
    let active = true;
    void previewClaim(kind, token)
      .then((res) => {
        if (!active) return;
        setPreview(res);
        setLoadingPreview(false);
      })
      .catch((err: unknown) => {
        if (!active) return;
        clearCapturedClaim();
        setPreviewErr(
          err instanceof ApiError
            ? err.message
            : "This link is invalid, expired or has already been used.",
        );
        setLoadingPreview(false);
      });
    return () => {
      active = false;
    };
  }, [kind, token]);

  const redeem = useMutation({
    mutationFn: (vars: { confirmSwitch: boolean; expectedProfileId?: string }) =>
      redeemClaim(kind, token, vars.confirmSwitch, vars.expectedProfileId),
    onError: (err, vars) => {
      if (!(err instanceof ApiError) || err.status === 0) {
        // The response may have been lost after Set-Cookie switched profiles:
        // tell other tabs, and this one, to recheck the session.
        selfResetting.current = true;
        try {
          // Recovery resets the account key even when no tab currently holds the revoked session.
          if (kind === "recovery") purgeProfileHistoryOrWarn(preview?.profileId);
          if (vars.expectedProfileId) purgeProfileHistoryOrWarn(vars.expectedProfileId);
          clearProfileClientState(qc, true);
        } finally {
          selfResetting.current = false;
        }
        void qc.invalidateQueries({ queryKey: authSessionQuery.queryKey });
        clearCapturedClaim();
        setPreview(null);
        setKeyHidden({ reason: "lost", profileId: preview?.profileId ?? "" });
        setSessionChanged(true);
        return;
      }
      if (err instanceof ApiError && err.code === "confirm_switch_required") {
        // Refresh session so the confirmation checkbox updates to the newly signed-in profile.
        setConfirmedForProfile(null);
        void qc.invalidateQueries({ queryKey: authSessionQuery.queryKey });
      }
    },
    onSuccess: async (res, vars) => {
      clearCapturedClaim();
      const outgoing =
        vars.expectedProfileId && vars.expectedProfileId !== res.profileId
          ? vars.expectedProfileId
          : undefined;
      const hideKey = (reason: "switched" | "unconfirmed") => {
        hasIssued.current = false;
        setIssued(null);
        setPreview(null);
        setKeyHidden({ reason, profileId: res.profileId });
        setSessionChanged(true);
        // Redemption already set the claimed profile's cookie: drop cached profile
        // state here and in other tabs, and re-read the session.
        selfResetting.current = true;
        try {
          // Recovery resets the account key even when no tab currently holds the revoked session.
          if (kind === "recovery") purgeProfileHistoryOrWarn(res.profileId);
          if (outgoing) purgeProfileHistoryOrWarn(outgoing);
          clearProfileClientState(qc, true);
        } finally {
          selfResetting.current = false;
        }
        void qc.invalidateQueries({ queryKey: authSessionQuery.queryKey });
      };
      // An epoch bump alone is not proof of a cross-tab switch: our own session
      // refetch noticing the new cookie bumps it too. Reveal the key only once the
      // live server session is confirmed as the claimed profile, retrying on churn.
      for (let attempt = 0; attempt < 3; attempt++) {
        const checkEpoch = getAuthEpoch();
        let sess: AuthSession;
        try {
          sess = await getAuthSession();
        } catch {
          // Never assume the session: another tab may have switched the shared
          // cookie before this tab heard about it. Back off, retry, then fail closed.
          if (attempt < 2) await new Promise((r) => setTimeout(r, CLAIM_RETRY_MS * (attempt + 1)));
          continue;
        }
        if (getAuthEpoch() !== checkEpoch) continue;
        if (!sess.authenticated || sess.profileId !== res.profileId) {
          hideKey("switched");
          return;
        }
        // Suppress our own callback strictly around the synchronous reset calls
        // (zero awaits inside), with a single cross-tab broadcast via applyAuthSession.
        selfResetting.current = true;
        try {
          if (kind === "recovery") purgeProfileHistoryOrWarn(res.profileId);
          if (outgoing) purgeProfileHistoryOrWarn(outgoing);
          clearProfileClientState(qc, false);
          applyAuthSession(qc, sess, true);
        } finally {
          selfResetting.current = false;
        }
        hasIssued.current = true;
        setSessionChanged(false);
        setIssued(res);
        return;
      }
      hideKey("unconfirmed");
    },
  });

  return (
    <div className="safe-area-x flex min-h-dvh flex-col items-center justify-center py-12">
      <div className="w-full max-w-[33rem] space-y-6">
        <div className="flex justify-center">
          <Logo size="lg" wordmark="always" />
        </div>

        {showSessionChanged ? (
          <div className="space-y-4 rounded-2xl border border-line bg-surface p-5 sm:p-6">
            <h1 className="text-base font-semibold text-fg">
              {keyHidden?.reason === "unconfirmed"
                ? "Couldn't confirm your session"
                : keyHidden?.reason === "lost"
                  ? "Connection lost"
                  : "Session changed"}
            </h1>
            {keyHidden?.reason === "lost" && (
              <p role="alert" className="text-sm text-danger">
                The connection dropped while redeeming this link, so it may already be used. If this
                browser is now signed in to the new profile, replace its key in Settings → Account.
                Otherwise ask the server operator for a new link.
              </p>
            )}
            {keyHidden?.reason !== "unconfirmed" && keyHidden?.reason !== "lost" && (
              <p className="text-sm text-muted">
                This browser&apos;s session was signed out or switched in another tab.
              </p>
            )}
            {keyHidden?.reason === "switched" && (
              <p role="alert" className="text-sm text-danger">
                This link was used, but its account key could not be shown safely. Ask the server
                operator for a recovery link for{" "}
                <code className="font-mono text-xs">{keyHidden.profileId}</code>.
              </p>
            )}
            {keyHidden?.reason === "unconfirmed" && (
              <p role="alert" className="text-sm text-danger">
                This link was used, but this tab couldn&apos;t reach the server to confirm which
                profile it&apos;s signed in to, so the account key stays hidden. If this browser is
                still signed in to <code className="font-mono text-xs">{keyHidden.profileId}</code>,
                replace its key in Settings → Account. Otherwise ask the server operator for a
                recovery link.
              </p>
            )}
            <Link
              to="/"
              onClick={clearCapturedClaim}
              className="inline-flex h-10 items-center rounded-xl bg-fg px-4 text-sm font-medium text-bg pointer-coarse:min-h-11"
            >
              Back to home
            </Link>
          </div>
        ) : visibleIssued ? (
          <IssuedKeyCard
            issued={visibleIssued}
            title={copy.issuedTitle}
            subtitle={copy.issuedSubtitle}
          />
        ) : (
          <div className="space-y-5 rounded-2xl border border-line bg-surface p-5 sm:p-6">
            {loadingPreview ? (
              <div className="flex items-center justify-center gap-2 py-6 text-sm text-fg-soft">
                <Loader2 aria-hidden className="size-4 animate-spin text-muted" />
                Checking link…
              </div>
            ) : previewErr ? (
              <div className="space-y-4">
                <h1 className="text-base font-semibold text-fg">Link unavailable</h1>
                <p role="alert" className="text-sm text-danger">
                  {previewErr}
                </p>
                <Link
                  to="/"
                  onClick={clearCapturedClaim}
                  className="inline-flex h-10 items-center rounded-xl bg-fg px-4 text-sm font-medium text-bg pointer-coarse:min-h-11"
                >
                  Back to home
                </Link>
              </div>
            ) : (
              preview && (
                <>
                  <div>
                    <h1 className="text-lg font-semibold text-fg">{copy.heading}</h1>
                    <p className="mt-1.5 text-sm leading-relaxed text-muted">{copy.description}</p>
                  </div>

                  {preview.profileId && (
                    <div className="rounded-xl border border-line bg-bg px-3.5 py-2.5 text-sm">
                      <span className="text-muted">Profile ID: </span>
                      <code className="font-mono text-xs text-fg">{preview.profileId}</code>
                    </div>
                  )}

                  {activeProfileId && (
                    <label className="flex items-start gap-2.5 rounded-xl border border-warn/40 bg-warn/8 p-3.5 text-sm text-fg-soft">
                      <input
                        type="checkbox"
                        checked={confirmSwitch}
                        onChange={(e) =>
                          setConfirmedForProfile(e.target.checked ? activeProfileId : null)
                        }
                        className="mt-1 size-4 shrink-0"
                      />
                      <span>
                        <TriangleAlert
                          aria-hidden
                          className="mr-1 inline size-4 align-text-bottom text-warn"
                        />
                        This browser is already signed in to{" "}
                        <code className="font-mono text-xs text-fg">{activeProfileId}</code>.
                        Confirm switching this browser to the claimed profile.
                      </span>
                    </label>
                  )}

                  {redeem.isError && (
                    <p role="alert" className="text-sm text-danger">
                      {redeem.error instanceof ApiError
                        ? redeem.error.message
                        : "Could not complete this request."}
                    </p>
                  )}

                  <div className="flex flex-wrap items-center gap-3">
                    <button
                      type="button"
                      disabled={redeem.isPending || (!!activeProfileId && !confirmSwitch)}
                      onClick={() =>
                        redeem.mutate({
                          confirmSwitch,
                          expectedProfileId: activeProfileId || undefined,
                        })
                      }
                      className="inline-flex h-10 items-center gap-2 rounded-xl bg-fg px-4 text-sm font-medium text-bg disabled:opacity-50 pointer-coarse:min-h-11"
                    >
                      {redeem.isPending && <Loader2 aria-hidden className="size-4 animate-spin" />}
                      {copy.button}
                    </button>
                    <Link
                      to="/"
                      onClick={clearCapturedClaim}
                      className="inline-flex h-10 items-center rounded-xl px-3 text-sm font-medium text-muted hover:bg-raised hover:text-fg pointer-coarse:min-h-11"
                    >
                      Cancel
                    </Link>
                  </div>
                  <PrivacyLimitsNote />
                </>
              )
            )}
          </div>
        )}
      </div>
    </div>
  );
}
