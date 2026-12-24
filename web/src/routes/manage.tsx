import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Eye, EyeOff, KeyRound, Loader2, LogOut, Shield } from "lucide-react";
import { useEffect, useState, type FormEvent } from "react";
import { AIAdminSection } from "../components/ai-section";
import { Logo } from "../components/chrome";
import { JapaneseSection } from "../components/japanese-section";
import { ProvidersSection } from "../components/providers-section";
import { TabsSection } from "../components/tabs-section";
import { TranslateSection } from "../components/translate-section";
import {
  ApiError,
  getManageSession,
  loginManage,
  logoutManage,
  manageCreateProvider,
  manageDeleteProvider,
  manageDiscoverAIModels,
  manageGetAIConfig,
  manageGetJapanese,
  manageGetTabs,
  manageGetTranslate,
  manageListProviders,
  managePutAIConfig,
  managePutJapanese,
  managePutTabs,
  managePutTranslate,
  manageReorderProviders,
  manageTestProvider,
  manageTestTranslate,
  manageUpdateProvider,
  onManagementInvalidated,
} from "../lib/api";

const MANAGE_SESSION_KEY = ["manage", "session"] as const;

const manageProvidersApi = {
  queryKey: ["manage", "providers"] as const,
  list: manageListProviders,
  create: manageCreateProvider,
  update: manageUpdateProvider,
  remove: manageDeleteProvider,
  reorder: manageReorderProviders,
  test: manageTestProvider,
};

const manageTabsApi = {
  queryKey: ["manage", "tabs"] as const,
  get: manageGetTabs,
  put: managePutTabs,
};

const manageJapaneseApi = {
  queryKey: ["manage", "japanese"] as const,
  get: manageGetJapanese,
  put: managePutJapanese,
};

const manageTranslateApi = {
  queryKey: ["manage", "translate"] as const,
  get: manageGetTranslate,
  put: managePutTranslate,
  test: manageTestTranslate,
};

const manageAIApi = {
  queryKey: ["manage", "ai", "config"] as const,
  get: manageGetAIConfig,
  put: managePutAIConfig,
  discover: manageDiscoverAIModels,
};

/**
 * Separate installation management UI (`/manage`).
 *
 * Strictly isolated from personal search profiles: uses only `/manage/api/*`,
 * never loads profile preferences, search state, or user lists.
 */
export function ManagePage() {
  const qc = useQueryClient();
  const [key, setKey] = useState("");
  const [showKey, setShowKey] = useState(false);
  const [sessionExpired, setSessionExpired] = useState(false);

  useEffect(() => {
    document.title = "Installation management – ze-search";
  }, []);

  useEffect(() => {
    return onManagementInvalidated(() => {
      setSessionExpired(true);
      qc.removeQueries({
        predicate: (q) => q.queryKey[0] === "manage" && q.queryKey[1] !== "session",
      });
      qc.setQueryData(MANAGE_SESSION_KEY, { authMode: "key", authenticated: false });
    });
  }, [qc]);

  const sessQ = useQuery({
    queryKey: MANAGE_SESSION_KEY,
    queryFn: getManageSession,
    staleTime: 10_000,
    retry: false,
  });

  const login = useMutation({
    mutationFn: (k: string) => loginManage(k),
    onSuccess: (next) => {
      setKey("");
      setSessionExpired(false);
      qc.setQueryData(MANAGE_SESSION_KEY, next);
    },
  });

  const logout = useMutation({
    mutationFn: logoutManage,
    onSuccess: () => {
      setSessionExpired(false);
      qc.removeQueries({ predicate: (q) => q.queryKey[0] === "manage" });
      qc.setQueryData(MANAGE_SESSION_KEY, { authMode: "key", authenticated: false });
    },
    onError: (err) => {
      if (err instanceof ApiError && err.status === 401) {
        setSessionExpired(false);
        qc.removeQueries({ predicate: (q) => q.queryKey[0] === "manage" });
        qc.setQueryData(MANAGE_SESSION_KEY, { authMode: "key", authenticated: false });
      }
    },
  });

  function onLogin(e: FormEvent) {
    e.preventDefault();
    if (!key.trim()) return;
    login.mutate(key.trim());
  }

  if (sessQ.isPending) {
    return (
      <div className="safe-area-x flex min-h-dvh items-center justify-center">
        <span className="inline-flex items-center gap-2 text-sm text-muted">
          <Loader2 aria-hidden className="size-4 animate-spin" /> Loading…
        </span>
      </div>
    );
  }

  if (sessQ.data?.authMode === "none") {
    return (
      <div className="safe-area-x flex min-h-dvh flex-col items-center justify-center py-12">
        <div className="w-full max-w-[26rem] space-y-5 rounded-2xl border border-line bg-surface p-6 text-center">
          <div className="flex justify-center">
            <Logo size="sm" wordmark="always" />
          </div>
          <h1 className="text-base font-semibold text-fg">Single-owner mode active</h1>
          <p className="text-sm text-muted">
            While running with <code className="font-mono text-xs">ZE_AUTH=none</code>, providers
            and AI configuration live in Settings.
          </p>
          <Link
            to="/settings"
            className="inline-flex h-10 items-center justify-center rounded-xl bg-fg px-4 text-sm font-medium text-bg pointer-coarse:min-h-11"
          >
            Open Settings
          </Link>
        </div>
      </div>
    );
  }

  if (!sessQ.data?.authenticated) {
    return (
      <div className="safe-area-x flex min-h-dvh flex-col items-center justify-center py-12">
        <div className="w-full max-w-[28rem] space-y-6">
          <div className="flex flex-col items-center text-center">
            <Logo size="lg" wordmark="always" />
            <h1 className="mt-6 text-lg font-semibold tracking-tight text-fg">
              Installation management
            </h1>
            <p className="mt-1.5 text-sm leading-relaxed text-muted">
              Configure shared search providers and the shared AI service. Separate from personal
              search profiles; sessions expire after 15 minutes.
            </p>
          </div>

          {sessionExpired && (
            <p
              role="status"
              className="rounded-xl border border-warn/40 bg-warn/8 px-4 py-2.5 text-center text-sm text-fg-soft"
            >
              Your 15-minute management session expired. Sign in again to continue.
            </p>
          )}

          <div className="rounded-2xl border border-line bg-surface p-5">
            <form method="post" onSubmit={onLogin} className="space-y-4">
              <div>
                <label htmlFor="ze-manage-key" className="mb-1.5 block text-sm text-fg-soft">
                  Installation management key
                </label>
                <div className="flex gap-2">
                  <input
                    id="ze-manage-key"
                    aria-invalid={login.isError}
                    aria-describedby={login.isError ? "ze-manage-error" : "ze-manage-help"}
                    type={showKey ? "text" : "password"}
                    autoComplete="off"
                    autoCapitalize="off"
                    autoCorrect="off"
                    spellCheck={false}
                    required
                    placeholder="43-character management key"
                    value={key}
                    onChange={(e) => {
                      setKey(e.target.value);
                      login.reset();
                    }}
                    className="h-10 min-w-0 flex-1 rounded-xl border border-line bg-bg px-3 font-mono text-base text-fg aria-invalid:border-danger placeholder:text-muted focus-visible:border-link sm:text-sm pointer-coarse:min-h-11"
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
                <p id="ze-manage-help" className="mt-1.5 text-[0.82rem] text-muted">
                  Pick up once from the container terminal with{" "}
                  <code className="font-mono">ze-search management take-key</code> (or replace with{" "}
                  <code className="font-mono">management rotate-key</code>).
                </p>
              </div>
              {login.isError && (
                <p id="ze-manage-error" role="alert" className="text-sm text-danger">
                  {login.error instanceof ApiError
                    ? login.error.message
                    : "Could not sign in to installation management."}
                </p>
              )}
              <button
                type="submit"
                disabled={login.isPending || !key.trim()}
                className="inline-flex h-10 w-full items-center justify-center gap-2 rounded-xl bg-fg px-4 text-sm font-medium text-bg disabled:opacity-50 pointer-coarse:min-h-11"
              >
                {login.isPending ? (
                  <Loader2 aria-hidden className="size-4 animate-spin" />
                ) : (
                  <KeyRound aria-hidden className="size-4" />
                )}
                Sign in to management
              </button>
            </form>
          </div>
        </div>
      </div>
    );
  }

  const expiresText = sessQ.data.expiresAt
    ? new Date(sessQ.data.expiresAt).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })
    : null;

  return (
    <div className="mx-auto max-w-[46rem] px-4 pt-6 pb-24 sm:px-6">
      <header className="mb-8 flex flex-wrap items-center justify-between gap-4 border-b border-line pb-4">
        <div className="flex items-center gap-3">
          <Shield aria-hidden className="size-5 text-accent" />
          <div>
            <h1 className="text-xl font-semibold tracking-tight text-fg">
              Installation management
            </h1>
            <p className="text-xs text-muted">
              Shared providers and AI service only
              {expiresText ? ` · Session expires at ${expiresText} (fixed 15m)` : ""}
            </p>
          </div>
        </div>
        <button
          type="button"
          disabled={logout.isPending}
          onClick={() => logout.mutate()}
          className="inline-flex h-9 items-center gap-1.5 rounded-lg border border-line-strong px-3 text-sm font-medium text-fg hover:bg-raised disabled:opacity-50 pointer-coarse:min-h-11"
        >
          <LogOut aria-hidden className="size-4" />
          Sign out
        </button>
        {logout.isError && !(logout.error instanceof ApiError && logout.error.status === 401) && (
          <p role="alert" className="w-full text-sm text-danger">
            {logout.error instanceof ApiError
              ? logout.error.message
              : "Could not sign out right now. Your management session may still be active."}
          </p>
        )}
      </header>

      <div className="space-y-10">
        <ProvidersSection api={manageProvidersApi} />
        <TabsSection
          api={manageTabsApi}
          description="Turned-off tabs are hidden for every profile. Each device can still hide more."
        />
        <JapaneseSection api={manageJapaneseApi} />
        <TranslateSection api={manageTranslateApi} />
        <AIAdminSection
          api={manageAIApi}
          description="Shared OpenAI-compatible AI endpoint available to profiles that choose to use AI answers. Translations get Polite, Casual and Explain buttons, which send the phrase, its translation and the two languages to it. Never exposes profile searches or personal settings."
        />
        <p className="text-xs leading-relaxed text-muted">
          Management sessions cannot search, list profiles, view encrypted profile settings, issue
          invitations or recover accounts. Use the container CLI (
          <code className="font-mono">accounts invite</code>,{" "}
          <code className="font-mono">accounts list</code>,{" "}
          <code className="font-mono">accounts recover</code>,{" "}
          <code className="font-mono">management rotate-key</code>) for operator tasks.
        </p>
      </div>
    </div>
  );
}
