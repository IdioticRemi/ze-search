import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import {
  Check,
  Copy,
  Eye,
  EyeOff,
  KeyRound,
  Loader2,
  RotateCw,
  ShieldCheck,
  TriangleAlert,
} from "lucide-react";
import { useRef, useState, type FormEvent, type ReactNode } from "react";
import type { IssuedKeyResponse } from "../gen/api";
import { ApiError, loginWithKey } from "../lib/api";
import {
  applyAuthSession,
  authSessionQuery,
  clearProfileClientState,
  dismissHistoryPurgeFailures,
  parsePastedClaimInput,
  resumeTarget,
  safeReturnPath,
  setPendingClaimHandoff,
  useAuthSession,
  useHistoryPurgeFailed,
} from "../lib/auth";
import { Logo } from "./chrome";

const inputCls =
  "h-10 pointer-coarse:min-h-11 w-full rounded-xl border border-line bg-bg px-3 aria-invalid:border-danger text-base sm:text-sm text-fg placeholder:text-muted focus-visible:border-link";

const DEFAULT_SESSION_ERROR = "Can't reach ze-search. Check your connection and try again.";

export function SessionErrorScreen({
  error,
  retrying,
  onRetry,
}: {
  error: unknown;
  retrying: boolean;
  onRetry: () => void;
}) {
  // TanStack Query clears `error` to null while refetch() is in flight; keep
  // the last message steady until the retry finishes so the copy does not jump.
  const currentMessage =
    error == null
      ? null
      : error instanceof ApiError && error.message
        ? error.message
        : DEFAULT_SESSION_ERROR;
  const [lastMessage, setLastMessage] = useState(() => currentMessage ?? DEFAULT_SESSION_ERROR);
  if (currentMessage !== null && currentMessage !== lastMessage) {
    setLastMessage(currentMessage);
  }
  const message = currentMessage ?? lastMessage;
  return (
    <main className="safe-area-x flex min-h-dvh flex-col items-center justify-center py-12">
      <div className="w-full max-w-[26rem] space-y-6">
        <div className="flex justify-center">
          <Logo size="lg" wordmark="always" />
        </div>
        <div className="space-y-4 rounded-2xl border border-line bg-surface p-5 sm:p-6">
          <div role="alert">
            <h1 className="text-base font-semibold text-fg">Couldn't connect to ze-search</h1>
            <p className="mt-1 text-sm leading-relaxed text-muted">{message}</p>
          </div>
          <button
            type="button"
            onClick={onRetry}
            disabled={retrying}
            className="inline-flex h-10 items-center gap-2 rounded-xl bg-fg px-4 text-sm font-medium text-bg disabled:opacity-50 pointer-coarse:min-h-11"
          >
            <RotateCw aria-hidden className={`size-4 ${retrying ? "animate-spin" : ""}`} />
            {retrying ? "Checking…" : "Try again"}
          </button>
        </div>
      </div>
    </main>
  );
}

export function SignInGate({
  returnTo,
  expectedProfile,
}: {
  returnTo?: string;
  /** Profile that owns the page being resumed (e.g. a stamped /search entry). */
  expectedProfile?: string;
}) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const safeReturn = safeReturnPath(returnTo);
  const [mode, setMode] = useState<"signin" | "invite">("signin");
  const signInTabRef = useRef<HTMLButtonElement>(null);
  const inviteTabRef = useRef<HTMLButtonElement>(null);
  const [key, setKey] = useState("");
  const [showKey, setShowKey] = useState(false);
  function selectMode(next: "signin" | "invite") {
    if (next !== mode) setShowKey(false);
    setMode(next);
  }
  const [inviteText, setInviteText] = useState("");
  const [inviteError, setInviteError] = useState("");

  const signIn = useMutation({
    mutationFn: (k: string) => loginWithKey(k),
    onSuccess: (sess) => {
      setKey("");
      applyAuthSession(qc, sess, true);
      const target = resumeTarget(safeReturn, sess.profileId, expectedProfile);
      if (target) {
        // Use a full navigation so server-side custom bangs resolve for this profile.
        window.location.replace(target);
        return;
      }
      void navigate({ to: "/", replace: true });
    },
    onError: (err) => {
      if (!(err instanceof ApiError) || err.status === 0) {
        // A lost response can follow a Set-Cookie that already signed in.
        clearProfileClientState(qc, true);
        void qc.invalidateQueries({ queryKey: authSessionQuery.queryKey });
      }
    },
  });

  function onSignIn(e: FormEvent) {
    e.preventDefault();
    if (!key.trim()) return;
    signIn.mutate(key.trim());
  }

  function onInvite(e: FormEvent) {
    e.preventDefault();
    setInviteError("");
    const parsed = parsePastedClaimInput(inviteText);
    if (!parsed) {
      setInviteError("Paste the full invitation, claim or recovery link, or its token.");
      return;
    }
    setPendingClaimHandoff(parsed);
    const to =
      parsed.kind === "owner_claim"
        ? "/claim"
        : parsed.kind === "recovery"
          ? "/recover"
          : "/invite";
    void navigate({ to });
  }

  return (
    <div className="safe-area-x flex min-h-dvh flex-col items-center justify-center py-12">
      <div className="w-full max-w-[28rem] space-y-6">
        <div className="flex flex-col items-center text-center">
          <Logo size="lg" wordmark="always" />
          <h1 className="mt-6 text-lg font-semibold tracking-tight text-fg">
            Private search profiles
          </h1>
          <p className="mt-1.5 text-sm leading-relaxed text-muted">
            One account key carries your search settings, rules, lenses and custom bangs across
            devices — with no email, username, password or query history.
          </p>
        </div>

        {safeReturn && (
          <p className="rounded-xl border border-line bg-surface px-4 py-2.5 text-center text-sm text-fg-soft">
            Sign in to continue to your search.
          </p>
        )}

        <div className="rounded-2xl border border-line bg-surface p-5">
          <div
            role="tablist"
            aria-label="Sign in options"
            onKeyDown={(e) => {
              if (e.key === "ArrowRight" || e.key === "ArrowLeft") {
                e.preventDefault();
                const next = mode === "signin" ? "invite" : "signin";
                selectMode(next);
                (next === "signin" ? signInTabRef : inviteTabRef).current?.focus();
              }
            }}
            className="mb-5 grid grid-cols-2 rounded-xl border border-line bg-raised p-0.5"
          >
            <button
              id="ze-tab-signin"
              ref={signInTabRef}
              type="button"
              role="tab"
              aria-selected={mode === "signin"}
              aria-controls="ze-panel-signin"
              tabIndex={mode === "signin" ? 0 : -1}
              onClick={() => selectMode("signin")}
              className={`min-h-10 rounded-[0.6rem] px-3 text-sm font-medium pointer-coarse:min-h-11 ${
                mode === "signin" ? "bg-surface text-fg shadow-sm" : "text-muted hover:text-fg"
              }`}
            >
              Sign in with a key
            </button>
            <button
              id="ze-tab-invite"
              ref={inviteTabRef}
              type="button"
              role="tab"
              aria-selected={mode === "invite"}
              aria-controls="ze-panel-invite"
              tabIndex={mode === "invite" ? 0 : -1}
              onClick={() => selectMode("invite")}
              className={`min-h-10 rounded-[0.6rem] px-3 text-sm font-medium pointer-coarse:min-h-11 ${
                mode === "invite" ? "bg-surface text-fg shadow-sm" : "text-muted hover:text-fg"
              }`}
            >
              Accept an invitation
            </button>
          </div>

          {mode === "signin" ? (
            <div id="ze-panel-signin" role="tabpanel" aria-labelledby="ze-tab-signin">
              <form method="post" onSubmit={onSignIn} className="space-y-4">
                <div>
                  <label htmlFor="ze-account-key" className="mb-1.5 block text-sm text-fg-soft">
                    Account key
                  </label>
                  <div className="flex gap-2">
                    <input
                      id="ze-account-key"
                      aria-invalid={signIn.isError}
                      aria-describedby={signIn.isError ? "ze-signin-error" : undefined}
                      type={showKey ? "text" : "password"}
                      autoComplete="off"
                      autoCapitalize="off"
                      autoCorrect="off"
                      spellCheck={false}
                      required
                      placeholder="43-character account key"
                      value={key}
                      onChange={(e) => {
                        setKey(e.target.value);
                        signIn.reset();
                      }}
                      className={`${inputCls} min-w-0 flex-1 font-mono`}
                    />
                    <button
                      type="button"
                      aria-label={showKey ? "Hide key" : "Show key"}
                      onClick={() => setShowKey((s) => !s)}
                      className="grid size-10 shrink-0 place-items-center rounded-xl border border-line text-muted hover:text-fg pointer-coarse:size-11"
                    >
                      {showKey ? (
                        <EyeOff aria-hidden className="size-4" />
                      ) : (
                        <Eye aria-hidden className="size-4" />
                      )}
                    </button>
                  </div>
                </div>
                {signIn.isError && (
                  <p id="ze-signin-error" role="alert" className="text-sm text-danger">
                    {signIn.error instanceof ApiError
                      ? signIn.error.message
                      : "Couldn't sign in right now."}
                  </p>
                )}
                <button
                  type="submit"
                  disabled={signIn.isPending || !key.trim()}
                  className="inline-flex h-10 w-full items-center justify-center gap-2 rounded-xl bg-fg px-4 text-sm font-medium text-bg disabled:opacity-50 pointer-coarse:min-h-11"
                >
                  {signIn.isPending ? (
                    <Loader2 aria-hidden className="size-4 animate-spin" />
                  ) : (
                    <KeyRound aria-hidden className="size-4" />
                  )}
                  Sign in
                </button>
              </form>
            </div>
          ) : (
            <div id="ze-panel-invite" role="tabpanel" aria-labelledby="ze-tab-invite">
              <form method="post" onSubmit={onInvite} className="space-y-4">
                <div>
                  <label htmlFor="ze-invite-input" className="mb-1.5 block text-sm text-fg-soft">
                    Invitation, claim or recovery link
                  </label>
                  <input
                    id="ze-invite-input"
                    aria-invalid={!!inviteError}
                    aria-describedby={inviteError ? "ze-invite-error" : "ze-invite-hint"}
                    type="password"
                    autoComplete="off"
                    autoCapitalize="off"
                    autoCorrect="off"
                    spellCheck={false}
                    required
                    placeholder="Paste link or one-time token"
                    value={inviteText}
                    onChange={(e) => {
                      setInviteText(e.target.value);
                      setInviteError("");
                    }}
                    className={`${inputCls} font-mono`}
                  />
                  <p id="ze-invite-hint" className="mt-1.5 text-[0.82rem] text-muted">
                    Invitations are issued by the installation operator and can only be used once.
                  </p>
                </div>
                {inviteError && (
                  <p id="ze-invite-error" role="alert" className="text-sm text-danger">
                    {inviteError}
                  </p>
                )}
                <button
                  type="submit"
                  disabled={!inviteText.trim()}
                  className="inline-flex h-10 w-full items-center justify-center gap-2 rounded-xl bg-fg px-4 text-sm font-medium text-bg disabled:opacity-50 pointer-coarse:min-h-11"
                >
                  Continue
                </button>
              </form>
            </div>
          )}
        </div>

        <PrivacyLimitsNote />
      </div>
    </div>
  );
}

export function PrivacyLimitsNote() {
  return (
    <p className="text-center text-[0.78rem] leading-relaxed text-muted">
      Personal settings are encrypted at rest in the database. While running, this server processes
      your searches and decrypts your settings; configured search and AI providers see what is sent
      to them. Browser sync, extensions, compromised devices and copies of private setup links are
      outside the server&apos;s control.
    </p>
  );
}

export function IssuedKeyCard({
  issued,
  title,
  subtitle,
  signedOutAfterRotation = false,
  onContinueSignIn,
  actions,
  titleAs: Title = "h1",
  privacyNote = true,
}: {
  issued: IssuedKeyResponse;
  title: string;
  subtitle: string;
  signedOutAfterRotation?: boolean;
  onContinueSignIn?: () => void;
  /** Replaces the default buttons (first-run setup supplies its own). */
  actions?: ReactNode;
  titleAs?: "h1" | "h2";
  privacyNote?: boolean;
}) {
  const keyInputRef = useRef<HTMLInputElement>(null);
  const [copiedKey, setCopiedKey] = useState(false);
  const [copiedId, setCopiedId] = useState(false);
  const [manualCopy, setManualCopy] = useState(false);

  async function copyValue(val: string, kind: "key" | "id") {
    try {
      if (!navigator.clipboard) throw new Error("unavailable");
      await navigator.clipboard.writeText(val);
      if (kind === "key") {
        setCopiedKey(true);
        setManualCopy(false);
        setTimeout(() => setCopiedKey(false), 1800);
      } else {
        setCopiedId(true);
        setTimeout(() => setCopiedId(false), 1800);
      }
    } catch {
      if (kind === "key") {
        keyInputRef.current?.focus();
        keyInputRef.current?.select();
        setManualCopy(true);
      }
    }
  }

  return (
    <div className="space-y-5 rounded-2xl border border-line bg-surface p-5 sm:p-6">
      <div className="flex items-start gap-3">
        <ShieldCheck aria-hidden className="mt-0.5 size-5 shrink-0 text-ok" />
        <div>
          <Title className="text-lg font-semibold text-fg">{title}</Title>
          <p className="mt-1 text-sm text-muted">{subtitle}</p>
        </div>
      </div>

      <div className="rounded-xl border border-warn/40 bg-warn/8 p-3.5 text-sm text-fg-soft">
        <div className="flex items-start gap-2">
          <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-warn" />
          <p>
            <strong>Save your account key now.</strong> It is shown only once and cannot be
            retrieved later. There is no email or password reset — if you lose it, only the server
            operator can issue a recovery link using your Profile ID.
          </p>
        </div>
      </div>

      <div>
        <label htmlFor="ze-issued-key" className="mb-1.5 block text-sm font-medium text-fg">
          Permanent account key
        </label>
        <div className="flex gap-2">
          <input
            id="ze-issued-key"
            ref={keyInputRef}
            readOnly
            value={issued.accountKey}
            onFocus={(e) => e.currentTarget.select()}
            className="min-w-0 flex-1 rounded-xl border border-line-strong bg-bg px-3 py-2.5 font-mono text-xs sm:text-[0.8rem] text-fg"
          />
          <button
            type="button"
            onClick={() => void copyValue(issued.accountKey, "key")}
            className="inline-flex h-10 shrink-0 items-center gap-1.5 rounded-xl bg-fg px-3.5 text-sm font-medium text-bg pointer-coarse:min-h-11"
          >
            {copiedKey ? (
              <>
                <Check aria-hidden className="size-4" /> Copied
              </>
            ) : (
              <>
                <Copy aria-hidden className="size-4" /> Copy
              </>
            )}
          </button>
        </div>
        {manualCopy && (
          <p role="status" className="mt-1 text-[0.78rem] text-muted">
            Press Ctrl+C (or ⌘C) to copy your selected key.
          </p>
        )}
      </div>

      <div>
        <div className="mb-1 text-sm text-fg-soft">Profile ID (non-secret recovery handle)</div>
        <div className="flex items-center gap-2">
          <code className="min-w-0 flex-1 truncate rounded-lg border border-line bg-bg px-3 py-2 font-mono text-xs text-fg-soft">
            {issued.profileId}
          </code>
          <button
            type="button"
            aria-label="Copy profile ID"
            onClick={() => void copyValue(issued.profileId, "id")}
            className="grid size-9 shrink-0 place-items-center rounded-lg border border-line text-muted hover:text-fg pointer-coarse:size-11"
          >
            {copiedId ? (
              <Check aria-hidden className="size-4 text-ok" />
            ) : (
              <Copy aria-hidden className="size-4" />
            )}
          </button>
        </div>
        <p className="mt-1 text-[0.78rem] text-muted">
          This handle cannot sign in. Keep it with your key so the operator can identify your
          profile if recovery is ever needed.
        </p>
      </div>

      {actions === null ? null : (
        <div className="flex flex-wrap gap-2.5 pt-2">
          {actions !== undefined ? (
            actions
          ) : signedOutAfterRotation ? (
            <button
              type="button"
              onClick={onContinueSignIn}
              className="inline-flex h-10 items-center justify-center rounded-xl bg-fg px-4 text-sm font-medium text-bg pointer-coarse:min-h-11"
            >
              Sign in with new key
            </button>
          ) : (
            <>
              <Link
                to="/"
                className="inline-flex h-10 items-center justify-center rounded-xl bg-fg px-4 text-sm font-medium text-bg pointer-coarse:min-h-11"
              >
                Start searching
              </Link>
              <Link
                to="/settings"
                hash="browser"
                className="inline-flex h-10 items-center justify-center rounded-xl border border-line-strong px-4 text-sm font-medium text-fg hover:bg-raised pointer-coarse:min-h-11"
              >
                Set up browser search
              </Link>
            </>
          )}
        </div>
      )}

      {privacyNote && <PrivacyLimitsNote />}
    </div>
  );
}

export function HistoryPurgeFailedNotice() {
  const historyPurgeFailed = useHistoryPurgeFailed();
  if (!historyPurgeFailed) return null;
  return (
    <div className="safe-area-x pt-3">
      <div
        role="alert"
        className="mx-auto flex max-w-[44rem] items-start gap-2.5 rounded-xl border border-danger/40 bg-danger/5 px-4 py-3 text-sm text-danger"
      >
        <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0" />
        <p className="min-w-0 flex-1">
          Could not remove saved local search history from this browser. Clear site storage in your
          browser settings on shared devices.
        </p>
        <button
          type="button"
          onClick={dismissHistoryPurgeFailures}
          className="shrink-0 rounded px-1.5 py-0.5 text-xs font-medium text-muted hover:bg-raised hover:text-fg pointer-coarse:min-h-11"
        >
          Dismiss
        </button>
      </div>
    </div>
  );
}

export function RotatedKeyScreen({
  issued,
  onContinueSignIn,
}: {
  issued: IssuedKeyResponse;
  onContinueSignIn: () => void;
}) {
  // Keep an active authSessionQuery observer mounted while RootLayout renders
  // this screen instead of <Outlet />, so cross-tab sign-ins to another profile
  // still refetch /api/auth/session and clear pendingRotatedKey immediately.
  useAuthSession();
  return (
    <div className="safe-area-x flex min-h-dvh flex-col items-center justify-center py-12">
      <div className="w-full max-w-[33rem] space-y-6">
        <div className="flex justify-center">
          <Logo size="lg" wordmark="always" />
        </div>
        <IssuedKeyCard
          issued={issued}
          title="Account key replaced"
          subtitle="All previous sessions, pending claims and private keyed browser templates using your old key have been revoked."
          signedOutAfterRotation
          onContinueSignIn={onContinueSignIn}
        />
      </div>
    </div>
  );
}
