import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Loader2 } from "lucide-react";
import { useEffect, useRef } from "react";
import type { JapaneseProblem, JapaneseSettingsInput, JapaneseStatus } from "../gen/api";
import { invalidateResults } from "../lib/ai";
import { getJapaneseSettings, putJapaneseSettings } from "../lib/api";
import { Switch } from "./controls";
import { JMdictCredit } from "./japanese-card";
import { SaveStatus, Section } from "./settings-section";

export type JapaneseApi = {
  queryKey: readonly string[];
  get: () => Promise<JapaneseStatus>;
  put: (s: JapaneseSettingsInput) => Promise<JapaneseStatus>;
};

const DEFAULT_API: JapaneseApi = {
  queryKey: ["japanese-settings"],
  get: getJapaneseSettings,
  put: putJapaneseSettings,
};

const PROBLEMS: Record<JapaneseProblem, string> = {
  network: "Couldn't download the dictionary from GitHub.",
  invalid: "The downloaded dictionary was damaged or not what was expected, so it wasn't used.",
  storage:
    "Couldn't store the dictionary. Check the free space and permissions of the data folder.",
};

/** Installation-wide Japanese dictionary: Settings (none) and /manage (key). */
export function JapaneseSection({ api = DEFAULT_API }: { api?: JapaneseApi }) {
  const qc = useQueryClient();
  const { data, isPending, isError } = useQuery({
    queryKey: api.queryKey,
    queryFn: api.get,
    refetchInterval: (q) => (q.state.data?.updating ? 1000 : false),
  });
  const save = useMutation({
    mutationFn: api.put,
    onSuccess: (next) => qc.setQueryData(api.queryKey, next),
  });
  // Lookups made before the dictionary was there found nothing.
  const installed = data?.installed;
  useEffect(() => {
    void qc.invalidateQueries({ queryKey: ["japanese"] });
  }, [qc, installed]);
  // It also decides which searches are held back.
  const before = useRef(installed);
  useEffect(() => {
    if (before.current !== undefined && installed !== before.current) invalidateResults(qc);
    before.current = installed;
  }, [qc, installed]);

  const busy = save.isPending || !!data?.updating;

  return (
    <Section
      id="japanese"
      title="Japanese dictionary"
      description="Shows Japanese words and set phrases above the results, for searches like “arigatou”, “good morning in japanese” or a word in kanji."
      status={
        <SaveStatus
          state={save.status}
          savedAt={save.submittedAt}
          onRetry={() => save.variables && save.mutate(save.variables)}
        />
      }
    >
      {isPending && <p className="py-4 text-sm text-muted">Loading…</p>}
      {isError && !data && (
        <p className="py-4 text-sm text-danger">Couldn't load the dictionary settings.</p>
      )}
      {data && (
        <>
          <Switch
            label="Look up Japanese words"
            checked={save.isPending ? save.variables.enabled : data.enabled}
            disabled={save.isPending}
            description="Downloads two dictionaries of about 12 MB each from GitHub, one for words and one for readings above kanji. They take 29 MB of disk space, and the first is updated about once a month. GitHub sees this server's address. Lookups stay on this server. Clear requests that it can answer, like “cat in japanese”, aren't sent to your search providers. A word on its own is still searched as well. Showing readings takes about 100 MB of memory, until five minutes after the last use. Turning this off deletes both dictionaries."
            onChange={(enabled) => save.mutate({ enabled })}
          />
          {data.enabled && (
            <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-2 py-3 text-sm">
              <div role="status" className="min-w-0 flex-1 basis-60">
                <State status={data} />
              </div>
              {(data.installed || data.problem || data.readingsProblem || !data.updating) && (
                // Not disabled while busy: that would drop the keyboard focus.
                <button
                  type="button"
                  aria-disabled={busy}
                  onClick={() => !busy && save.mutate({ enabled: true })}
                  className="inline-flex h-9 items-center rounded-lg border border-line-strong px-3 font-medium text-fg hover:bg-raised aria-disabled:opacity-50 pointer-coarse:min-h-11"
                >
                  {(data.problem || data.readingsProblem) && !data.updating
                    ? "Try again"
                    : "Check for updates"}
                </button>
              )}
            </div>
          )}
          <p className="py-3 text-[0.82rem] text-muted">
            Words and meanings: <JMdictCredit />. Japanese and English only. Readings:{" "}
            <a
              href="https://github.com/ikawaha/kagome-dict/blob/main/ipa/NOTICE.txt"
              rel="noreferrer"
              className="underline underline-offset-2 hover:text-fg"
            >
              mecab-ipadic
            </a>
            , by way of kagome.
          </p>
        </>
      )}
    </Section>
  );
}

function State({ status: s }: { status: JapaneseStatus }) {
  return (
    <>
      {s.problem && !s.updating && <p className="text-danger">{PROBLEMS[s.problem]}</p>}
      {s.updating && (
        <p className="flex items-center gap-1.5 text-fg-soft">
          <Loader2 aria-hidden className="size-3.5 shrink-0 animate-spin" />
          {s.installed ? "Checking for updates…" : "Downloading the dictionary…"}
        </p>
      )}
      {s.installed && (
        <p className="text-muted">
          {s.problem && "Lookups keep using the previous copy. "}
          {(s.words ?? 0).toLocaleString("en")} words, dictionary of {s.date}.
        </p>
      )}
      {s.readingsProblem && !s.updating && (
        <p className="text-danger">Readings above kanji: {PROBLEMS[s.readingsProblem]}</p>
      )}
    </>
  );
}
