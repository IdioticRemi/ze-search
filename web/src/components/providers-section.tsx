import { invalidateResults } from "../lib/ai";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowDown,
  ArrowUp,
  CheckCircle2,
  ChevronDown,
  Loader2,
  Plus,
  PlugZap,
  XCircle,
} from "lucide-react";
import { useId, useState, type ReactNode } from "react";
import type {
  ProviderInput,
  ProviderInstance,
  ProvidersResponse,
  ProviderState,
  ProviderTestResult,
  ProviderType,
} from "../gen/api";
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
import { Select } from "./select";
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

function useProviderMutation<T>(
  queryKey: readonly string[],
  fn: (v: T) => Promise<ProvidersResponse>,
) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: (data) => {
      qc.setQueryData(queryKey, data);
      // Provider changes invalidate cached result pages.
      invalidateResults(qc);
      void qc.invalidateQueries({ queryKey: ["verticals"] });
    },
  });
}

export function ProvidersSection({ api = DEFAULT_API }: { api?: ProvidersApi }) {
  const { data, isPending, isError } = useQuery({
    queryKey: api.queryKey,
    queryFn: api.list,
    refetchInterval: 30_000,
  });
  const [editing, setEditing] = useState<number | "new" | null>(null);
  const reorder = useProviderMutation(api.queryKey, api.reorder);
  const toggle = useProviderMutation(
    api.queryKey,
    ({ p, enabled }: { p: ProviderInstance; enabled: boolean }) =>
      api.update(p.id, { type: p.type, name: p.name, config: p.config, enabled }),
  );

  const instances = data?.instances ?? [];
  const types = data?.types ?? [];

  function move(i: number, dir: -1 | 1) {
    const ids = instances.map((p) => p.id);
    [ids[i], ids[i + dir]] = [ids[i + dir], ids[i]];
    reorder.mutate(ids);
  }

  const status =
    reorder.isPending || toggle.isPending ? (
      <span className="inline-flex items-center gap-1 text-muted">
        <Loader2 aria-hidden className="size-3.5 animate-spin" /> Saving…
      </span>
    ) : reorder.isError || toggle.isError ? (
      <span className="text-danger">Couldn't save.</span>
    ) : null;

  return (
    <Section
      id="providers"
      title="Providers"
      description="Where results come from. Results are merged in this order."
      status={status}
    >
      {isPending && <p className="py-4 text-sm text-muted">Loading…</p>}
      {isError && <p className="py-4 text-sm text-danger">Couldn't load providers.</p>}
      {data && instances.length === 0 && editing !== "new" && (
        <p className="py-4 text-sm text-muted">No providers yet. Add one to start searching.</p>
      )}
      {instances.map((p, i) => (
        <div key={p.id} className="py-3">
          <div className="flex flex-wrap items-center gap-3">
            <StatusDot state={p.status.state} />
            <div className="min-w-0 flex-1">
              <div className="flex items-baseline gap-2">
                <span className="min-w-0 truncate font-medium text-fg">{p.name}</span>
                {/* The name matters more than the type on a narrow row. */}
                <span className="hidden shrink-0 text-[0.75rem] text-muted sm:inline">
                  {types.find((t) => t.type === p.type)?.name ?? p.type}
                </span>
              </div>
              <div className="truncate font-mono text-[0.75rem] text-muted">
                {typeof p.config.url === "string" ? p.config.url : ""}
              </div>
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
                    disabled={i === 0}
                    onClick={() => move(i, -1)}
                  >
                    <ArrowUp aria-hidden className="size-4" />
                  </IconButton>
                  <IconButton
                    label={`Move ${p.name} down`}
                    disabled={i === instances.length - 1}
                    onClick={() => move(i, 1)}
                  >
                    <ArrowDown aria-hidden className="size-4" />
                  </IconButton>
                </>
              )}
              <IconButton
                label={editing === p.id ? `Close ${p.name} settings` : `Edit ${p.name}`}
                expanded={editing === p.id}
                onClick={() => setEditing(editing === p.id ? null : p.id)}
              >
                <ChevronDown
                  aria-hidden
                  className={`size-4 transition-transform ${editing === p.id ? "rotate-180" : ""}`}
                />
              </IconButton>
            </div>
            <SwitchButton
              label={`Enable ${p.name}`}
              checked={p.enabled}
              onChange={(enabled) => toggle.mutate({ p, enabled })}
            />
          </div>
          {(p.status.latencyMs || p.status.checkedAt || p.status.message) && (
            <p className="mt-1 pl-8 text-[0.75rem] break-words text-muted">
              {[
                p.status.latencyMs ? `${p.status.latencyMs} ms` : "",
                p.status.checkedAt ? `Checked ${formatPublished(p.status.checkedAt)}` : "",
                p.status.message,
              ]
                .filter(Boolean)
                .join(" · ")}
            </p>
          )}
          {editing === p.id && (
            <ProviderEditor
              key={p.id}
              api={api}
              types={types}
              instance={p}
              onDone={() => setEditing(null)}
            />
          )}
        </div>
      ))}
      {editing === "new" ? (
        <div className="py-3">
          <ProviderEditor api={api} types={types} onDone={() => setEditing(null)} />
        </div>
      ) : (
        <div className="py-3">
          <button
            type="button"
            onClick={() => setEditing("new")}
            className="inline-flex h-9 pointer-coarse:min-h-11 items-center gap-2 rounded-lg px-2 text-sm font-medium text-fg-soft hover:bg-raised hover:text-fg"
          >
            <Plus aria-hidden className="size-4" /> Add provider
          </button>
        </div>
      )}
    </Section>
  );
}

function StatusDot({ state }: { state: ProviderState }) {
  const s = STATE_STYLE[state] ?? STATE_STYLE.unknown;
  return (
    <span title={s.label} className="grid size-5 shrink-0 place-items-center">
      <span aria-hidden className={`size-2.5 rounded-full ${s.dot}`} />
      <span className="sr-only">{s.label}</span>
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

type Draft = { type: string; name: string; enabled: boolean; config: Record<string, unknown> };

function toInput(d: Draft): ProviderInput {
  return { type: d.type, name: d.name.trim(), enabled: d.enabled, config: d.config };
}

function ProviderEditor({
  api,
  types,
  instance,
  onDone,
}: {
  api: ProvidersApi;
  types: ProviderType[];
  instance?: ProviderInstance;
  onDone: () => void;
}) {
  const [draft, setDraft] = useState<Draft>(() =>
    instance
      ? {
          type: instance.type,
          name: instance.name,
          enabled: instance.enabled,
          config: { ...instance.config },
        }
      : {
          type: types[0]?.type ?? "searxng",
          name: types[0]?.name ?? "",
          enabled: true,
          config: {},
        },
  );
  const [confirmDelete, setConfirmDelete] = useState(false);
  const save = useProviderMutation(api.queryKey, (d: Draft) =>
    instance ? api.update(instance.id, toInput(d)) : api.create(toInput(d)),
  );
  const remove = useProviderMutation(api.queryKey, () => api.remove(instance!.id));
  const test = useMutation<ProviderTestResult, Error, Draft>({
    mutationFn: (d) => api.test({ ...toInput(d), id: instance?.id }),
  });
  const typeInfo = types.find((t) => t.type === draft.type);
  const setConfig = (k: string, v: unknown) => {
    test.reset();
    setDraft((d) => ({ ...d, config: { ...d.config, [k]: v } }));
  };
  const error = save.error ?? remove.error;

  return (
    <form
      className="mt-3 space-y-4 rounded-xl border border-line bg-bg p-4"
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate(draft, { onSuccess: onDone });
      }}
    >
      {!instance && types.length > 1 && (
        <Field label="Type">
          {(id) => (
            <Select
              id={id}
              value={draft.type}
              onChange={(value) => setDraft({ ...draft, type: value, config: {} })}
              items={types.map((t) => ({ value: t.type, label: t.name }))}
              triggerClassName="w-full"
            />
          )}
        </Field>
      )}
      {typeInfo && <p className="text-[0.82rem] text-muted">{typeInfo.description}</p>}
      <Field label="Name">
        {(id) => (
          <input
            id={id}
            required
            maxLength={64}
            value={draft.name}
            onChange={(e) => setDraft({ ...draft, name: e.target.value })}
            className={inputCls}
          />
        )}
      </Field>

      {draft.type === "searxng" ? (
        <SearxngFields config={draft.config} set={setConfig} />
      ) : (
        <JsonConfigField
          config={draft.config}
          onChange={(c) => setDraft({ ...draft, config: c })}
        />
      )}

      {!instance && (
        <Switch
          label="Enabled"
          checked={draft.enabled}
          onChange={(v) => setDraft({ ...draft, enabled: v })}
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

      <div className="flex flex-wrap items-center gap-2 pt-1">
        <button type="submit" disabled={save.isPending} className={primaryBtn}>
          {save.isPending && <Loader2 aria-hidden className="size-4 animate-spin" />}
          {instance ? "Save" : "Add provider"}
        </button>
        <button
          type="button"
          onClick={() => test.mutate(draft)}
          disabled={test.isPending}
          className={secondaryBtn}
        >
          {test.isPending ? (
            <Loader2 aria-hidden className="size-4 animate-spin" />
          ) : (
            <PlugZap aria-hidden className="size-4" />
          )}
          Test connection
        </button>
        <button type="button" onClick={onDone} className={ghostBtn}>
          Cancel
        </button>
        {instance && (
          <button
            type="button"
            onClick={() =>
              confirmDelete
                ? remove.mutate(undefined, { onSuccess: onDone })
                : setConfirmDelete(true)
            }
            onBlur={() => setConfirmDelete(false)}
            disabled={remove.isPending}
            className="ml-auto h-9 pointer-coarse:min-h-11 rounded-lg px-3 text-sm font-medium text-danger hover:bg-danger/10"
          >
            {confirmDelete ? "Click again to delete" : "Delete"}
          </button>
        )}
      </div>
    </form>
  );
}

function SearxngFields({
  config,
  set,
}: {
  config: Record<string, unknown>;
  set: (k: string, v: unknown) => void;
}) {
  const num = (k: string) => (typeof config[k] === "number" ? String(config[k]) : "");
  const setNum = (k: string, v: string) => set(k, v === "" ? undefined : Number(v));
  return (
    <>
      <Field
        label="Instance URL"
        hint="Use the internal address if both run on the same Docker network."
      >
        {(id) => (
          <input
            id={id}
            required
            type="url"
            inputMode="url"
            placeholder="https://searx.example.com"
            value={typeof config.url === "string" ? config.url : ""}
            onChange={(e) => set("url", e.target.value)}
            className={`${inputCls} font-mono`}
          />
        )}
      </Field>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="Timeout (ms)" hint="1000–30000, default 8000">
          {(id) => (
            <input
              id={id}
              type="number"
              min={1000}
              max={30000}
              step={500}
              placeholder="8000"
              value={num("timeoutMs")}
              onChange={(e) => setNum("timeoutMs", e.target.value)}
              className={inputCls}
            />
          )}
        </Field>
        <Field
          label="Max concurrent requests"
          hint="1–16, default 4. Keep it low to be kind to the instance."
        >
          {(id) => (
            <input
              id={id}
              type="number"
              min={1}
              max={16}
              placeholder="4"
              value={num("maxConcurrent")}
              onChange={(e) => setNum("maxConcurrent", e.target.value)}
              className={inputCls}
            />
          )}
        </Field>
      </div>
    </>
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
  "inline-flex h-9 pointer-coarse:min-h-11 items-center gap-2 rounded-lg bg-fg px-3.5 text-sm font-medium text-bg disabled:opacity-60";
const secondaryBtn =
  "inline-flex h-9 pointer-coarse:min-h-11 items-center gap-2 rounded-lg border border-line-strong px-3 text-sm font-medium text-fg hover:bg-raised disabled:opacity-60";
const ghostBtn =
  "h-9 pointer-coarse:min-h-11 rounded-lg px-3 text-sm font-medium text-muted hover:bg-raised hover:text-fg";
