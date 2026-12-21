import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Check, Copy, KeyRound, Loader2, LogOut, Trash2, TriangleAlert } from "lucide-react";
import { useState } from "react";
import {
  ApiError,
  deleteProfile,
  getActiveProfileHeader,
  getAuthEpoch,
  getAuthSession,
  logoutProfile,
  rotateProfileKey,
} from "../lib/api";
import {
  applyAuthSession,
  authSessionQuery,
  clearProfileClientState,
  setPendingRotatedKey,
  setRotatedKeyLost,
  useAuthSession,
  useRotatedKeyLost,
  useProfileMutation,
} from "../lib/auth";
import { PrivacyLimitsNote } from "./auth-views";
import { Section } from "./settings-section";
import { setWatchingHint } from "../lib/alerts";

/** A transport or body failure: the server may have committed the change. */
function lostResponse(err: unknown): boolean {
  return !(err instanceof ApiError) || err.status === 0;
}

/** Drops profile state in every tab and re-reads the session from the server. */
function resetAfterLostResponse(qc: QueryClient) {
  clearProfileClientState(qc, true);
  void qc.invalidateQueries({ queryKey: authSessionQuery.queryKey });
}

export function AccountSection() {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const { session } = useAuthSession();
  const [copiedId, setCopiedId] = useState(false);
  const [confirmRotate, setConfirmRotate] = useState(false);
  const [confirmDeleteOpen, setConfirmDeleteOpen] = useState(false);
  const [deleteWord, setDeleteWord] = useState("");

  const signOut = useProfileMutation({
    mutationFn: logoutProfile,
    onSuccess: () => {
      clearProfileClientState(qc, true);
      qc.setQueryData(authSessionQuery.queryKey, { authMode: "key", authenticated: false });
      void navigate({ to: "/", replace: true });
    },
    onError: (err) => {
      if (err instanceof ApiError && err.status === 401) {
        clearProfileClientState(qc, true);
        qc.setQueryData(authSessionQuery.queryKey, { authMode: "key", authenticated: false });
        void navigate({ to: "/", replace: true });
        return;
      }
      if (lostResponse(err)) resetAfterLostResponse(qc);
    },
  });

  const rotate = useProfileMutation({
    mutationFn: rotateProfileKey,
    onSuccess: (issued) => {
      setConfirmRotate(false);
      // Store the one-time key above the auth gate so switching tabs to a
      // password manager (which refetches session -> unauthenticated) never
      // unmounts or destroys the key display before the user saves it.
      setPendingRotatedKey(issued);
      clearProfileClientState(qc, true);
      qc.setQueryData(authSessionQuery.queryKey, { authMode: "key", authenticated: false });
    },
    onSuccessAfterEpochChange: async (issued) => {
      // An auth reset happened while rotate-key was in flight (either our own
      // revocation observed by a background refresh, or another tab switching to
      // Profile B). Re-verify the live server session and check authEpoch BEFORE
      // applying any session or revealing the replacement key; retry briefly on
      // mid-flight epoch churn (e.g. a late 401 from our just-revoked session) so
      // we neither adopt a stale session nor silently discard the user's new key.
      for (let attempt = 0; attempt < 3; attempt++) {
        const checkEpoch = getAuthEpoch();
        let sess;
        try {
          sess = await getAuthSession();
        } catch {
          setConfirmRotate(false);
          setRotatedKeyLost(issued.profileId);
          return;
        }
        if (getAuthEpoch() !== checkEpoch) {
          continue;
        }
        if (sess.authenticated && sess.profileId && sess.profileId !== issued.profileId) {
          applyAuthSession(qc, sess, false);
          setRotatedKeyLost(issued.profileId);
          return;
        }
        const active = getActiveProfileHeader();
        if (active && active !== issued.profileId) {
          setRotatedKeyLost(issued.profileId);
          return;
        }
        setConfirmRotate(false);
        setPendingRotatedKey(issued);
        clearProfileClientState(qc, true);
        qc.setQueryData(authSessionQuery.queryKey, { authMode: "key", authenticated: false });
        return;
      }
      // Still unable to confirm after 3 checks: fail closed (never risk leaking
      // the key into another profile) and tell the user recovery is needed.
      setConfirmRotate(false);
      setRotatedKeyLost(issued.profileId);
    },
    onError: (err) => {
      if (!lostResponse(err)) return;
      // The server may have replaced the key and revoked every session without
      // this tab seeing the new key: say so, and make every tab recheck.
      const profileId = getActiveProfileHeader();
      setConfirmRotate(false);
      resetAfterLostResponse(qc);
      setRotatedKeyLost(profileId, true);
    },
  });

  const remove = useProfileMutation({
    mutationFn: deleteProfile,
    onSuccess: () => {
      setWatchingHint(false); // its watches are gone with it
      clearProfileClientState(qc, true);
      qc.setQueryData(authSessionQuery.queryKey, { authMode: "key", authenticated: false });
      void navigate({ to: "/", replace: true });
    },
    onError: (err) => {
      if (lostResponse(err)) resetAfterLostResponse(qc);
    },
  });

  async function copyProfileId() {
    if (!session?.profileId) return;
    try {
      await navigator.clipboard?.writeText(session.profileId);
      setCopiedId(true);
      setTimeout(() => setCopiedId(false), 1600);
    } catch {
      /* Ignore clipboard errors. */
    }
  }

  return (
    <Section
      id="account"
      title="Account"
      description="Your private profile handle, session and permanent account key."
    >
      <div className="py-4">
        <div className="mb-1 text-sm font-medium text-fg">Profile ID</div>
        <div className="flex items-center gap-2">
          <code className="min-w-0 flex-1 truncate rounded-lg border border-line bg-bg px-3 py-2 font-mono text-xs text-fg">
            {session?.profileId ?? ""}
          </code>
          <button
            type="button"
            aria-label="Copy Profile ID"
            onClick={() => void copyProfileId()}
            className="grid size-9 shrink-0 place-items-center rounded-lg border border-line text-muted hover:text-fg pointer-coarse:size-11"
          >
            {copiedId ? (
              <Check aria-hidden className="size-4 text-ok" />
            ) : (
              <Copy aria-hidden className="size-4" />
            )}
          </button>
        </div>
        <p className="mt-1.5 text-[0.78rem] text-muted">
          Non-secret management handle. It cannot log in — give it to the server operator only if
          you lose your account key and need a recovery link.
        </p>
      </div>

      <div className="flex flex-wrap items-start justify-between gap-4 py-4">
        <div className="min-w-0 flex-1">
          <div className="text-sm font-medium text-fg">Sign out</div>
          <p className="mt-0.5 text-[0.82rem] text-muted">
            Revokes this browser&apos;s session and clears cached searches and AI answers here. If
            you installed a private keyed search template, searching from the address bar will sign
            in again until you remove it in browser settings.
          </p>
        </div>
        <button
          type="button"
          disabled={signOut.isPending}
          onClick={() => signOut.mutate()}
          className="inline-flex h-9 shrink-0 items-center gap-1.5 rounded-lg border border-line-strong px-3.5 text-sm font-medium text-fg hover:bg-raised disabled:opacity-50 pointer-coarse:min-h-11"
        >
          {signOut.isPending ? (
            <Loader2 aria-hidden className="size-4 animate-spin" />
          ) : (
            <LogOut aria-hidden className="size-4" />
          )}
          Sign out
        </button>
        {signOut.isError &&
          !(signOut.error instanceof ApiError && signOut.error.status === 401) && (
            <p role="alert" className="w-full text-sm text-danger">
              {signOut.error instanceof ApiError
                ? signOut.error.message
                : "Could not sign out right now. Your session may still be active."}
            </p>
          )}
      </div>

      <div className="py-4">
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div className="min-w-0 flex-1">
            <div className="text-sm font-medium text-fg">Replace account key</div>
            <p className="mt-0.5 text-[0.82rem] text-muted">
              Generates a new permanent key and immediately revokes your old key, all signed-in
              devices and any pending recovery claims. Your encrypted settings stay intact.
            </p>
          </div>
          {!confirmRotate && (
            <button
              type="button"
              onClick={() => setConfirmRotate(true)}
              className="inline-flex h-9 shrink-0 items-center gap-1.5 rounded-lg border border-line-strong px-3.5 text-sm font-medium text-fg hover:bg-raised pointer-coarse:min-h-11"
            >
              <KeyRound aria-hidden className="size-4" />
              Replace key
            </button>
          )}
        </div>
        {confirmRotate && (
          <div className="mt-3 space-y-3 rounded-xl border border-warn/40 bg-warn/8 p-3.5 text-sm">
            <p className="flex items-start gap-2 text-fg-soft">
              <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-warn" />
              <span>
                You will be signed out on every device and shown your new key once. Any private
                keyed browser template using the old key will stop working.
              </span>
            </p>
            {rotate.isError && (
              <p role="alert" className="text-danger">
                {rotate.error instanceof ApiError
                  ? rotate.error.message
                  : "Could not replace account key."}
              </p>
            )}
            <div className="flex flex-wrap gap-2">
              <button
                type="button"
                disabled={rotate.isPending}
                onClick={() => rotate.mutate()}
                className="inline-flex h-9 items-center gap-1.5 rounded-lg bg-action px-3.5 text-sm font-medium text-on-action disabled:opacity-50 pointer-coarse:min-h-11"
              >
                {rotate.isPending && <Loader2 aria-hidden className="size-4 animate-spin" />}
                Confirm key replacement
              </button>
              <button
                type="button"
                onClick={() => {
                  setConfirmRotate(false);
                  rotate.reset();
                }}
                className="h-9 rounded-lg px-3 text-sm font-medium text-muted hover:bg-raised hover:text-fg pointer-coarse:min-h-11"
              >
                Cancel
              </button>
            </div>
          </div>
        )}
      </div>

      <div className="py-4">
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div className="min-w-0 flex-1">
            <div className="text-sm font-medium text-danger">Delete my profile</div>
            <p className="mt-0.5 text-[0.82rem] text-muted">
              Permanently deletes your encrypted preferences, home area, site rules, tags, lenses,
              custom bangs, account verifier and sessions. Existing operator backups are governed by
              their own retention schedule.
            </p>
          </div>
          {!confirmDeleteOpen && (
            <button
              type="button"
              onClick={() => setConfirmDeleteOpen(true)}
              className="inline-flex h-9 shrink-0 items-center gap-1.5 rounded-lg border border-danger/40 px-3.5 text-sm font-medium text-danger hover:bg-danger/10 pointer-coarse:min-h-11"
            >
              <Trash2 aria-hidden className="size-4" />
              Delete profile
            </button>
          )}
        </div>
        {confirmDeleteOpen && (
          <div className="mt-3 space-y-3 rounded-xl border border-danger/40 bg-danger/5 p-3.5 text-sm">
            <p className="text-fg-soft">
              Type <code className="font-mono font-semibold text-fg">DELETE</code> to permanently
              delete your profile. This cannot be undone.
            </p>
            <input
              type="text"
              aria-label="Type DELETE to confirm profile deletion"
              value={deleteWord}
              onChange={(e) => setDeleteWord(e.target.value)}
              placeholder="DELETE"
              className="h-10 w-full max-w-[14rem] rounded-lg border border-line bg-bg px-3 font-mono text-sm text-fg focus-visible:border-danger pointer-coarse:min-h-11"
            />
            {remove.isError && (
              <p role="alert" className="text-danger">
                {remove.error instanceof ApiError
                  ? remove.error.message
                  : "Could not delete profile."}
              </p>
            )}
            <div className="flex flex-wrap gap-2">
              <button
                type="button"
                disabled={deleteWord.trim() !== "DELETE" || remove.isPending}
                onClick={() => remove.mutate()}
                className="inline-flex h-9 items-center gap-1.5 rounded-lg bg-danger px-3.5 text-sm font-medium text-bg disabled:opacity-50 pointer-coarse:min-h-11"
              >
                {remove.isPending && <Loader2 aria-hidden className="size-4 animate-spin" />}
                Delete permanently
              </button>
              <button
                type="button"
                onClick={() => {
                  setConfirmDeleteOpen(false);
                  setDeleteWord("");
                  remove.reset();
                }}
                className="h-9 rounded-lg px-3 text-sm font-medium text-muted hover:bg-raised hover:text-fg pointer-coarse:min-h-11"
              >
                Cancel
              </button>
            </div>
          </div>
        )}
      </div>

      <div className="py-4">
        <PrivacyLimitsNote />
      </div>
    </Section>
  );
}

/**
 * Shown by the Settings route (above the auth gate) when a key rotation
 * succeeded but its new key had to stay hidden.
 */
export function RotatedKeyLostNotice() {
  const lost = useRotatedKeyLost();
  if (!lost) return null;
  return (
    <div className="safe-area-x pt-4">
      <div
        role="alert"
        className="mx-auto flex max-w-[44rem] items-start gap-3 rounded-xl border border-danger/40 bg-danger/5 p-3.5 text-sm text-danger"
      >
        <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0" />
        {lost.uncertain ? (
          <p className="min-w-0 flex-1">
            The connection dropped while replacing the account key for{" "}
            <code className="font-mono text-xs">{lost.profileId}</code>, so the new key was not
            shown. If your old key still signs in, nothing changed. Otherwise ask the server
            operator for a recovery link for that Profile ID.
          </p>
        ) : (
          <p className="min-w-0 flex-1">
            The account key for <code className="font-mono text-xs">{lost.profileId}</code> was
            replaced, but this tab switched profiles or could not confirm the session, so the new
            key was not shown. Ask the server operator for a recovery link for that Profile ID.
          </p>
        )}
        <button
          type="button"
          onClick={() => setRotatedKeyLost(null)}
          className="shrink-0 rounded-lg px-2 py-1 text-xs font-medium text-muted hover:bg-raised hover:text-fg pointer-coarse:min-h-11"
        >
          Dismiss
        </button>
      </div>
    </div>
  );
}
