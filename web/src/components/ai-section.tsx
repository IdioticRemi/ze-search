import { Autocomplete } from "@base-ui/react/autocomplete";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, KeyRound, Loader2, Search as SearchIcon, TriangleAlert } from "lucide-react";
import { useEffect, useId, useState, type FormEvent, type ReactNode } from "react";
import type { AIConfig, AIConfigInput, AIModelsRequest, AIModelsResponse } from "../gen/api";
import { aiConfigQuery, aiStatusQuery } from "../lib/ai";
import { ApiError, discoverAIModels, getAIConfig, putAIConfig } from "../lib/api";
import { useAuthSession } from "../lib/auth";
import { prefsQuery, useUpdatePrefs } from "../lib/queries";
import { Switch } from "./controls";
import { Section } from "./settings-section";

const inputCls =
  "h-10 pointer-coarse:min-h-11 w-full rounded-lg border border-line bg-bg px-3 text-base sm:text-sm text-fg placeholder:text-muted focus-visible:border-link disabled:opacity-60";

export type AIAdminApi = {
  queryKey: readonly string[];
  get: () => Promise<AIConfig>;
  put: (c: AIConfigInput) => Promise<AIConfig>;
  discover: (r: AIModelsRequest) => Promise<AIModelsResponse>;
};

const DEFAULT_AI_API: AIAdminApi = {
  queryKey: aiConfigQuery.queryKey,
  get: getAIConfig,
  put: putAIConfig,
  discover: discoverAIModels,
};

/** Installation-level AI service configuration (used in `/manage` and none-mode Settings). */
export function AIAdminSection({
  api = DEFAULT_AI_API,
  description = "Answers grounded on search results, from any OpenAI-compatible API (OpenAI, OpenRouter, Ollama, LiteLLM…). Translations get Polite, Casual and Explain buttons, which send the phrase, its translation and the two languages to it.",
  embedded = false,
  onDirtyChange,
}: {
  api?: AIAdminApi;
  description?: string;
  embedded?: boolean;
  /** Reports unsaved edits (first-run setup warns before moving on). */
  onDirtyChange?: (dirty: boolean) => void;
}) {
  const { data: cfg, isError } = useQuery({
    queryKey: api.queryKey,
    queryFn: api.get,
    staleTime: 5 * 60_000,
  });
  return (
    <Section id="ai" title="AI answers" description={description} embedded={embedded}>
      {isError && <p className="py-4 text-sm text-danger">Couldn't load AI settings.</p>}
      {cfg && <AIForm cfg={cfg} api={api} onDirtyChange={onDirtyChange} />}
    </Section>
  );
}

export function AISection() {
  const { session, keyMode } = useAuthSession();
  const noneMode = session?.authMode === "none";
  const { data: cfg, isError: cfgErr } = useQuery({ ...aiConfigQuery, enabled: noneMode });
  const { data: status, isError: statusErr } = useQuery({ ...aiStatusQuery, enabled: keyMode });
  const prefsQ = useQuery(prefsQuery);
  const prefs = prefsQ.data;
  const updatePrefs = useUpdatePrefs();

  return (
    <Section
      id="ai"
      title="AI answers"
      description="Answers grounded on your search results. Only your question and the top results' titles, URLs and snippets are sent to the installation's configured AI service, and only when an answer is requested. On a translation, Polite, Casual and Explain send the phrase, its translation and the two languages, and only when you press one."
    >
      {noneMode && cfgErr && <p className="py-4 text-sm text-danger">Couldn't load AI settings.</p>}
      {noneMode && cfg && <AIForm cfg={cfg} api={DEFAULT_AI_API} />}
      {keyMode && (
        <div className="py-3 text-sm text-fg-soft">
          {statusErr ? (
            <span className="text-danger">Couldn't check AI availability.</span>
          ) : status ? (
            status.enabled ? (
              <span>
                AI answers are enabled on this installation
                {status.readPages ? " (with optional “Go deeper” page reading)." : "."}
              </span>
            ) : (
              <span className="text-muted">
                AI answers are not currently enabled by the installation administrator.
              </span>
            )
          ) : (
            <span className="text-muted">Checking availability…</span>
          )}
        </div>
      )}
      <div className="py-3">
        <div className="flex flex-wrap items-baseline justify-between gap-2">
          <h3 className="text-sm font-medium text-fg">Automatic answers</h3>
          <span
            role="status"
            className={`text-[0.8rem] ${updatePrefs.isError ? "text-danger" : "text-muted"}`}
          >
            {updatePrefs.isPending
              ? "Saving…"
              : updatePrefs.isError
                ? "Couldn't save."
                : updatePrefs.isSuccess
                  ? "Saved"
                  : "Saves automatically"}
          </span>
        </div>
        {prefs ? (
          <Switch
            label="Answer questions automatically"
            description="Searches ending with “?” get an AI answer above the results. Otherwise, use “Ask AI” on the results page or the !ai bang."
            checked={prefs.aiOnQuestion}
            onChange={(v) => updatePrefs.mutate({ aiOnQuestion: v })}
          />
        ) : (
          <p className="py-3 text-sm text-muted">
            {prefsQ.isError ? "Couldn't load preferences." : "Loading…"}
          </p>
        )}
      </div>
    </Section>
  );
}

function AIForm({
  cfg,
  api,
  onDirtyChange,
}: {
  cfg: AIConfig;
  api: AIAdminApi;
  onDirtyChange?: (dirty: boolean) => void;
}) {
  const qc = useQueryClient();
  const ids = { base: useId(), key: useId(), model: useId(), tokens: useId() };
  const [baseUrl, setBaseUrl] = useState(cfg.baseUrl);
  const [model, setModel] = useState(cfg.model);
  const [maxTokens, setMaxTokens] = useState(cfg.maxTokens ? String(cfg.maxTokens) : "");
  const [enabled, setEnabled] = useState(cfg.enabled);
  const [readPages, setReadPages] = useState(cfg.readPages);
  // undefined = keep stored key; "" = remove; anything else = replace.
  const [apiKey, setApiKey] = useState<string | undefined>(undefined);

  const save = useMutation({
    mutationFn: (input: AIConfigInput) => api.put(input),
    onSuccess: (next) => {
      qc.setQueryData(api.queryKey, next);
      qc.removeQueries({ queryKey: ["ai", "answer"] });
      void qc.invalidateQueries({ queryKey: aiStatusQuery.queryKey });
      setApiKey(undefined);
    },
  });
  const discover = useMutation({
    mutationFn: () => api.discover({ baseUrl, ...(apiKey !== undefined ? { apiKey } : {}) }),
  });
  const models = discover.data?.models ?? [];

  function onSubmit(e: FormEvent) {
    e.preventDefault();
    save.mutate({
      enabled,
      baseUrl,
      model,
      maxTokens: maxTokens ? Number(maxTokens) : 0,
      readPages,
      ...(apiKey !== undefined ? { apiKey } : {}),
    });
  }

  const keyPlaceholder = cfg.hasApiKey ? "Stored. Type to replace" : "Optional API key";
  const dirty =
    baseUrl !== cfg.baseUrl ||
    model !== cfg.model ||
    enabled !== cfg.enabled ||
    readPages !== cfg.readPages ||
    (maxTokens ? Number(maxTokens) : 0) !== cfg.maxTokens ||
    apiKey !== undefined;
  useEffect(() => {
    onDirtyChange?.(dirty);
  }, [dirty, onDirtyChange]);
  useEffect(() => () => onDirtyChange?.(false), [onDirtyChange]);

  return (
    <form onSubmit={onSubmit} className="space-y-4 py-4">
      {!cfg.encryptionAvailable && (
        <Notice>
          <code className="font-mono">ZE_SECRET_KEY</code> isn't set on the server, so API keys
          can't be stored. Set it (e.g. <code className="font-mono">openssl rand -base64 32</code>)
          and restart. Keyless endpoints such as a local Ollama work without it.
        </Notice>
      )}
      {cfg.apiKeyError && (
        <Notice>
          The stored API key can't be decrypted (did{" "}
          <code className="font-mono">ZE_SECRET_KEY</code> change?). Enter it again.
        </Notice>
      )}

      <div>
        <label htmlFor={ids.base} className="mb-1.5 block text-sm text-fg-soft">
          Endpoint URL
        </label>
        <input
          id={ids.base}
          type="url"
          inputMode="url"
          placeholder="https://api.openai.com/v1"
          value={baseUrl}
          onChange={(e) => setBaseUrl(e.target.value)}
          className={`${inputCls} min-w-0 font-mono`}
        />
        <p className="mt-1 text-[0.78rem] text-muted">
          The OpenAI-compatible base URL, usually ending in /v1.
        </p>
      </div>

      <div>
        <label htmlFor={ids.key} className="mb-1.5 flex items-center gap-1.5 text-sm text-fg-soft">
          <KeyRound aria-hidden className="size-3.5" /> API key
        </label>
        <div className="flex flex-col gap-2 sm:flex-row">
          <input
            id={ids.key}
            type="password"
            autoComplete="off"
            disabled={!cfg.encryptionAvailable}
            placeholder={keyPlaceholder}
            value={apiKey ?? ""}
            onChange={(e) => setApiKey(e.target.value)}
            className={`${inputCls} min-w-0 font-mono`}
          />
          {cfg.hasApiKey && apiKey === undefined && (
            <button
              type="button"
              onClick={() => setApiKey("")}
              className="h-10 pointer-coarse:min-h-11 shrink-0 rounded-lg px-3 text-sm font-medium text-danger hover:bg-danger/10"
            >
              Remove
            </button>
          )}
        </div>
        <p className="mt-1 text-[0.78rem] text-muted">
          {apiKey === "" && cfg.hasApiKey
            ? "The stored key will be removed when you save."
            : "Optional for keyless endpoints. Encrypted on the server with ZE_SECRET_KEY; never sent back to the browser."}
        </p>
      </div>

      <div>
        <label htmlFor={ids.model} className="mb-1.5 block text-sm text-fg-soft">
          Model
        </label>
        <div className="flex flex-col items-start gap-2 sm:flex-row">
          <ModelField id={ids.model} value={model} onChange={setModel} models={models} />
          <button
            type="button"
            onClick={() => discover.mutate()}
            disabled={!baseUrl || discover.isPending}
            className="inline-flex h-10 pointer-coarse:min-h-11 shrink-0 items-center gap-1.5 rounded-lg border border-line-strong px-3 text-sm font-medium text-fg hover:bg-raised disabled:opacity-50"
          >
            {discover.isPending ? (
              <Loader2 aria-hidden className="size-4 animate-spin" />
            ) : (
              <SearchIcon aria-hidden className="size-4" />
            )}
            Find models
          </button>
        </div>
        <p aria-live="polite" className="mt-1 text-[0.78rem] text-muted">
          {discover.isError ? (
            <span className="text-danger">
              {discover.error instanceof ApiError
                ? discover.error.message
                : "Couldn't list models."}
            </span>
          ) : discover.data ? (
            <span className="text-ok">
              <CheckCircle2 aria-hidden className="inline size-3.5" /> Connected: {models.length}{" "}
              models. Choose a model from the list or enter its name.
            </span>
          ) : (
            "“Find models” also checks the endpoint and key."
          )}
        </p>
      </div>

      <div className="max-w-[12rem]">
        <label htmlFor={ids.tokens} className="mb-1.5 block text-sm text-fg-soft">
          Max answer tokens
        </label>
        <input
          id={ids.tokens}
          type="number"
          min={0}
          max={32000}
          placeholder="Default"
          value={maxTokens}
          onChange={(e) => setMaxTokens(e.target.value)}
          className={inputCls}
        />
      </div>

      <div className="border-t border-line">
        <Switch
          label="Enable AI answers"
          description={!model || !baseUrl ? "Set an endpoint and a model first." : undefined}
          checked={enabled}
          onChange={(v) => setEnabled(v)}
        />
        <Switch
          label="Read pages for deeper answers"
          description="Adds a “Go deeper” button to AI answers. When you press it, your server downloads the top 3 result pages and sends relevant passages to your AI endpoint. Those sites see your server's address, not your browser's."
          checked={readPages}
          onChange={(v) => setReadPages(v)}
        />
      </div>

      <div className="flex items-center gap-3">
        <button
          type="submit"
          disabled={!dirty || save.isPending}
          className="inline-flex h-9 pointer-coarse:min-h-11 items-center gap-2 rounded-lg bg-action px-3.5 text-sm font-medium text-on-action disabled:opacity-50"
        >
          {save.isPending && <Loader2 aria-hidden className="size-4 animate-spin" />}
          Save
        </button>
        <span aria-live="polite" className="text-sm">
          {save.isError ? (
            <span className="text-danger">
              {save.error instanceof ApiError ? save.error.message : "Couldn't save."}
            </span>
          ) : save.isSuccess && !dirty ? (
            <span className="text-ok">Saved</span>
          ) : null}
        </span>
      </div>
    </form>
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

/** Free-text model input with a themed, filterable list of discovered models. */
function ModelField({
  id,
  value,
  onChange,
  models,
}: {
  id: string;
  value: string;
  onChange: (v: string) => void;
  models: string[];
}) {
  return (
    <Autocomplete.Root
      items={models}
      value={value}
      onValueChange={(v) => onChange(v)}
      openOnInputClick
    >
      <Autocomplete.Input
        id={id}
        placeholder="e.g. gpt-4o-mini"
        autoCapitalize="off"
        autoCorrect="off"
        spellCheck={false}
        className={`${inputCls} min-w-0 font-mono`}
      />
      <Autocomplete.Portal>
        <Autocomplete.Positioner sideOffset={6} className="z-50 outline-none">
          <Autocomplete.Popup className="w-[var(--anchor-width)] max-w-[var(--available-width)] overflow-hidden rounded-xl border border-line-strong bg-surface p-1 text-fg shadow-[var(--ze-shadow-lg)]">
            <Autocomplete.Empty>
              <div className="px-2 py-2.5 text-sm text-muted">
                {models.length === 0
                  ? "Use “Find models” to list the endpoint's models."
                  : "No matching models."}
              </div>
            </Autocomplete.Empty>
            <Autocomplete.List className="max-h-[min(18rem,var(--available-height))] overflow-y-auto overscroll-contain outline-none">
              {(m: string) => (
                <Autocomplete.Item
                  key={m}
                  value={m}
                  className="pointer-coarse:min-h-11 cursor-pointer truncate rounded-lg px-2 py-2 font-mono text-[0.84rem] text-fg-soft outline-none select-none data-highlighted:bg-hover data-highlighted:text-fg"
                >
                  {m}
                </Autocomplete.Item>
              )}
            </Autocomplete.List>
          </Autocomplete.Popup>
        </Autocomplete.Positioner>
      </Autocomplete.Portal>
    </Autocomplete.Root>
  );
}
