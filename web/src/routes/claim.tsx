import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Loader2, TriangleAlert } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { IssuedKeyCard, PrivacyLimitsNote } from "../components/auth-views";
import { Logo } from "../components/chrome";
import type { AuthSession, ClaimPreviewResponse, IssuedKeyResponse } from "../gen/api";
import { ApiError, getAuthSession, previewClaim, redeemClaim, type ClaimKind } from "../lib/api";
import {
  applyAuthSession,
  captureClaimToken,
  clearCapturedClaim,
  clearProfileClientState,
  onAuthReset,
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

export function ClaimPage({ kind }: { kind: ClaimKind }) {
  const qc = useQueryClient();
  const copy = COPY[kind];
  const [token] = useState(() => captureClaimToken(kind));

  const [preview, setPreview] = useState<ClaimPreviewResponse | null>(null);
  const [previewErr, setPreviewErr] = useState<string>(() =>
    token ? "" : "No one-time token was found in this link.",
  );
  const [loadingPreview, setLoadingPreview] = useState<boolean>(!!token);
  const [confirmSwitch, setConfirmSwitch] = useState(false);
  const [issued, setIssued] = useState<IssuedKeyResponse | null>(null);
  const [sessionChanged, setSessionChanged] = useState(false);
  const selfRedeeming = useRef(false);
  const hasIssued = useRef(false);
  const { session } = useAuthSession();

  useEffect(() => {
    return onAuthReset(() => {
      // Ignore our own cache reset during redemption, and do not tear down an
      // unredeemed claim/invite preview if another tab signs out of an old session.
      if (selfRedeeming.current || !hasIssued.current) return;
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
    mutationFn: () => redeemClaim(kind, token, confirmSwitch),
    onSuccess: async (res) => {
      selfRedeeming.current = true;
      try {
        clearCapturedClaim();
        let sess: AuthSession;
        try {
          const fetched = await getAuthSession();
          sess = fetched ?? { authMode: "key", authenticated: true, profileId: res.profileId };
        } catch {
          // Follow-up session check failed transiently, but the server already
          // consumed the one-time token and issued this key: synthesize local
          // session state so IssuedKeyCard stays visible for the user to save.
          sess = { authMode: "key", authenticated: true, profileId: res.profileId };
        }
        if (!sess.authenticated || sess.profileId !== res.profileId) {
          hasIssued.current = false;
          setIssued(null);
          setPreview(null);
          setSessionChanged(true);
          return;
        }
        // Single reset + single broadcast via applyAuthSession (no self-triggered flash).
        clearProfileClientState(qc, false);
        applyAuthSession(qc, sess, true);
        hasIssued.current = true;
        setSessionChanged(false);
        setIssued(res);
      } finally {
        selfRedeeming.current = false;
      }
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
            <h1 className="text-base font-semibold text-fg">Session changed</h1>
            <p className="text-sm text-muted">
              This browser&apos;s session was signed out or switched in another tab.
            </p>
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

                  {preview.currentProfileId && (
                    <label className="flex items-start gap-2.5 rounded-xl border border-warn/40 bg-warn/8 p-3.5 text-sm text-fg-soft">
                      <input
                        type="checkbox"
                        checked={confirmSwitch}
                        onChange={(e) => setConfirmSwitch(e.target.checked)}
                        className="mt-1 size-4 shrink-0"
                      />
                      <span>
                        <TriangleAlert
                          aria-hidden
                          className="mr-1 inline size-4 align-text-bottom text-warn"
                        />
                        This browser is already signed in to{" "}
                        <code className="font-mono text-xs text-fg">
                          {preview.currentProfileId}
                        </code>
                        . Confirm switching this browser to the claimed profile.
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
                      disabled={redeem.isPending || (!!preview.currentProfileId && !confirmSwitch)}
                      onClick={() => redeem.mutate()}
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
