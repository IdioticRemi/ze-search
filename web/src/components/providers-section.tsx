import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowDown,
  ArrowUp,
  Check,
  CheckCircle2,
  ChevronDown,
  ExternalLink,
  KeyRound,
  Loader2,
  Plus,
  PlugZap,
  TriangleAlert,
  XCircle,
} from "lucide-react";
import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import type {
  ProviderInput,
  ProviderInstance,
  ProvidersResponse,
  ProviderState,
  ProviderTestResult,
  ProviderType,
  ProviderUsageStats,
  ProviderUseMode,
} from "../gen/api";
import { invalidateResults } from "../lib/ai";
import {
  ApiError,
  createProvider,
  deleteProvider,
  listProviders,
  reorderProviders,
  testProvider,
  updateProvider,
} from "../lib/api";
import { formatPublished } from "../lib/format";
import { Switch, SwitchButton } from "./controls";
import { Section } from "./settings-section";

export type ProvidersApi = {
  queryKey: readonly string[];
  list: () => Promise<ProvidersResponse>;
  create: (p: ProviderInput) => Promise<ProvidersResponse>;
  update: (id: number, p: ProviderInput) => Promise<ProvidersResponse>;
  remove: (id: number) => Promise<ProvidersResponse>;
  reorder: (ids: number[]) => Promise<ProvidersResponse>;
  test: (p: ProviderInput & { id?: number }) => Promise<ProviderTestResult>;
};

const DEFAULT_API: ProvidersApi = {
  queryKey: ["providers"],
  list: listProviders,
  create: createProvider,
  update: updateProvider,
  remove: deleteProvider,
  reorder: reorderProviders,
  test: testProvider,
};

const STATE_STYLE: Record<ProviderState, { dot: string; label: string }> = {
  ok: { dot: "bg-ok", label: "Healthy" },
  degraded: { dot: "bg-warn", label: "Degraded" },
  error: { dot: "bg-danger", label: "Failing" },
  unknown: { dot: "bg-line-strong", label: "No searches yet" },
  disabled: { dot: "border border-line-strong bg-transparent", label: "Disabled" },
};

type AdvancedBounds = {
  timeoutMin: number;
  timeoutMax: number;
  timeoutDefault: number;
  maxConcMin: number;
  maxConcMax: number;
  maxConcDefault: number;
};

// Matches the server adapter validation bounds in internal/providers/*/*.go.
const ADVANCED_BOUNDS = new Map<string, AdvancedBounds>([
  [
    "searxng",
    {
      timeoutMin: 1000,
      timeoutMax: 30000,
      timeoutDefault: 8000,
      maxConcMin: 1,
      maxConcMax: 16,
      maxConcDefault: 4,
    },
  ],
  [
    "nominatim",
    {
      timeoutMin: 1000,
      timeoutMax: 30000,
      timeoutDefault: 8000,
      maxConcMin: 1,
      maxConcMax: 16,
      maxConcDefault: 4,
    },
  ],
  [
    "brave",
    {
      timeoutMin: 1000,
      timeoutMax: 7000,
      timeoutDefault: 6000,
      maxConcMin: 1,
      maxConcMax: 8,
      maxConcDefault: 2,
    },
  ],
  [
    "mojeek",
    {
      timeoutMin: 1000,
      timeoutMax: 7000,
      timeoutDefault: 6000,
      maxConcMin: 1,
      maxConcMax: 5,
      maxConcDefault: 2,
    },
  ],
  [
    "marginalia",
    {
      timeoutMin: 1000,
      timeoutMax: 7000,
      timeoutDefault: 6000,
      maxConcMin: 1,
      maxConcMax: 4,
      maxConcDefault: 2,
    },
  ],
]);

type SecretKind = "none" | "required" | "optional";

function secretKind(type: string): SecretKind {
  if (type === "mojeek" || type === "brave") return "required";
  if (type === "marginalia") return "optional";
  return "none";
}

function isKnownType(type: string): boolean {
  return ADVANCED_BOUNDS.has(type);
}

/** Types whose instances choose which tabs they serve (each tab bills separately). */
function hasTabChoice(type: string): boolean {
  return type === "brave";
}

/** Tabs an instance serves. Mirrors the adapter: a missing choice means web only. */
function servedVerticals(
  type: string,
  config: Record<string, unknown>,
  types: ProviderType[],
): string[] {
  const supported = types.find((t) => t.type === type)?.verticals ?? [];
  if (!hasTabChoice(type)) return supported;
  const chosen = config.verticals;
  if (!Array.isArray(chosen)) return ["web"];
  return supported.filter((v) => chosen.includes(v));
}

function supportsWeb(instance: ProviderInstance, types: ProviderType[]): boolean {
  if (!types.some((t) => t.type === instance.type)) return true;
  return servedVerticals(instance.type, instance.config, types).includes("web");
}

function newConfig(
  type: string,
  types: ProviderType[],
  setup?: ProvidersSetupOptions,
): Record<string, unknown> {
  const info = types.find((t) => t.type === type);
  // First-run setup prefills SearXNG with ZE_SEARXNG_URL.
  if (type === "searxng" && setup?.searxngUrl) return { url: setup.searxngUrl };
  return hasTabChoice(type) && info ? { verticals: [...info.verticals] } : {};
}

function isFallback(mode?: ProviderUseMode): boolean {
  return mode === "fallback";
}

function defaultUseModeForNew(
  type: string,
  instances: ProviderInstance[],
  types: ProviderType[],
): ProviderUseMode {
  const paid = type === "brave" || type === "mojeek";
  if (paid && instances.some((p) => p.enabled && !isFallback(p.useMode) && supportsWeb(p, types))) {
    return "fallback";
  }
  return "always";
}

type WebImpact = { kind: "none_left" } | { kind: "fallback_only"; names: string[] };

/** Checks whether disabling or deleting `target` removes all web providers or leaves only fallbacks. */
function webRemovalImpact(
  target: ProviderInstance,
  instances: ProviderInstance[],
  types: ProviderType[],
): WebImpact | null {
  if (!target.enabled || target.secretError || !supportsWeb(target, types)) return null;
  const remaining = instances.filter(
    (p) => p.id !== target.id && p.enabled && !p.secretError && supportsWeb(p, types),
  );
  if (remaining.length === 0) return { kind: "none_left" };
  if (!isFallback(target.useMode) && remaining.every((p) => isFallback(p.useMode))) {
    return { kind: "fallback_only", names: remaining.map((p) => p.name) };
  }
  return null;
}

function formatList(names: string[]): string {
  if (names.length <= 1) return names[0] ?? "";
  if (names.length === 2) return `${names[0]} and ${names[1]}`;
  return `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`;
}

function impactMessage(action: "Disabling" | "Deleting", name: string, impact: WebImpact): string {
  if (impact.kind === "none_left") {
    return `${action} ${name} leaves no enabled web provider — searches won't return web results.`;
  }
  return `${action} ${name} leaves only fallback providers enabled — every web search will go to ${formatList(impact.names)}.`;
}

function verticalLabel(v: string): string {
  return v[0].toUpperCase() + v.slice(1);
}

function formatVerticals(verticals: string[]): string {
  if (verticals.length === 1 && verticals[0] === "web") return "Web only";
  return verticals.map(verticalLabel).join(", ");
}

function privacyLine(info: ProviderType): string {
  if (info.privacyNote) {
    const note = info.privacyNote.trim();
    if (/^(queries|your server)/i.test(note)) return note;
    return `Your server sends searches to ${info.name}. ${note}`;
  }
  if (info.type === "searxng") {
    return "Queries go only to your configured SearXNG instance.";
  }
  return `Your server sends searches to ${info.name}.`;
}

function useProviderMutation<T>(
  queryKey: readonly string[],
  fn: (v: T) => Promise<ProvidersResponse>,
  onDone?: () => void,
) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: (data) => {
      qc.setQueryData(queryKey, data);
      // Provider changes invalidate cached result pages.
      invalidateResults(qc);
      void qc.invalidateQueries({ queryKey: ["compare-sources"] });
      void qc.invalidateQueries({ queryKey: ["verticals"] });
      // Which tabs can be switched on depends on the providers (Settings, /manage, setup).
      void qc.invalidateQueries({ predicate: (q) => q.queryKey.at(-1) === "tabs" });
      onDone?.();
    },
  });
}

/** Options used by first-run setup. */
export type ProvidersSetupOptions = {
  /** Prefills a new SearXNG provider (ZE_SEARXNG_URL). */
  searxngUrl?: string;
  /** Adding or saving needs a connection test of the current form first. */
  requireTest?: boolean;
  /** Reports whether an editor is open, so the caller can avoid losing a draft. */
  onEditingChange?: (editing: boolean) => void;
};

export function ProvidersSection({
  api = DEFAULT_API,
  setupOptions,
}: {
  api?: ProvidersApi;
  setupOptions?: ProvidersSetupOptions;
}) {
  const embedded = setupOptions !== undefined;
  const { data, isPending, isError } = useQuery({
    queryKey: api.queryKey,
    queryFn: api.list,
    refetchInterval: 30_000,
  });
  const [editing, setEditingState] = useState<number | "new" | null>(null);
  const setEditing = (next: number | "new" | null) => {
    setEditingState(next);
    setupOptions?.onEditingChange?.(next !== null);
  };
  // Leaving the section (e.g. Back in setup) closes any open editor.
  const onEditingChange = setupOptions?.onEditingChange;
  useEffect(() => () => onEditingChange?.(false), [onEditingChange]);
  const [confirmDisable, setConfirmDisable] = useState<{
    id: number;
    impact: WebImpact;
  } | null>(null);
  const [statusNote, setStatusNote] = useState<{ label: "Saved" | "Deleted"; at: number } | null>(
    null,
  );
  const [hiddenAt, setHiddenAt] = useState(0);
  const switchRefs = useRef(new Map<number, HTMLButtonElement | null>());
  const addBtnRef = useRef<HTMLButtonElement | null>(null);
  const disableCancelRef = useRef<HTMLButtonElement | null>(null);
  const pendingFocusRef = useRef<{ kind: "switch"; id: number } | { kind: "add" } | null>(null);

  useEffect(() => {
    if (!statusNote) return;
    const t = setTimeout(() => setHiddenAt(statusNote.at), 1800);
    return () => clearTimeout(t);
  }, [statusNote]);

  useEffect(() => {
    if (confirmDisable) {
      disableCancelRef.current?.focus();
    }
  }, [confirmDisable]);

  const markSaved = () => setStatusNote({ label: "Saved", at: Date.now() });
  const markDeleted = () => setStatusNote({ label: "Deleted", at: Date.now() });
  const reorder = useProviderMutation(api.queryKey, api.reorder);
  const toggle = useProviderMutation(
    api.queryKey,
    ({ p, enabled }: { p: ProviderInstance; enabled: boolean }) =>
      api.update(p.id, {
        type: p.type,
        name: p.name,
        useMode: p.useMode,
        config: p.config,
        enabled,
      }),
  );

  useEffect(() => {
    const target = pendingFocusRef.current;
    if (!target) return;
    if (target.kind === "add" && editing !== "new") {
      pendingFocusRef.current = null;
      addBtnRef.current?.focus();
    } else if (target.kind === "switch" && !toggle.isPending) {
      pendingFocusRef.current = null;
      switchRefs.current.get(target.id)?.focus();
    }
  }, [editing, toggle.isPending]);

  const instances = data?.instances ?? [];
  const types = data?.types ?? [];
  const encryptionAvailable = data?.encryptionAvailable !== false;

  function move(i: number, dir: -1 | 1) {
    const ids = instances.map((p) => p.id);
    [ids[i], ids[i + dir]] = [ids[i + dir], ids[i]];
    reorder.mutate(ids, { onSuccess: markSaved });
  }

  function handleToggle(p: ProviderInstance, nextEnabled: boolean) {
    if (toggle.isPending) return;
    if (!nextEnabled) {
      const impact = webRemovalImpact(p, instances, types);
      if (impact) {
        setConfirmDisable({ id: p.id, impact });
        return;
      }
    }
    setConfirmDisable(null);
    toggle.mutate({ p, enabled: nextEnabled }, { onSuccess: markSaved });
  }

  function cancelDisable(id: number) {
    setConfirmDisable(null);
    switchRefs.current.get(id)?.focus();
  }

  const showStatusNote = statusNote !== null && hiddenAt !== statusNote.at;
  const rowError = reorder.error ?? toggle.error;
  const status =
    reorder.isPending || toggle.isPending ? (
      <span className="inline-flex items-center gap-1 text-muted">
        <Loader2 aria-hidden className="size-3.5 animate-spin" /> Saving…
      </span>
    ) : rowError ? (
      <span className="text-danger">
        {rowError instanceof ApiError ? rowError.message : "Couldn't save."}
      </span>
    ) : showStatusNote ? (
      <span className="inline-flex items-center gap-1 text-ok">
        <Check aria-hidden className="size-3.5" /> {statusNote.label}
      </span>
    ) : null;

  return (
    <Section
      id="providers"
      title="Providers"
      description="Where results come from, merged in this order. Fallback providers are only asked when the others come up empty."
      status={status}
      embedded={embedded}
    >
      {isPending && <p className="py-4 text-sm text-muted">Loading…</p>}
      {isError && <p className="py-4 text-sm text-danger">Couldn't load providers.</p>}
      {data && instances.length === 0 && editing !== "new" && (
        <p className="py-4 text-sm text-muted">No providers yet. Add one to start searching.</p>
      )}
      {instances.map((p, i) => {
        const typeInfo = types.find((t) => t.type === p.type);
        const typeName = typeInfo?.name ?? p.type;
        const showTypeName = typeName.toLowerCase() !== p.name.trim().toLowerCase();
        const typeLine = [
          showTypeName ? typeName : "",
          hasTabChoice(p.type) ? formatVerticals(servedVerticals(p.type, p.config, types)) : "",
        ]
          .filter(Boolean)
          .join(" · ");
        const fallback = isFallback(p.useMode);
        const subtitle = rowSubtitle(p);
        const statusTone =
          p.status.state === "error"
            ? "text-danger"
            : p.status.state === "degraded"
              ? "text-warn"
              : "text-muted";
        const usageLine = formatUsageLine(p.usage);
        const statusParts = [
          p.status.latencyMs ? `${p.status.latencyMs} ms` : "",
          p.status.checkedAt ? `Checked ${formatPublished(p.status.checkedAt)}` : "",
          p.status.message,
        ].filter(Boolean);
        const statusLine =
          statusParts.length > 0
            ? statusParts.join(" · ")
            : fallback && p.enabled && p.status.state === "unknown" && !usageLine
              ? "Not needed yet"
              : "";
        const pendingDisable = confirmDisable?.id === p.id ? confirmDisable.impact : null;

        return (
          <div key={p.id} className="py-3">
            <div className="flex flex-wrap items-center gap-3">
              <StatusDot state={p.status.state} fallback={fallback} hasUsage={Boolean(usageLine)} />
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                  <span className="min-w-0 truncate font-medium text-fg">{p.name}</span>
                  {typeLine && (
                    <span className="min-w-0 text-[0.75rem] text-muted">{typeLine}</span>
                  )}
                  {fallback && (
                    <span className="shrink-0 rounded-md border border-line bg-raised px-1.5 py-0.5 text-[0.72rem] leading-none font-medium text-muted">
                      Fallback
                    </span>
                  )}
                </div>
                {subtitle && (
                  <div
                    className={`truncate text-[0.75rem] ${
                      subtitle.tone === "warn"
                        ? "text-warn"
                        : subtitle.mono
                          ? "font-mono text-muted"
                          : "text-muted"
                    }`}
                  >
                    {subtitle.text}
                  </div>
                )}
              </div>
              <div
                className={
                  instances.length > 1
                    ? "order-last flex w-full items-center justify-end sm:order-none sm:w-auto"
                    : "flex items-center"
                }
              >
                {instances.length > 1 && (
                  <>
                    <IconButton
                      label={`Move ${p.name} up`}
                      disabled={i === 0 || reorder.isPending}
                      onClick={() => move(i, -1)}
                    >
                      <ArrowUp aria-hidden className="size-4" />
                    </IconButton>
                    <IconButton
                      label={`Move ${p.name} down`}
                      disabled={i === instances.length - 1 || reorder.isPending}
                      onClick={() => move(i, 1)}
                    >
                      <ArrowDown aria-hidden className="size-4" />
                    </IconButton>
                  </>
                )}
                <IconButton
                  label={editing === p.id ? `Close ${p.name} settings` : `Edit ${p.name}`}
                  expanded={editing === p.id}
                  onClick={() => {
                    setConfirmDisable(null);
                    setEditing(editing === p.id ? null : p.id);
                  }}
                >
                  <ChevronDown
                    aria-hidden
                    className={`size-4 transition-transform ${editing === p.id ? "rotate-180" : ""}`}
                  />
                </IconButton>
              </div>
              <SwitchButton
                ref={(el) => {
                  if (el) switchRefs.current.set(p.id, el);
                  else switchRefs.current.delete(p.id);
                }}
                label={`Enable ${p.name}`}
                checked={p.enabled}
                disabled={toggle.isPending}
                onChange={(enabled) => handleToggle(p, enabled)}
              />
            </div>

            {statusLine && (
              <p className={`mt-1 pl-8 text-[0.75rem] break-words ${statusTone}`}>{statusLine}</p>
            )}
            {usageLine && (
              <p
                className={`${statusLine ? "mt-0.5" : "mt-1"} pl-8 text-[0.75rem] text-muted tabular-nums`}
              >
                {usageLine}
              </p>
            )}

            {pendingDisable && (
              <div
                role="alert"
                onKeyDown={(e) => {
                  if (e.key === "Escape") {
                    e.stopPropagation();
                    cancelDisable(p.id);
                  }
                }}
                className="mt-2.5 space-y-2.5 rounded-lg border border-warn/40 bg-warn/8 px-3 py-2.5 text-[0.84rem] text-fg-soft"
              >
                <div className="flex items-start gap-2">
                  <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-warn" />
                  <span className="min-w-0 flex-1 break-words">
                    {impactMessage("Disabling", p.name, pendingDisable)}
                  </span>
                </div>
                <div className="flex flex-wrap items-center gap-2 pl-6">
                  <button
                    type="button"
                    disabled={toggle.isPending}
                    onClick={() => {
                      setConfirmDisable(null);
                      pendingFocusRef.current = { kind: "switch", id: p.id };
                      toggle.mutate({ p, enabled: false }, { onSuccess: markSaved });
                    }}
                    className="inline-flex h-8 pointer-coarse:min-h-11 items-center rounded-lg border border-line-strong bg-surface px-2.5 text-xs font-medium text-fg hover:bg-raised disabled:opacity-60"
                  >
                    Disable anyway
                  </button>
                  <button
                    ref={disableCancelRef}
                    type="button"
                    onClick={() => cancelDisable(p.id)}
                    className="h-8 pointer-coarse:min-h-11 rounded-lg px-2.5 text-xs font-medium text-muted hover:bg-raised hover:text-fg"
                  >
                    Cancel
                  </button>
                </div>
              </div>
            )}

            {editing === p.id && (
              <ProviderEditor
                key={p.id}
                api={api}
                types={types}
                instances={instances}
                encryptionAvailable={encryptionAvailable}
                instance={p}
                setupOptions={setupOptions}
                onSaved={() => {
                  markSaved();
                  setEditing(null);
                }}
                onDeleted={() => {
                  markDeleted();
                  pendingFocusRef.current = { kind: "add" };
                  setEditing(null);
                }}
                onCancel={() => setEditing(null)}
              />
            )}
          </div>
        );
      })}
      {editing === "new" ? (
        <div className="py-3">
          <ProviderEditor
            api={api}
            types={types}
            instances={instances}
            encryptionAvailable={encryptionAvailable}
            setupOptions={setupOptions}
            onSaved={() => {
              markSaved();
              setEditing(null);
            }}
            onDeleted={() => setEditing(null)}
            onCancel={() => setEditing(null)}
          />
        </div>
      ) : (
        <div className="py-3">
          <button
            ref={addBtnRef}
            type="button"
            onClick={() => {
              setConfirmDisable(null);
              setEditing("new");
            }}
            className="inline-flex h-9 pointer-coarse:min-h-11 items-center gap-2 rounded-lg px-2 text-sm font-medium text-fg-soft hover:bg-raised hover:text-fg"
          >
            <Plus aria-hidden className="size-4" /> Add provider
          </button>
        </div>
      )}
    </Section>
  );
}

function formatUsageLine(usage?: ProviderUsageStats): string {
  const w = usage?.days30;
  if (!w || w.requests <= 0) return "";
  const fmt = (n: number) => n.toLocaleString();
  const parts = [
    `${fmt(w.requests)} ${w.requests === 1 ? "request" : "requests"}`,
    w.errors > 0 ? `${fmt(w.errors)} ${w.errors === 1 ? "error" : "errors"}` : "",
    w.avgLatencyMs ? `${fmt(w.avgLatencyMs)} ms avg` : "",
  ].filter(Boolean);
  return `${parts.join(" · ")} (30 days)`;
}

function rowSubtitle(p: ProviderInstance): { text: string; mono?: boolean; tone?: "warn" } | null {
  if (p.secretError) {
    return { text: "Key unreadable — enter it again", tone: "warn" };
  }
  if (
    (p.type === "searxng" || p.type === "nominatim") &&
    typeof p.config.url === "string" &&
    p.config.url
  ) {
    return { text: p.config.url, mono: true };
  }
  if (secretKind(p.type) === "required" && !p.hasSecrets) {
    return { text: "API key missing", tone: "warn" };
  }
  if (p.type === "marginalia" && !p.hasSecrets) {
    return { text: "Shared public key (1 req / 5 s)" };
  }
  return null;
}

function StatusDot({
  state,
  fallback,
  hasUsage,
}: {
  state: ProviderState;
  fallback: boolean;
  hasUsage: boolean;
}) {
  const base = STATE_STYLE[state] ?? STATE_STYLE.unknown;
  const label =
    state === "unknown"
      ? hasUsage
        ? "No searches since restart"
        : fallback
          ? "Not needed yet"
          : base.label
      : base.label;
  return (
    <span title={label} className="grid size-5 shrink-0 place-items-center">
      <span aria-hidden className={`size-2.5 rounded-full ${base.dot}`} />
      <span className="sr-only">{label}</span>
    </span>
  );
}

function IconButton(props: {
  label: string;
  onClick: () => void;
  disabled?: boolean;
  expanded?: boolean;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      aria-label={props.label}
      title={props.label}
      aria-expanded={props.expanded}
      disabled={props.disabled}
      onClick={props.onClick}
      className="grid size-8 place-items-center rounded-lg text-muted hover:bg-raised hover:text-fg disabled:opacity-30 disabled:hover:bg-transparent pointer-coarse:size-11"
    >
      {props.children}
    </button>
  );
}

// ---- editor ----

type KeyDraft = { mode: "keep" } | { mode: "replace"; value: string } | { mode: "clear" };

type Draft = {
  type: string;
  name: string;
  enabled: boolean;
  useMode: ProviderUseMode;
  config: Record<string, unknown>;
  key: KeyDraft;
};

function toInput(d: Draft, enabled: boolean): ProviderInput {
  const input: ProviderInput = {
    type: d.type,
    name: d.name.trim(),
    enabled,
    useMode: d.useMode,
    config: d.config,
  };
  if (d.key.mode === "clear") {
    input.secrets = {};
  } else if (d.key.mode === "replace") {
    const trimmed = d.key.value.trim();
    if (trimmed) {
      input.secrets = { apiKey: trimmed };
    }
  }
  return input;
}

function ProviderEditor({
  api,
  types,
  instances,
  encryptionAvailable,
  instance,
  setupOptions,
  onSaved,
  onDeleted,
  onCancel,
}: {
  api: ProvidersApi;
  types: ProviderType[];
  instances: ProviderInstance[];
  encryptionAvailable: boolean;
  instance?: ProviderInstance;
  setupOptions?: ProvidersSetupOptions;
  onSaved: () => void;
  onDeleted: () => void;
  onCancel: () => void;
}) {
  const typeGroupName = useId();
  const [draft, setDraft] = useState<Draft>(() => {
    if (instance) {
      return {
        type: instance.type,
        name: instance.name,
        enabled: instance.enabled,
        useMode: instance.useMode || "always",
        config: { ...instance.config },
        key: { mode: "keep" },
      };
    }
    const preferred = instances.length === 0 ? types.find((t) => t.type === "searxng") : undefined;
    const first = preferred ?? types[0];
    const type = first?.type ?? "searxng";
    return {
      type,
      name: first?.name ?? "",
      enabled: true,
      useMode: defaultUseModeForNew(type, instances, types),
      config: newConfig(type, types, setupOptions),
      key: { mode: "keep" },
    };
  });
  const [confirmDelete, setConfirmDelete] = useState(false);
  const deleteTriggerRef = useRef<HTMLButtonElement | null>(null);
  const deleteCancelRef = useRef<HTMLButtonElement | null>(null);
  const restoreDeleteFocusRef = useRef(false);

  useEffect(() => {
    if (confirmDelete) {
      deleteCancelRef.current?.focus();
    } else if (restoreDeleteFocusRef.current) {
      restoreDeleteFocusRef.current = false;
      deleteTriggerRef.current?.focus();
    }
  }, [confirmDelete]);

  const effectiveEnabled = instance ? instance.enabled : draft.enabled;
  const save = useProviderMutation(
    api.queryKey,
    (d: Draft) =>
      instance
        ? api.update(instance.id, toInput(d, instance.enabled))
        : api.create(toInput(d, d.enabled)),
    onSaved,
  );
  const remove = useProviderMutation(api.queryKey, () => api.remove(instance!.id), onDeleted);
  const test = useMutation<ProviderTestResult, Error, Draft>({
    mutationFn: (d) => api.test({ ...toInput(d, effectiveEnabled), id: instance?.id }),
  });

  const typeInfo = types.find((t) => t.type === draft.type);
  const secrets = secretKind(draft.type);
  const hasStoredKey = !!instance?.hasSecrets || !!instance?.secretError;
  const hasUsableStoredKey = !!instance?.hasSecrets && !instance?.secretError;
  const canStoreSecret = encryptionAvailable || secrets === "none";
  const wantsToSaveSecret = draft.key.mode === "replace" && draft.key.value.trim().length > 0;
  const saveBlockedByEncryption =
    !encryptionAvailable &&
    (secrets === "required" || (secrets === "optional" && wantsToSaveSecret));
  const testBlockedByEncryption =
    !encryptionAvailable && secrets === "required" && !hasUsableStoredKey;

  const setConfig = (k: string, v: unknown) => {
    test.reset();
    save.reset();
    setDraft((d) => {
      const next = { ...d.config };
      if (v === undefined) delete next[k];
      else next[k] = v;
      return { ...d, config: next };
    });
  };

  function selectType(nextType: string) {
    test.reset();
    save.reset();
    const prevTypeInfo = types.find((t) => t.type === draft.type);
    const nextTypeInfo = types.find((t) => t.type === nextType);
    const keepName = draft.name.trim() !== "" && draft.name.trim() !== prevTypeInfo?.name;
    setDraft({
      ...draft,
      type: nextType,
      name: keepName ? draft.name : (nextTypeInfo?.name ?? nextType),
      useMode: defaultUseModeForNew(nextType, instances, types),
      config: newConfig(nextType, types, setupOptions),
      key: { mode: "keep" },
    });
  }

  const otherEnabledWeb = instances.filter(
    (p) => p.id !== instance?.id && p.enabled && !p.secretError && supportsWeb(p, types),
  );
  const otherAlwaysWeb = otherEnabledWeb.some((p) => !isFallback(p.useMode));
  const otherFallbackWebNames = otherEnabledWeb
    .filter((p) => isFallback(p.useMode))
    .map((p) => p.name);
  const draftServesWeb =
    !typeInfo || servedVerticals(draft.type, draft.config, types).includes("web");
  const activeFallbackNames = [
    ...(effectiveEnabled && draftServesWeb
      ? [draft.name.trim() || typeInfo?.name || "this provider"]
      : []),
    ...otherFallbackWebNames,
  ];
  const fallbackDirectNote =
    isFallback(draft.useMode) && draftServesWeb && !otherAlwaysWeb && activeFallbackNames.length > 0
      ? ` No always-on web provider will remain enabled, so every web search will go to ${formatList(activeFallbackNames)}.`
      : "";
  // Unchecking Web has the same impact as disabling the instance (see webRemovalImpact).
  const webTabRemoved =
    instance && !draftServesWeb ? webRemovalImpact(instance, instances, types) : null;
  const webTabRemovedNote = !webTabRemoved
    ? undefined
    : webTabRemoved.kind === "none_left"
      ? "No web provider will remain, so searches won't return web results."
      : `No always-on web provider will remain, so every web search will go to ${formatList(webTabRemoved.names)}.`;

  const usingMarginaliaPublic =
    draft.type === "marginalia" &&
    (draft.key.mode === "clear" ||
      (!hasStoredKey && !(draft.key.mode === "replace" && draft.key.value.trim())));

  const testCostHint =
    draft.type === "brave" || draft.type === "mojeek"
      ? "Testing uses one API request."
      : usingMarginaliaPublic
        ? "Testing uses the shared public key's 1 req / 5 s limit."
        : null;

  // Setup asks for a test of exactly this form before adding; a failed test
  // still allows "Add anyway" (the server may come up later).
  const needsTest = !!setupOptions?.requireTest && !test.data;
  const submitLabel = instance
    ? test.data && !test.data.ok && setupOptions?.requireTest
      ? "Save anyway"
      : "Save"
    : test.data && !test.data.ok && setupOptions?.requireTest
      ? "Add anyway"
      : "Add provider";
  const deleteImpact = instance ? webRemovalImpact(instance, instances, types) : null;
  const error = save.error ?? remove.error;

  function cancelDelete() {
    restoreDeleteFocusRef.current = true;
    setConfirmDelete(false);
  }

  return (
    <form
      className="-mx-4 mt-3 space-y-4 bg-raised/60 px-4 py-4 sm:mx-0 sm:rounded-xl sm:border sm:border-line sm:bg-bg sm:p-4"
      onSubmit={(e) => {
        e.preventDefault();
        if (needsTest) test.mutate(draft);
        else save.mutate(draft);
      }}
    >
      {!instance && types.length > 1 && (
        <fieldset>
          <legend className="mb-2 block text-sm text-fg-soft">Provider</legend>
          <div className="grid gap-1.5 sm:grid-cols-2">
            {types.map((t) => {
              const selected = draft.type === t.type;
              return (
                <label
                  key={t.type}
                  className={[
                    "flex cursor-pointer items-start gap-2.5 rounded-lg border px-3 py-2.5 text-left transition-colors pointer-coarse:min-h-11",
                    "has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-link",
                    selected
                      ? "border-fg bg-surface text-fg"
                      : "border-line bg-surface/60 text-fg-soft hover:border-line-strong hover:text-fg",
                  ].join(" ")}
                >
                  <input
                    type="radio"
                    name={typeGroupName}
                    value={t.type}
                    checked={selected}
                    onChange={() => selectType(t.type)}
                    className="mt-1 shrink-0 accent-fg"
                  />
                  <span className="min-w-0">
                    <span className="block text-sm font-medium text-fg">{t.name}</span>
                    <span className="block text-[0.78rem] leading-snug text-muted">
                      {t.description}
                    </span>
                  </span>
                </label>
              );
            })}
          </div>
        </fieldset>
      )}

      {typeInfo && (
        <div className="space-y-1.5 border-y border-line py-2.5 text-[0.8rem]">
          {instance && <p className="pb-1 text-fg-soft">{typeInfo.description}</p>}
          <dl className="grid grid-cols-[4.5rem_1fr] gap-x-3 gap-y-1.5">
            {/* Types with a tab choice list their tabs in the Tabs field instead. */}
            {!hasTabChoice(typeInfo.type) && (
              <>
                <dt className="font-medium text-fg-soft">Verticals</dt>
                <dd className="min-w-0 text-muted">{formatVerticals(typeInfo.verticals)}</dd>
              </>
            )}
            {typeInfo.pricingNote && (
              <>
                <dt className="font-medium text-fg-soft">Cost</dt>
                <dd className="min-w-0 text-muted">{typeInfo.pricingNote}</dd>
              </>
            )}
            <dt className="font-medium text-fg-soft">Privacy</dt>
            <dd className="min-w-0 text-muted">{privacyLine(typeInfo)}</dd>
          </dl>
        </div>
      )}

      {!encryptionAvailable && secrets === "required" && (
        <Notice>
          <code className="font-mono">ZE_SECRET_KEY</code> isn't set on the server, so API keys
          can't be stored. Set it (e.g. <code className="font-mono">openssl rand -base64 32</code>)
          and restart.
        </Notice>
      )}
      {!encryptionAvailable && secrets === "optional" && (
        <Notice>
          <code className="font-mono">ZE_SECRET_KEY</code> isn't set on the server, so dedicated API
          keys can't be stored. Marginalia still works with the shared public key.
        </Notice>
      )}
      {instance?.secretError && (
        <Notice>
          The stored API key can't be decrypted (did{" "}
          <code className="font-mono">ZE_SECRET_KEY</code> change?). Enter it again.
        </Notice>
      )}

      <Field label="Name">
        {(id) => (
          <input
            id={id}
            required
            maxLength={64}
            value={draft.name}
            onChange={(e) => {
              save.reset();
              setDraft({ ...draft, name: e.target.value });
            }}
            className={inputCls}
          />
        )}
      </Field>

      {(draft.type === "searxng" || draft.type === "nominatim") && (
        <Field
          label="Instance URL"
          hint={
            draft.type === "nominatim"
              ? "Address of your self-hosted Nominatim server (no public geocoder is used by default). Use the internal address if both run on the same Docker network."
              : "Use the internal address if both run on the same Docker network."
          }
        >
          {(id) => (
            <input
              id={id}
              required
              type="url"
              inputMode="url"
              placeholder={
                draft.type === "nominatim" ? "http://nominatim:8080" : "https://searx.example.com"
              }
              value={typeof draft.config.url === "string" ? draft.config.url : ""}
              onChange={(e) => setConfig("url", e.target.value)}
              className={`${inputCls} font-mono`}
            />
          )}
        </Field>
      )}

      {secrets !== "none" && (
        <ApiKeyField
          kind={secrets}
          hasStored={hasStoredKey}
          hasUsableStored={hasUsableStoredKey}
          keyDraft={draft.key}
          disabled={!canStoreSecret}
          keyUrl={typeInfo?.keyUrl}
          onChange={(nextKey) => {
            test.reset();
            save.reset();
            setDraft((d) => ({ ...d, key: nextKey }));
          }}
        />
      )}

      {hasTabChoice(draft.type) && typeInfo && (
        <TabsField
          supported={typeInfo.verticals}
          selected={servedVerticals(draft.type, draft.config, types)}
          warning={webTabRemovedNote}
          onChange={(next) => setConfig("verticals", next)}
        />
      )}

      {!isKnownType(draft.type) && (
        <JsonConfigField
          config={draft.config}
          onChange={(c) => {
            test.reset();
            save.reset();
            setDraft({ ...draft, config: c });
          }}
        />
      )}

      <div className="border-t border-line">
        <Switch
          label="Fallback only"
          description={`Asked only when your other providers fail or find nothing. Useful for paid APIs.${fallbackDirectNote}`}
          checked={isFallback(draft.useMode)}
          onChange={(v) => {
            test.reset();
            save.reset();
            setDraft((d) => ({ ...d, useMode: v ? "fallback" : "always" }));
          }}
        />
        {!instance && (
          <Switch
            label="Enabled"
            checked={draft.enabled}
            onChange={(v) => setDraft((d) => ({ ...d, enabled: v }))}
          />
        )}
      </div>

      {isKnownType(draft.type) && (
        <AdvancedFields
          key={draft.type}
          type={draft.type}
          config={draft.config}
          publicKeyMode={usingMarginaliaPublic}
          set={setConfig}
        />
      )}

      {test.data && (
        <div
          role="status"
          className={`rounded-lg border px-3 py-2.5 text-sm ${test.data.ok ? "border-ok/30 text-fg" : "border-danger/30 text-fg"}`}
        >
          <div className="flex items-center gap-2 font-medium">
            {test.data.ok ? (
              <CheckCircle2 aria-hidden className="size-4 text-ok" />
            ) : (
              <XCircle aria-hidden className="size-4 text-danger" />
            )}
            {test.data.message}
            {test.data.latencyMs > 0 && (
              <span className="font-normal text-muted">· {test.data.latencyMs} ms</span>
            )}
          </div>
          {test.data.details && (
            <ul className="mt-1 space-y-0.5 pl-6 text-[0.82rem] text-muted">
              {test.data.details.map((d) => (
                <li key={d}>{d}</li>
              ))}
            </ul>
          )}
        </div>
      )}
      {test.isError && <p className="text-sm text-danger">Test failed: {test.error.message}</p>}
      {error && (
        <p role="alert" className="text-sm text-danger">
          {error instanceof ApiError ? error.message : "Something went wrong."}
        </p>
      )}

      <div className="space-y-2 pt-1">
        <div className="flex flex-wrap items-center gap-2">
          {!needsTest && (
            <button
              type="submit"
              disabled={save.isPending || saveBlockedByEncryption}
              className={primaryBtn}
            >
              {save.isPending && <Loader2 aria-hidden className="size-4 animate-spin" />}
              {submitLabel}
            </button>
          )}
          <button
            // While a test is required it is the primary action, and Enter runs it.
            type={needsTest ? "submit" : "button"}
            onClick={needsTest ? undefined : () => test.mutate(draft)}
            disabled={test.isPending || testBlockedByEncryption}
            className={needsTest ? primaryBtn : secondaryBtn}
          >
            {test.isPending ? (
              <Loader2 aria-hidden className="size-4 animate-spin" />
            ) : (
              <PlugZap aria-hidden className="size-4" />
            )}
            Test connection
          </button>
          <button type="button" onClick={onCancel} className={ghostBtn}>
            Cancel
          </button>
          {instance && (
            <button
              ref={deleteTriggerRef}
              type="button"
              onClick={() => setConfirmDelete(true)}
              disabled={remove.isPending || confirmDelete}
              className="ml-auto h-9 pointer-coarse:min-h-11 rounded-lg px-3 text-sm font-medium text-danger hover:bg-danger/10 disabled:opacity-40"
            >
              Delete
            </button>
          )}
        </div>
        {needsTest && !test.isPending && (
          <p className="text-[0.76rem] text-muted">
            Test the connection before {instance ? "saving" : "adding"}.
          </p>
        )}
        {testCostHint && <p className="text-[0.76rem] text-muted">{testCostHint}</p>}
      </div>

      {instance && confirmDelete && (
        <div
          role="alert"
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              e.stopPropagation();
              cancelDelete();
            }
          }}
          className="space-y-2.5 rounded-lg border border-danger/40 bg-danger/8 px-3 py-2.5 text-[0.84rem] text-fg-soft"
        >
          <div className="flex items-start gap-2">
            <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-danger" />
            <span className="min-w-0 flex-1 break-words">
              {deleteImpact
                ? impactMessage("Deleting", instance.name, deleteImpact)
                : `Delete ${instance.name}? This removes its configuration and stored key.`}
            </span>
          </div>
          <div className="flex flex-wrap items-center gap-2 pl-6">
            <button
              type="button"
              disabled={remove.isPending}
              onClick={() => remove.mutate(undefined)}
              className="inline-flex h-8 pointer-coarse:min-h-11 items-center gap-1.5 rounded-lg border border-danger/50 bg-surface px-2.5 text-xs font-medium text-danger hover:bg-danger/10 disabled:opacity-60"
            >
              {remove.isPending && <Loader2 aria-hidden className="size-3.5 animate-spin" />}
              Delete {instance.name}
            </button>
            <button
              ref={deleteCancelRef}
              type="button"
              onClick={cancelDelete}
              className="h-8 pointer-coarse:min-h-11 rounded-lg px-2.5 text-xs font-medium text-muted hover:bg-raised hover:text-fg"
            >
              Cancel
            </button>
          </div>
        </div>
      )}
    </form>
  );
}

function ApiKeyField({
  kind,
  hasStored,
  hasUsableStored,
  keyDraft,
  disabled,
  keyUrl,
  onChange,
}: {
  kind: Exclude<SecretKind, "none">;
  hasStored: boolean;
  hasUsableStored: boolean;
  keyDraft: KeyDraft;
  disabled: boolean;
  keyUrl?: string;
  onChange: (next: KeyDraft) => void;
}) {
  const id = useId();
  const clearing = keyDraft.mode === "clear" && hasStored && kind === "optional";
  const inputValue = keyDraft.mode === "replace" ? keyDraft.value : "";
  const placeholder =
    hasUsableStored && keyDraft.mode === "keep"
      ? "Stored. Type to replace"
      : kind === "optional"
        ? "Optional (uses shared public key)"
        : "Enter API key";

  return (
    <div>
      <label htmlFor={id} className="mb-1.5 flex items-center gap-1.5 text-sm text-fg-soft">
        <KeyRound aria-hidden className="size-3.5" />
        {kind === "optional" ? "API key (optional)" : "API key"}
      </label>
      <div className="flex flex-col gap-2 sm:flex-row">
        <input
          id={id}
          type="password"
          autoComplete="off"
          required={kind === "required" && !hasUsableStored}
          disabled={disabled}
          placeholder={placeholder}
          value={inputValue}
          onChange={(e) => {
            const v = e.target.value;
            // Empty input always reverts to keeping any stored key; clearing requires the explicit button.
            onChange(v === "" ? { mode: "keep" } : { mode: "replace", value: v });
          }}
          className={`${inputCls} min-w-0 font-mono disabled:opacity-60`}
        />
        {kind === "optional" && hasStored && !clearing && (
          <button
            type="button"
            onClick={() => onChange({ mode: "clear" })}
            className="h-10 pointer-coarse:min-h-11 shrink-0 rounded-lg px-3 text-sm font-medium text-danger hover:bg-danger/10"
          >
            Use public key
          </button>
        )}
        {clearing && (
          <button
            type="button"
            onClick={() => onChange({ mode: "keep" })}
            className="h-10 pointer-coarse:min-h-11 shrink-0 rounded-lg border border-line-strong px-3 text-sm font-medium text-fg hover:bg-raised"
          >
            Keep stored key
          </button>
        )}
      </div>
      <p className="mt-1 text-[0.78rem] text-muted">
        {clearing
          ? "The stored key will be removed when you save; searches will use the shared public key."
          : kind === "optional"
            ? "Leave empty for the shared public key (1 req / 5 s). Encrypted on the server; never sent back to the browser."
            : "Encrypted on the server; never sent back to the browser."}
        {keyUrl && (
          <>
            {" "}
            <a
              href={keyUrl}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-0.5 text-link hover:underline"
            >
              Get a key
              <ExternalLink aria-hidden className="size-3" />
            </a>
          </>
        )}
      </p>
    </div>
  );
}

function AdvancedFields({
  type,
  config,
  publicKeyMode,
  set,
}: {
  type: string;
  config: Record<string, unknown>;
  publicKeyMode: boolean;
  set: (k: string, v: unknown) => void;
}) {
  const bounds = ADVANCED_BOUNDS.get(type) ?? ADVANCED_BOUNDS.get("searxng")!;
  const [open, setOpen] = useState(
    () => typeof config.timeoutMs === "number" || typeof config.maxConcurrent === "number",
  );
  const num = (k: string) => (typeof config[k] === "number" ? String(config[k]) : "");
  const setNum = (k: string, v: string) => set(k, v === "" ? undefined : Number(v));

  return (
    <details open={open} onToggle={(e) => setOpen(e.currentTarget.open)} className="group">
      <summary className="flex cursor-pointer list-none items-center gap-1.5 text-sm text-fg-soft hover:text-fg pointer-coarse:min-h-11">
        <ChevronDown
          aria-hidden
          className="size-4 text-muted transition-transform group-open:rotate-180"
        />
        Advanced
      </summary>
      <div className="mt-3 grid gap-4 sm:grid-cols-2">
        <Field
          label="Timeout (ms)"
          hint={`${bounds.timeoutMin}–${bounds.timeoutMax}, default ${bounds.timeoutDefault}`}
        >
          {(id) => (
            <input
              id={id}
              type="number"
              min={bounds.timeoutMin}
              max={bounds.timeoutMax}
              step={500}
              placeholder={String(bounds.timeoutDefault)}
              value={num("timeoutMs")}
              onChange={(e) => setNum("timeoutMs", e.target.value)}
              className={inputCls}
            />
          )}
        </Field>
        <Field
          label="Max concurrent requests"
          hint={
            publicKeyMode
              ? "Capped at 1 while using the shared public key."
              : `${bounds.maxConcMin}–${bounds.maxConcMax}, default ${bounds.maxConcDefault}. Keep it low to respect rate limits.`
          }
        >
          {(id) => (
            <input
              id={id}
              type="number"
              min={bounds.maxConcMin}
              max={bounds.maxConcMax}
              disabled={publicKeyMode}
              placeholder={publicKeyMode ? "1" : String(bounds.maxConcDefault)}
              value={publicKeyMode ? "" : num("maxConcurrent")}
              onChange={(e) => setNum("maxConcurrent", e.target.value)}
              className={`${inputCls} disabled:opacity-60`}
            />
          )}
        </Field>
      </div>
    </details>
  );
}

function TabsField({
  supported,
  selected,
  warning,
  onChange,
}: {
  supported: string[];
  selected: string[];
  warning?: string;
  onChange: (next: string[]) => void;
}) {
  const hintId = useId();
  return (
    <fieldset aria-describedby={hintId}>
      <legend className="mb-1.5 block text-sm text-fg-soft">Tabs</legend>
      <div className="flex flex-wrap gap-1.5">
        {supported.map((v) => {
          const checked = selected.includes(v);
          // Keep at least one tab: an instance serving nothing is just disabled.
          const last = checked && selected.length === 1;
          return (
            <label
              key={v}
              className={[
                "inline-flex h-9 cursor-pointer items-center gap-2 rounded-lg border px-3 text-sm transition-colors pointer-coarse:min-h-11",
                "has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-link has-[:disabled]:cursor-default",
                checked
                  ? "border-fg bg-surface text-fg"
                  : "border-line bg-surface/60 text-fg-soft hover:border-line-strong hover:text-fg",
              ].join(" ")}
            >
              <input
                type="checkbox"
                checked={checked}
                disabled={last}
                onChange={(e) =>
                  onChange(
                    supported.filter((s) => (s === v ? e.target.checked : selected.includes(s))),
                  )
                }
                className="shrink-0 accent-fg"
              />
              {verticalLabel(v)}
            </label>
          );
        })}
      </div>
      <p id={hintId} className="mt-1 text-[0.78rem] text-muted">
        Each tab sends its own searches to the API and is billed separately. At least one tab is
        required.
      </p>
      {warning && (
        <p className="mt-1.5 flex items-start gap-1.5 text-[0.78rem] text-warn">
          <TriangleAlert aria-hidden className="mt-0.5 size-3.5 shrink-0" />
          <span className="min-w-0">{warning}</span>
        </p>
      )}
    </fieldset>
  );
}

function Notice({ children }: { children: ReactNode }) {
  return (
    <p className="flex items-start gap-2 rounded-lg border border-warn/40 bg-warn/8 px-3 py-2.5 text-[0.84rem] text-fg-soft">
      <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-warn" />
      <span className="min-w-0 break-words">{children}</span>
    </p>
  );
}

function JsonConfigField({
  config,
  onChange,
}: {
  config: Record<string, unknown>;
  onChange: (c: Record<string, unknown>) => void;
}) {
  const [text, setText] = useState(() => JSON.stringify(config, null, 2));
  const [invalid, setInvalid] = useState(false);
  return (
    <Field label="Configuration (JSON)">
      {(id) => (
        <textarea
          id={id}
          rows={6}
          value={text}
          aria-invalid={invalid}
          onChange={(e) => {
            setText(e.target.value);
            try {
              onChange(JSON.parse(e.target.value) as Record<string, unknown>);
              setInvalid(false);
            } catch {
              setInvalid(true);
            }
          }}
          className={`${inputCls} h-auto py-2 font-mono aria-[invalid=true]:border-danger`}
        />
      )}
    </Field>
  );
}

function Field({
  label,
  hint,
  children,
}: {
  label: string;
  hint?: string;
  children: (id: string) => ReactNode;
}) {
  const id = useId();
  return (
    <div>
      <label htmlFor={id} className="mb-1.5 block text-sm text-fg-soft">
        {label}
      </label>
      {children(id)}
      {hint && <p className="mt-1 text-[0.78rem] text-muted">{hint}</p>}
    </div>
  );
}

const inputCls =
  "h-10 pointer-coarse:min-h-11 w-full rounded-lg border border-line bg-surface px-3 text-base sm:text-sm text-fg placeholder:text-muted focus-visible:border-link";
const primaryBtn =
  "inline-flex h-9 pointer-coarse:min-h-11 items-center gap-2 rounded-lg bg-action px-3.5 text-sm font-medium text-on-action disabled:opacity-60";
const secondaryBtn =
  "inline-flex h-9 pointer-coarse:min-h-11 items-center gap-2 rounded-lg border border-line-strong px-3 text-sm font-medium text-fg hover:bg-raised disabled:opacity-60";
const ghostBtn =
  "h-9 pointer-coarse:min-h-11 rounded-lg px-3 text-sm font-medium text-muted hover:bg-raised hover:text-fg";
