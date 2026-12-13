import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeft,
  Check,
  ChevronRight,
  Copy,
  Loader2,
  RotateCw,
  ShieldCheck,
  TriangleAlert,
} from "lucide-react";
import { useEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { AIAdminSection } from "../components/ai-section";
import { IssuedKeyCard } from "../components/auth-views";
import { Logo } from "../components/chrome";
import { ProvidersSection } from "../components/providers-section";
import { TabsSection } from "../components/tabs-section";
import type { IssuedKeyResponse, SetupState, SetupStep } from "../gen/api";
import {
  ApiError,
  chooseSetupAuthMode,
  completeSetup,
  getSetupState,
  issueSetupProfileKey,
  putSetupProgress,
  setupCreateProvider,
  setupDeleteProvider,
  setupDiscoverAIModels,
  setupGetAIConfig,
  setupGetTabs,
  setupListProviders,
  setupPutAIConfig,
  setupPutTabs,
  setupReorderProviders,
  setupTestProvider,
  setupUpdateProvider,
} from "../lib/api";
import { loadSetupState, takeLinkFragment } from "../lib/setup-link";
import { VERTICALS } from "../lib/verticals";
import { BrowserSection } from "./settings";

const STATE_KEY = ["setup", "state"] as const;
// Errors no retry can fix: the page switches to the matching explanation.
const ENDED_CODES = new Set([
  "setup_unauthenticated",
  "setup_complete",
  "setup_link_expired",
  "setup_link_invalid",
]);
const sessionEnded = (e: unknown) => e instanceof ApiError && ENDED_CODES.has(e.code);

/** Any setup call (shared sections included) that finds the session gone
 *  reloads the state, so the page explains why instead of offering retries. */
function useReloadStateWhenEnded() {
  const qc = useQueryClient();
  // Syncs with TanStack's caches, the external system here.
  useEffect(() => {
    const check = (e: unknown) => {
      if (sessionEnded(e)) void qc.invalidateQueries({ queryKey: STATE_KEY });
    };
    const offMutations = qc.getMutationCache().subscribe((ev) => {
      if (ev.type === "updated" && ev.action.type === "error") check(ev.action.error);
    });
    const offQueries = qc.getQueryCache().subscribe((ev) => {
      const isState =
        ev.query.queryKey[0] === STATE_KEY[0] && ev.query.queryKey[1] === STATE_KEY[1];
      if (ev.type === "updated" && ev.action.type === "error" && !isState) check(ev.action.error);
    });
    return () => {
      offMutations();
      offQueries();
    };
  }, [qc]);
}
const RESTART_PATIENCE_MS = 30_000;

const providersApi = {
  queryKey: ["setup", "providers"] as const,
  list: setupListProviders,
  create: setupCreateProvider,
  update: setupUpdateProvider,
  remove: setupDeleteProvider,
  reorder: setupReorderProviders,
  test: setupTestProvider,
};
const tabsApi = { queryKey: ["setup", "tabs"] as const, get: setupGetTabs, put: setupPutTabs };
const aiApi = {
  queryKey: ["setup", "ai"] as const,
  get: setupGetAIConfig,
  put: setupPutAIConfig,
  discover: setupDiscoverAIModels,
};

type StepId = SetupStep;
type HeadingRef = RefObject<HTMLHeadingElement | null>;

const STEP_LABEL: Record<StepId, string> = {
  auth: "Access",
  profile: "Profile",
  providers: "Providers",
  tabs: "Tabs",
  ai: "AI",
  done: "Done",
};

export function SetupPage() {
  takeLinkFragment();
  useEffect(() => {
    document.title = "Set up ze-search";
  }, []);
  useReloadStateWhenEnded();
  const [restartingSince, setRestartingSince] = useState<number | null>(null);
  const stateQ = useQuery({
    queryKey: STATE_KEY,
    queryFn: loadSetupState,
    retry: false,
    // While the server restarts with the chosen mode, poll until it answers in it.
    refetchInterval: (q) =>
      restartingSince !== null && !q.state.data?.authMode && !sessionEnded(q.state.error)
        ? 1000
        : false,
  });
  const { refetch } = stateQ;
  // A new link pasted into this tab only changes the fragment (no reload).
  useEffect(() => {
    const onHash = () => {
      if (takeLinkFragment()) void refetch();
    };
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, [refetch]);
  const state = stateQ.data;
  const err = stateQ.error;
  const ended = sessionEnded(err);
  const restarting = !ended && restartingSince !== null && (!state || state.authMode === "");

  if (restarting) {
    return <RestartingScreen since={restartingSince} onRetry={() => void stateQ.refetch()} />;
  }
  if (!state || ended) {
    if (stateQ.isPending) {
      return (
        <Centered>
          <span className="inline-flex items-center gap-2 text-sm text-muted">
            <Loader2 aria-hidden className="size-4 animate-spin" /> Loading…
          </span>
        </Centered>
      );
    }
    return (
      <SetupErrorScreen
        error={err}
        retrying={stateQ.isFetching}
        onRetry={() => void stateQ.refetch()}
      />
    );
  }
  return <Wizard state={state} onRestart={() => setRestartingSince(Date.now())} />;
}

function Centered({ children }: { children: ReactNode }) {
  return (
    <div className="safe-area-x flex min-h-dvh flex-col items-center justify-center py-12">
      {children}
    </div>
  );
}

function NoticeCard({
  title,
  children,
  action,
}: {
  title: string;
  children: ReactNode;
  action?: ReactNode;
}) {
  return (
    <Centered>
      <div className="w-full max-w-[28rem] space-y-5 rounded-2xl border border-line bg-surface p-6">
        <Logo size="sm" wordmark="always" link={false} />
        <div>
          <h1 className="text-lg font-semibold tracking-tight text-fg">{title}</h1>
          <div className="mt-1.5 space-y-2 text-sm leading-relaxed text-muted">{children}</div>
        </div>
        {action}
      </div>
    </Centered>
  );
}

const cliHint = (
  <p>
    Lost it? On the server, run{" "}
    <code className="rounded bg-raised px-1.5 py-0.5 font-mono text-[0.82rem] whitespace-nowrap text-fg-soft">
      ze-search setup link
    </code>{" "}
    for a new one.
  </p>
);

function SetupErrorScreen({
  error,
  retrying,
  onRetry,
}: {
  error: unknown;
  retrying: boolean;
  onRetry: () => void;
}) {
  const code = error instanceof ApiError ? error.code : "";
  if (code === "setup_complete") {
    return (
      <NoticeCard
        title="ze-search is set up"
        action={
          <a href="/" className={primaryBtn}>
            Go to ze-search
          </a>
        }
      >
        <p>Setup is finished. Change settings in Settings or Installation management.</p>
      </NoticeCard>
    );
  }
  if (code === "setup_link_expired" || code === "setup_link_invalid") {
    return (
      <NoticeCard
        title={
          code === "setup_link_expired"
            ? "This setup link expired"
            : "This setup link was already used"
        }
      >
        <p>
          Each link works once and for an hour. If you opened it in another tab or browser, continue
          there.
        </p>
        {cliHint}
      </NoticeCard>
    );
  }
  if (code === "setup_unauthenticated") {
    return (
      <NoticeCard title="ze-search is being set up">
        <p>Open the newest one-time setup link printed in the server logs to continue.</p>
        {cliHint}
      </NoticeCard>
    );
  }
  return (
    <NoticeCard
      title="Can't reach ze-search"
      action={
        <button type="button" onClick={onRetry} disabled={retrying} className={secondaryBtn}>
          <RotateCw aria-hidden className={`size-4 ${retrying ? "animate-spin" : ""}`} /> Try again
        </button>
      }
    >
      <p>
        {error instanceof ApiError && error.status !== 0
          ? error.message
          : "Check that the server is running, then try again."}
      </p>
    </NoticeCard>
  );
}

function RestartingScreen({ since, onRetry }: { since: number; onRetry: () => void }) {
  const [now, setNow] = useState(since);
  // A one-off timer flips the copy after the patience window; no polling UI.
  useEffect(() => {
    const t = setTimeout(() => setNow(Date.now()), RESTART_PATIENCE_MS);
    return () => clearTimeout(t);
  }, [since]);
  const slow = now - since >= RESTART_PATIENCE_MS;
  return (
    <NoticeCard
      title={slow ? "Still restarting" : "Restarting ze-search…"}
      action={
        slow ? (
          <button type="button" onClick={onRetry} className={secondaryBtn}>
            <RotateCw aria-hidden className="size-4" /> Check again
          </button>
        ) : (
          <Loader2 aria-hidden className="size-5 animate-spin text-muted" />
        )
      }
    >
      <p>
        {slow
          ? "This is taking longer than expected. Check the server logs for errors."
          : "ze-search is restarting with your choice. This page continues on its own."}
      </p>
    </NoticeCard>
  );
}

// ---- wizard ----

function stepsFor(state: SetupState, chosenMode: "none" | "key"): StepId[] {
  const mode = state.authMode || chosenMode;
  const steps: StepId[] = [];
  if (!state.authFromEnv) steps.push("auth");
  if (mode === "key") steps.push("profile");
  steps.push("providers", "tabs", "ai", "done");
  return steps;
}

function Wizard({ state, onRestart }: { state: SetupState; onRestart: () => void }) {
  const qc = useQueryClient();
  const [chosenMode, setChosenMode] = useState<"none" | "key">("key");
  const [editingProvider, setEditingProvider] = useState(false);
  const [aiDirty, setAiDirty] = useState(false);
  const current: StepId = state.authMode === "" ? "auth" : state.step;
  const steps = stepsFor(state, chosenMode);
  const index = Math.max(0, steps.indexOf(current));
  const headingRef = useRef<HTMLHeadingElement>(null);

  // Move focus to the new step's heading so keyboard and screen-reader users
  // land on it (DOM focus is the external system being synced).
  const firstRender = useRef(true);
  useEffect(() => {
    if (firstRender.current) {
      firstRender.current = false;
      return;
    }
    headingRef.current?.focus();
    window.scrollTo({ top: 0 });
  }, [current]);

  const move = useMutation({
    mutationFn: putSetupProgress,
    onSuccess: (next) => qc.setQueryData(STATE_KEY, next),
  });
  const goTo = (step: StepId, keySaved?: boolean) =>
    move.mutate(keySaved === undefined ? { step } : { step, keySaved });
  const next = steps[index + 1];
  const prev = steps[index - 1];
  const onBack = prev !== undefined && prev !== "auth" ? () => goTo(prev) : undefined;
  const moveError = errorText(move.error, "Couldn't save your progress.");

  const blocked = current === "providers" && editingProvider;
  const discarding = current === "ai" && aiDirty;
  const footer = (
    <StepFooter
      onBack={onBack}
      busy={move.isPending}
      error={moveError}
      note={
        blocked
          ? "Add or cancel the provider above to continue."
          : discarding
            ? "Your AI changes aren't saved yet."
            : undefined
      }
    >
      <NextButton
        step={current}
        blocked={blocked}
        discarding={discarding}
        busy={move.isPending}
        onNext={() => goTo(next)}
      />
    </StepFooter>
  );

  return (
    <div className="flex min-h-dvh flex-col">
      <header className="safe-area-x border-b border-line">
        <div className="mx-auto flex max-w-[44rem] items-center justify-between gap-4 py-3">
          <Logo size="sm" wordmark="always" link={false} />
          <span className="text-sm text-muted tabular-nums">
            Step {index + 1} of {steps.length}
          </span>
        </div>
        <StepIndicator steps={steps} current={index} />
      </header>

      {current === "auth" && (
        <AuthStep
          state={state}
          headingRef={headingRef}
          mode={chosenMode}
          onModeChange={setChosenMode}
          onChosen={onRestart}
        />
      )}
      {current === "profile" && (
        <ProfileStep
          state={state}
          headingRef={headingRef}
          onContinue={() => goTo(next, true)}
          busy={move.isPending}
          moveError={moveError}
        />
      )}
      {current === "providers" && (
        <StepPage footer={footer}>
          <StepIntro
            headingRef={headingRef}
            title="Add a search provider"
            description={`Providers answer your searches. Your server contacts them; your browser never does. You can change this later in ${state.authMode === "key" ? "Installation management" : "Settings"}.`}
          >
            <ProvidersSection
              api={providersApi}
              setupOptions={{
                searxngUrl: state.searxngUrl,
                requireTest: true,
                onEditingChange: setEditingProvider,
              }}
            />
          </StepIntro>
        </StepPage>
      )}
      {current === "tabs" && (
        <StepPage footer={footer}>
          <StepIntro
            headingRef={headingRef}
            title="Choose search tabs"
            description="Turned-off tabs are hidden for everyone. Each device can still hide more in its own settings."
          >
            <TabsSection api={tabsApi} embedded />
          </StepIntro>
        </StepPage>
      )}
      {current === "ai" && (
        <StepPage footer={footer}>
          <StepIntro
            headingRef={headingRef}
            title="AI answers"
            badge="Optional"
            description="AI only runs when someone asks for an answer or ends a search with “?”. Their question and the top results' titles, URLs and snippets then go to the endpoint you set here. Skip this to keep AI off."
          >
            <AIAdminSection api={aiApi} embedded onDirtyChange={setAiDirty} />
          </StepIntro>
        </StepPage>
      )}
      {current === "done" && (
        <DoneStep
          state={state}
          headingRef={headingRef}
          onBack={onBack}
          busy={move.isPending}
          moveError={moveError}
        />
      )}
    </div>
  );
}

function StepPage({ footer, children }: { footer: ReactNode; children: ReactNode }) {
  return (
    <>
      <main className="safe-area-x flex-1">
        <div className="mx-auto max-w-[44rem] pt-8 pb-10">{children}</div>
      </main>
      {footer}
    </>
  );
}

function StepIndicator({ steps, current }: { steps: StepId[]; current: number }) {
  return (
    <div className="mx-auto max-w-[44rem] pb-3">
      <ol aria-label="Setup steps" className="hidden items-center gap-1 sm:flex">
        {steps.map((s, i) => {
          const done = i < current;
          const active = i === current;
          return (
            <li
              key={s}
              className="flex min-w-0 items-center gap-1"
              aria-current={active ? "step" : undefined}
            >
              {i > 0 && <ChevronRight aria-hidden className="size-3.5 shrink-0 text-line-strong" />}
              <span
                className={`inline-flex items-center gap-1.5 rounded-md px-1.5 py-0.5 text-[0.8125rem] ${active ? "font-medium text-fg" : done ? "text-fg-soft" : "text-muted"}`}
              >
                <span
                  aria-hidden
                  className={`grid size-4.5 place-items-center rounded-full text-[0.65rem] font-semibold ${active ? "bg-fg text-bg" : done ? "bg-raised text-fg-soft" : "border border-line-strong text-muted"}`}
                >
                  {done ? <Check className="size-3" /> : i + 1}
                </span>
                {STEP_LABEL[s]}
                {done && <span className="sr-only">(done)</span>}
              </span>
            </li>
          );
        })}
      </ol>
      <div className="sm:hidden">
        <div aria-hidden className="flex gap-1">
          {steps.map((s, i) => (
            <span
              key={s}
              className={`h-1 flex-1 rounded-full ${i === current ? "bg-accent" : i < current ? "bg-fg" : "bg-line"}`}
            />
          ))}
        </div>
        <div className="mt-2 flex flex-wrap justify-between gap-x-3 text-[0.8125rem]">
          <span aria-current="step" className="font-medium text-fg">
            {STEP_LABEL[steps[current]]}
          </span>
          {steps[current + 1] && (
            <span className="text-muted">Next ? {STEP_LABEL[steps[current + 1]]}</span>
          )}
        </div>
      </div>
    </div>
  );
}

function StepIntro({
  title,
  description,
  badge,
  headingRef,
  children,
}: {
  title: string;
  description: ReactNode;
  badge?: string;
  headingRef: HeadingRef;
  children?: ReactNode;
}) {
  return (
    <section className="space-y-6">
      <div>
        <h1
          ref={headingRef}
          tabIndex={-1}
          className="flex flex-wrap items-center gap-2 text-xl font-semibold tracking-tight text-fg outline-none"
        >
          {title}
          {badge && (
            <span className="rounded-md border border-line bg-raised px-1.5 py-0.5 text-[0.72rem] font-medium text-muted">
              {badge}
            </span>
          )}
        </h1>
        <p className="mt-1.5 max-w-[38rem] text-[0.95rem] leading-relaxed text-muted">
          {description}
        </p>
      </div>
      {children}
    </section>
  );
}

function StepFooter({
  onBack,
  busy,
  error,
  note,
  children,
}: {
  onBack?: () => void;
  busy: boolean;
  error?: string | null;
  note?: string;
  children: ReactNode;
}) {
  return (
    <footer className="safe-area-x sticky bottom-0 z-10 border-t border-line bg-bg pb-[env(safe-area-inset-bottom)] [@media(max-height:420px)]:static">
      <div className="mx-auto max-w-[44rem] py-3">
        {error && (
          <p role="alert" className="mb-2 text-sm text-danger">
            {error}
          </p>
        )}
        {note && !error && <p className="mb-2 text-right text-[0.8125rem] text-muted">{note}</p>}
        <div className="flex items-center justify-between gap-3">
          {onBack ? (
            <button type="button" onClick={onBack} disabled={busy} className={ghostBtn}>
              <ArrowLeft aria-hidden className="size-4" /> Back
            </button>
          ) : (
            <span />
          )}
          <div className="flex items-center gap-2">{children}</div>
        </div>
      </div>
    </footer>
  );
}

function NextButton({
  step,
  blocked,
  discarding,
  busy,
  onNext,
}: {
  step: StepId;
  blocked: boolean;
  discarding: boolean;
  busy: boolean;
  onNext: () => void;
}) {
  const providers = useQuery({
    queryKey: providersApi.queryKey,
    queryFn: providersApi.list,
    enabled: step === "providers",
  });
  const ai = useQuery({ queryKey: aiApi.queryKey, queryFn: aiApi.get, enabled: step === "ai" });
  const skip =
    (step === "providers" && providers.data?.instances.length === 0) ||
    (step === "ai" && !ai.data?.enabled);
  const label = discarding
    ? "Continue without saving"
    : skip
      ? step === "providers"
        ? "Skip for now"
        : "Skip"
      : "Continue";
  return (
    <button type="button" onClick={onNext} disabled={busy || blocked} className={primaryBtn}>
      {busy && <Loader2 aria-hidden className="size-4 animate-spin" />}
      {label}
    </button>
  );
}

// ---- steps ----

function AuthStep({
  state,
  headingRef,
  mode,
  onModeChange,
  onChosen,
}: {
  state: SetupState;
  headingRef: HeadingRef;
  mode: "none" | "key";
  onModeChange: (m: "none" | "key") => void;
  onChosen: () => void;
}) {
  const qc = useQueryClient();
  const choose = useMutation({
    mutationFn: chooseSetupAuthMode,
    onSuccess: onChosen,
  });
  const check = useMutation({
    mutationFn: getSetupState,
    onSuccess: (next) => qc.setQueryData(STATE_KEY, next),
  });
  const issues = state.keyModeIssues;
  const blocked = mode === "key" && issues.length > 0;
  return (
    <StepPage
      footer={
        <StepFooter
          busy={choose.isPending}
          error={errorText(choose.error, "Couldn't save your choice.")}
        >
          <button
            type="submit"
            form="ze-setup-auth"
            disabled={blocked || choose.isPending}
            className={primaryBtn}
          >
            {choose.isPending && <Loader2 aria-hidden className="size-4 animate-spin" />}
            Continue
          </button>
        </StepFooter>
      }
    >
      <form
        id="ze-setup-auth"
        onSubmit={(e) => {
          e.preventDefault();
          if (!blocked) choose.mutate(mode);
        }}
      >
        <StepIntro
          headingRef={headingRef}
          title="How will people reach ze-search?"
          description="This decides who can search and change settings. It can't be changed in this wizard later."
        >
          <fieldset className="space-y-2">
            <legend className="sr-only">Access</legend>
            <ModeOption
              value="key"
              checked={mode === "key"}
              onChange={onModeChange}
              title="Private profiles"
              recommended
              body="Everyone gets their own profile and account key. Settings are encrypted on the server. Needs HTTPS."
            />
            <ModeOption
              value="none"
              checked={mode === "none"}
              onChange={onModeChange}
              title="No sign-in"
              body="Anyone who can reach this server can search and change settings. Only for trusted networks, like a VPN or your home network."
            />
          </fieldset>

          {blocked && (
            <KeyRequirements
              issues={issues}
              onCheck={() => check.mutate()}
              checking={check.isPending}
              checkFailed={check.isError && !sessionEnded(check.error)}
            />
          )}
        </StepIntro>
      </form>
    </StepPage>
  );
}

function ModeOption({
  value,
  checked,
  onChange,
  title,
  body,
  recommended,
}: {
  value: "none" | "key";
  checked: boolean;
  onChange: (v: "none" | "key") => void;
  title: string;
  body: string;
  recommended?: boolean;
}) {
  return (
    <label
      className={`flex cursor-pointer items-start gap-3 rounded-xl border px-4 py-3.5 transition-colors has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-link ${checked ? "border-fg bg-surface" : "border-line bg-surface/60 hover:border-line-strong"}`}
    >
      <input
        type="radio"
        name="ze-setup-mode"
        value={value}
        checked={checked}
        onChange={() => onChange(value)}
        className="mt-1 shrink-0 accent-fg"
      />
      <span className="min-w-0">
        <span className="flex flex-wrap items-center gap-2">
          <span className="font-medium text-fg">{title}</span>
          {recommended && (
            <span className="rounded-md bg-raised px-1.5 py-0.5 text-[0.72rem] font-medium text-fg-soft">
              Recommended
            </span>
          )}
        </span>
        <span className="mt-0.5 block text-sm leading-relaxed text-muted">{body}</span>
      </span>
    </label>
  );
}

const ISSUE_HELP: Record<string, string> = {
  ZE_PUBLIC_URL: "The https:// address you open ze-search at, e.g. https://search.example.com",
  ZE_SECRET_KEY: "A long random secret. Generate one with the command below.",
  ZE_LISTEN: "Must be a loopback address (127.0.0.1:8080) when ZE_ALLOW_INSECURE_HTTP=1.",
};

function KeyRequirements({
  issues,
  onCheck,
  checking,
  checkFailed,
}: {
  issues: SetupState["keyModeIssues"];
  onCheck: () => void;
  checking: boolean;
  checkFailed: boolean;
}) {
  const needsSecret = issues.some((i) => i.var === "ZE_SECRET_KEY");
  // A new public address means a new setup link; this tab then can't continue.
  const newLink = issues.some((i) => i.var === "ZE_PUBLIC_URL");
  return (
    <div
      role="status"
      className="space-y-3 rounded-xl border border-warn/40 bg-warn/8 p-4 text-sm text-fg-soft"
    >
      <p className="flex items-start gap-2 font-medium text-fg">
        <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-warn" />
        Private profiles need {issues.length === 1 ? "one more setting" : "a few settings"} first
      </p>
      <dl className="space-y-2 sm:pl-6">
        {issues.map((i) => (
          <div key={i.var}>
            <dt className="font-mono text-[0.82rem] text-fg">{i.var}</dt>
            <dd className="text-muted">{ISSUE_HELP[i.var] ?? i.problem}</dd>
          </div>
        ))}
      </dl>
      {needsSecret && (
        <div className="sm:pl-6">
          <CopyCommand value="openssl rand -base64 32" />
          <p className="mt-1.5 text-[0.82rem] text-muted">
            Keep this secret outside the data folder, in a password manager. Without it, encrypted
            settings can't be recovered.
          </p>
        </div>
      )}
      <p className="sm:pl-6">
        Set {issues.length === 1 ? "it" : "them"} where you run ze-search (for example in{" "}
        <code className={inlineCode}>compose.yaml</code>) and restart ze-search.{" "}
        {newLink
          ? "Then check again here. If it printed a new setup link, open that one instead."
          : "Then check again here."}
      </p>
      <div className="space-y-2 sm:pl-6">
        <button
          type="button"
          onClick={onCheck}
          disabled={checking}
          className={`${secondaryBtn} bg-surface`}
        >
          <RotateCw aria-hidden className={`size-4 ${checking ? "animate-spin" : ""}`} /> Check
          again
        </button>
        {checkFailed && !checking && (
          <p role="alert" className="text-danger">
            Couldn't reach ze-search. Try again once it has restarted.
          </p>
        )}
      </div>
    </div>
  );
}

function CopyCommand({ value }: { value: string }) {
  const inputRef = useRef<HTMLInputElement>(null);
  const [state, setState] = useState<"idle" | "copied" | "manual">("idle");
  async function copy() {
    try {
      // Clipboard needs a secure context, which a plain-HTTP first run isn't.
      if (!navigator.clipboard) throw new Error("unavailable");
      await navigator.clipboard.writeText(value);
      setState("copied");
      setTimeout(() => setState("idle"), 1800);
    } catch {
      inputRef.current?.focus();
      inputRef.current?.select();
      setState("manual");
    }
  }
  return (
    <div>
      <div className="flex items-center gap-2">
        <input
          ref={inputRef}
          readOnly
          value={value}
          aria-label="Command"
          onFocus={(e) => e.currentTarget.select()}
          className="min-w-0 flex-1 rounded-lg border border-line bg-bg px-3 py-2 font-mono text-[0.82rem] text-fg"
        />
        <button
          type="button"
          aria-label="Copy command"
          onClick={() => void copy()}
          className="grid size-9 shrink-0 place-items-center rounded-lg border border-line bg-surface text-muted hover:text-fg pointer-coarse:size-11"
        >
          {state === "copied" ? (
            <Check aria-hidden className="size-4 text-ok" />
          ) : (
            <Copy aria-hidden className="size-4" />
          )}
        </button>
      </div>
      <p aria-live="polite" className="text-[0.78rem] text-muted">
        {state === "manual" && (
          <span className="mt-1 block">Press Ctrl+C (or ⌘C) to copy the selected command.</span>
        )}
        {state === "copied" && <span className="sr-only">Copied</span>}
      </p>
    </div>
  );
}

function ProfileStep({
  state,
  headingRef,
  onContinue,
  busy,
  moveError,
}: {
  state: SetupState;
  headingRef: HeadingRef;
  onContinue: () => void;
  busy: boolean;
  moveError: string | null;
}) {
  const [issued, setIssued] = useState<IssuedKeyResponse | null>(null);
  const [saved, setSaved] = useState(state.keySaved);
  const issue = useMutation({
    mutationFn: (replace: boolean) => issueSetupProfileKey(replace),
    onSuccess: (res) => {
      setIssued(res);
      setSaved(false);
    },
  });
  const fresh = !issued && !state.profileClaimed;
  const confirmed = !issued && state.keySaved;

  const checkbox = (
    <label className="flex cursor-pointer items-start gap-3 text-[0.95rem] text-fg pointer-coarse:min-h-11 pointer-coarse:items-center">
      <input
        type="checkbox"
        checked={saved}
        disabled={issue.isPending}
        onChange={(e) => setSaved(e.target.checked)}
        className="mt-1 size-4 shrink-0 accent-fg pointer-coarse:mt-0"
      />
      I've saved my account key somewhere safe, like a password manager.
    </label>
  );

  const [title, description] = fresh
    ? [
        "Create your profile",
        "Your account key is how you sign in. The server keeps only a fingerprint of it, so it can't show the key again.",
      ]
    : confirmed
      ? ["Your profile", "This browser is signed in and your account key is saved."]
      : issued
        ? [
            "Save your account key",
            "Your profile is ready and this browser is signed in. You need the key to sign in on other devices.",
          ]
        : [
            "Save your account key",
            "Your account key was already shown once. If you saved it, confirm below. If not, replace it: the old key stops working.",
          ];

  return (
    <StepPage
      footer={
        <StepFooter
          busy={busy || issue.isPending}
          error={errorText(issue.error, "Couldn't create your profile.") ?? moveError}
        >
          {fresh ? (
            <button
              type="button"
              onClick={() => issue.mutate(false)}
              disabled={issue.isPending}
              className={primaryBtn}
            >
              {issue.isPending && <Loader2 aria-hidden className="size-4 animate-spin" />}
              Create profile
            </button>
          ) : (
            <button
              type="button"
              // Never confirm while a replacement key is on its way: it would go unseen.
              disabled={!(saved || confirmed) || busy || issue.isPending}
              onClick={onContinue}
              className={primaryBtn}
            >
              {busy && <Loader2 aria-hidden className="size-4 animate-spin" />}
              Continue
            </button>
          )}
        </StepFooter>
      }
    >
      <StepIntro headingRef={headingRef} title={title} description={description}>
        {issued ? (
          <div className="space-y-5">
            <IssuedKeyCard
              issued={issued}
              titleAs="h2"
              title="Your account key"
              subtitle="Copy it into a password manager before you continue."
              actions={null}
              privacyNote={false}
            />
            {checkbox}
          </div>
        ) : confirmed ? (
          <ProfileReady profileId={state.ownerProfileId} />
        ) : state.profileClaimed ? (
          <div className="space-y-4 rounded-2xl border border-line bg-surface p-5">
            {checkbox}
            <div className="border-t border-line pt-4">
              <p className="mb-2 text-sm text-muted">Didn't save it?</p>
              <button
                type="button"
                onClick={() => issue.mutate(true)}
                disabled={issue.isPending || busy}
                className={secondaryBtn}
              >
                {issue.isPending && <Loader2 aria-hidden className="size-4 animate-spin" />}
                Replace key
              </button>
            </div>
          </div>
        ) : (
          <ul className="space-y-1.5 rounded-2xl border border-line bg-surface p-5 text-sm leading-relaxed text-fg-soft">
            <li>One profile for you. Invite others later from the server's command line.</li>
            <li>No email or password. Lose the key and only the server operator can recover it.</li>
          </ul>
        )}
      </StepIntro>
    </StepPage>
  );
}

function ProfileReady({ profileId }: { profileId?: string }) {
  return (
    <div className="flex items-start gap-3 rounded-2xl border border-line bg-surface p-5">
      <ShieldCheck aria-hidden className="mt-0.5 size-5 shrink-0 text-ok" />
      <div className="min-w-0 text-sm">
        <p className="font-medium text-fg">Profile ready</p>
        {profileId && (
          <p className="mt-0.5 truncate font-mono text-[0.8rem] text-muted">{profileId}</p>
        )}
      </div>
    </div>
  );
}

function DoneStep({
  state,
  headingRef,
  onBack,
  busy,
  moveError,
}: {
  state: SetupState;
  headingRef: HeadingRef;
  onBack?: () => void;
  busy: boolean;
  moveError: string | null;
}) {
  const keyMode = state.authMode === "key";
  const providers = useQuery({ queryKey: providersApi.queryKey, queryFn: providersApi.list });
  const tabs = useQuery({ queryKey: tabsApi.queryKey, queryFn: tabsApi.get });
  const ai = useQuery({ queryKey: aiApi.queryKey, queryFn: aiApi.get });
  const finish = useMutation({
    mutationFn: completeSetup,
    // A full load drops all setup state and opens the app with the new config.
    onSuccess: () => window.location.assign("/"),
  });
  const enabledProviders = providers.data?.instances.filter((p) => p.enabled) ?? [];
  const noProviders = providers.data !== undefined && enabledProviders.length === 0;
  const tabLabels = tabs.data
    ? VERTICALS.filter(
        (v) =>
          v.id === "web" || (tabs.data.served.includes(v.id) && !tabs.data.disabled.includes(v.id)),
      ).map((v) => v.label)
    : null;
  return (
    <StepPage
      footer={
        <StepFooter
          onBack={onBack}
          busy={busy || finish.isPending}
          error={errorText(finish.error, "Couldn't finish setup.") ?? moveError}
        >
          <button
            type="button"
            onClick={() => finish.mutate()}
            disabled={finish.isPending}
            className={primaryBtn}
          >
            {finish.isPending && <Loader2 aria-hidden className="size-4 animate-spin" />}
            {noProviders ? "Finish setup" : "Finish and start searching"}
          </button>
        </StepFooter>
      }
    >
      <StepIntro
        headingRef={headingRef}
        title={noProviders ? "Setup is ready" : "You're all set"}
        description={
          noProviders
            ? "Finish to open ze-search, then add a provider to start searching. Everything here can be changed later."
            : "Finish to open ze-search. Everything here can be changed later."
        }
      >
        <dl className="divide-y divide-line rounded-2xl border border-line bg-surface px-4 sm:px-5">
          <SummaryRow label="Access">
            {keyMode ? "Private profiles" : "No sign-in"}
            {state.authFromEnv && <span className="text-muted"> (set by ZE_AUTH)</span>}
          </SummaryRow>
          {keyMode && (
            <SummaryRow label="Profile">
              <span className="font-mono text-[0.85rem]">{state.ownerProfileId}</span>
            </SummaryRow>
          )}
          <SummaryRow label="Providers">
            {!providers.data ? (
              "…"
            ) : enabledProviders.length ? (
              enabledProviders.map((p) => p.name).join(", ")
            ) : (
              <span className="text-warn">None yet. Searches won't work until you add one.</span>
            )}
          </SummaryRow>
          <SummaryRow label="Tabs">{tabLabels ? tabLabels.join(", ") : "…"}</SummaryRow>
          <SummaryRow label="AI answers">
            {!ai.data
              ? "…"
              : ai.data.enabled
                ? `On${ai.data.model ? ` · ${ai.data.model}` : ""}`
                : "Off"}
          </SummaryRow>
        </dl>
        <p className="text-sm leading-relaxed text-muted">
          {keyMode ? (
            <>
              Change providers, tabs and AI later in Installation management (
              <code className={inlineCode}>/manage</code>). It uses a separate key: get it once on
              the server with <code className={inlineCode}>ze-search management take-key</code>.
              Personal preferences live in Settings.
            </>
          ) : (
            <>Change any of this later in Settings.</>
          )}
        </p>
        <details className="group">
          <summary className="flex cursor-pointer list-none items-center justify-between gap-3 rounded-2xl border border-line bg-surface px-4 py-3 text-sm font-medium text-fg sm:px-5 pointer-coarse:min-h-11 [&::-webkit-details-marker]:hidden">
            Make ze-search your browser's search engine
            <ChevronRight
              aria-hidden
              className="size-4 shrink-0 text-muted transition-transform group-open:rotate-90 motion-reduce:transition-none"
            />
          </summary>
          <div className="space-y-3 pt-3">
            <p className="text-sm text-muted">
              Searching starts working when you finish setup, and only then can Firefox and Waterfox
              add ze-search from the address bar.
            </p>
            <BrowserSection keyMode={keyMode} embedded />
          </div>
        </details>
      </StepIntro>
    </StepPage>
  );
}

function SummaryRow({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-[6.5rem_1fr] gap-3 py-3 text-sm">
      <dt className="text-muted">{label}</dt>
      <dd className="min-w-0 break-words text-fg">{children}</dd>
    </div>
  );
}

/** A footer-ready error line; missing-env-var refusals already say what to do. */
function errorText(err: Error | null, fallback: string): string | null {
  if (!err) return null;
  if (err instanceof ApiError && err.code === "key_mode_requirements") {
    return capitalize(err.message);
  }
  return `${err instanceof ApiError ? capitalize(err.message) : fallback} Try again.`;
}

function capitalize(s: string) {
  return s ? s[0].toUpperCase() + s.slice(1) + (/[.!?]$/.test(s) ? "" : ".") : s;
}

const inlineCode =
  "rounded bg-raised px-1.5 py-0.5 font-mono text-[0.82rem] whitespace-nowrap text-fg-soft";
const primaryBtn =
  "inline-flex h-10 items-center justify-center gap-2 rounded-xl bg-fg px-4 text-sm font-medium text-bg hover:opacity-90 disabled:opacity-50 pointer-coarse:min-h-11";
const secondaryBtn =
  "inline-flex h-9 items-center justify-center gap-2 rounded-lg border border-line-strong px-3 text-sm font-medium text-fg hover:bg-raised disabled:opacity-50 pointer-coarse:min-h-11";
const ghostBtn =
  "inline-flex h-10 items-center gap-1.5 rounded-xl px-3 text-sm font-medium text-fg-soft hover:bg-raised hover:text-fg disabled:opacity-50 pointer-coarse:min-h-11";
