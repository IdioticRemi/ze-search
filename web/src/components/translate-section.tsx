import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Loader2 } from "lucide-react";
import { useId, useState } from "react";
import type { TranslateConfig, TranslateConfigInput, TranslateTestResult } from "../gen/api";
import { invalidateResults } from "../lib/ai";
import { ApiError, getTranslateConfig, putTranslateConfig, testTranslateService } from "../lib/api";
import { Switch } from "./controls";
import { Section } from "./settings-section";

export type TranslateApi = {
  queryKey: readonly string[];
  get: () => Promise<TranslateConfig>;
  put: (c: TranslateConfigInput) => Promise<TranslateConfig>;
  test: (url: string) => Promise<TranslateTestResult>;
};

const DEFAULT_API: TranslateApi = {
  queryKey: ["translate-settings"],
  get: getTranslateConfig,
  put: putTranslateConfig,
  test: testTranslateService,
};

const buttonCls =
  "inline-flex h-10 items-center gap-1.5 rounded-lg px-3.5 text-sm font-medium aria-disabled:opacity-50 pointer-coarse:min-h-11";

/** Installation-wide translation service: Settings (none) and /manage (key). */
export function TranslateSection({ api = DEFAULT_API }: { api?: TranslateApi }) {
  const { data, isPending } = useQuery({ queryKey: api.queryKey, queryFn: api.get });
  return (
    <Section
      id="translate"
      title="Translation"
      description="Translates phrases above the results, with a service that you run yourself, such as MTranServer."
    >
      {data ? (
        <Form config={data} api={api} />
      ) : (
        <p className={`py-4 text-sm ${isPending ? "text-muted" : "text-danger"}`}>
          {isPending ? "Loading…" : "Couldn't load the translation settings."}
        </p>
      )}
    </Section>
  );
}

function Form({ config, api }: { config: TranslateConfig; api: TranslateApi }) {
  const qc = useQueryClient();
  const id = useId();
  const [url, setUrl] = useState(config.url);
  const [enabled, setEnabled] = useState(config.enabled);
  const test = useMutation({ mutationFn: api.test });
  const save = useMutation({
    mutationFn: api.put,
    onSuccess: (next) => {
      setUrl(next.url);
      setEnabled(next.enabled);
      qc.setQueryData(api.queryKey, next);
      // What is searched and what is translated may have changed.
      qc.removeQueries({ queryKey: ["translate"] });
      invalidateResults(qc);
    },
  });
  const failed = save.error ?? test.error;
  const dirty = url.trim() !== config.url || enabled !== config.enabled;
  const edit = () => {
    save.reset();
    test.reset();
  };
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        if (!save.isPending) save.mutate({ enabled, url: url.trim() });
      }}
    >
      <Switch
        label="Translate phrases"
        checked={enabled}
        onChange={(v) => {
          setEnabled(v);
          edit();
        }}
        description="Clear requests, like “translate see you soon to japanese” or a sentence “in french”, are only translated. They go to the service below and not to your search providers, suggestions or AI, and “Search the web” is one press away. With AI answers enabled, pressing Polite, Casual or Explain sends the phrase and its translation to your AI endpoint. When it isn't clear, the search runs as usual with a Translate button."
      />
      <div className="py-3">
        <label htmlFor={id} className="text-[0.95rem] text-fg">
          Service address
        </label>
        <p id={`${id}-d`} className="mt-0.5 mb-2 text-[0.82rem] leading-relaxed text-muted">
          Any service with the DeepLX API works. Phrases are sent to this address, so use one that
          you run.
        </p>
        <div className="flex flex-wrap gap-2">
          <input
            id={id}
            type="url"
            inputMode="url"
            autoComplete="off"
            spellCheck={false}
            aria-describedby={`${id}-d`}
            placeholder="http://mtranserver:8989"
            value={url}
            onChange={(e) => {
              setUrl(e.target.value);
              edit();
            }}
            className="h-10 min-w-0 flex-1 basis-60 rounded-lg border border-line bg-bg px-3 text-base text-fg placeholder:text-muted focus-visible:border-link sm:text-sm pointer-coarse:min-h-11"
          />
          <button
            type="button"
            aria-disabled={test.isPending || !url.trim()}
            onClick={() => {
              if (!test.isPending && url.trim()) test.mutate(url.trim());
            }}
            className={`${buttonCls} border border-line-strong text-fg hover:bg-raised`}
          >
            {test.isPending && <Loader2 aria-hidden className="size-3.5 animate-spin" />}
            Test
          </button>
          <button
            type="submit"
            aria-disabled={save.isPending || !dirty}
            className={`${buttonCls} bg-fg text-bg hover:opacity-90`}
          >
            Save
          </button>
        </div>
        <div role="status" className="mt-2 text-sm [overflow-wrap:anywhere] empty:hidden">
          {failed ? (
            <p className="text-danger">
              {failed instanceof ApiError ? failed.message : "Something went wrong. Try again."}
            </p>
          ) : test.isPending ? (
            <p className="text-muted">Testing. The first time can take a minute.</p>
          ) : test.data ? (
            test.data.ok ? (
              <p className="text-ok">
                Works in both directions: <span lang="ja">{test.data.sample}</span> (
                {test.data.tookMs} ms)
              </p>
            ) : (
              <p className="text-danger">{test.data.message}</p>
            )
          ) : save.isSuccess ? (
            <p className="text-ok">Saved</p>
          ) : null}
        </div>
      </div>
      <p className="py-3 text-[0.82rem] leading-relaxed text-muted">
        While you type, suggestions stop once the text starts with “translate”, “traduire”,
        “vertaal” or “übersetze” and a space. For “good morning in japanese” the ending comes too
        late: what you typed before it may already have gone to your suggestion provider.
      </p>
    </form>
  );
}
