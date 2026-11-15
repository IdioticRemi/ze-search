import { invalidateResults } from "../lib/ai";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Check,
  Circle,
  Copy,
  Loader2,
  Monitor,
  Moon,
  Sun,
  Trash2,
  TriangleAlert,
} from "lucide-react";
import { useEffect, useState, type FormEvent } from "react";
import { Segmented, SelectRow, Switch } from "../components/controls";
import { AISection } from "../components/ai-section";
import { BackLink } from "../components/chrome";
import { BangsSection } from "../components/bangs-section";
import { ProvidersSection } from "../components/providers-section";
import { Section } from "../components/settings-section";
import type { Prefs } from "../gen/api";
import { ApiError, createDomainRule, deleteDomainRule, listDomainRules } from "../lib/api";
import {
  setDensity,
  setTheme,
  useDensity,
  useTheme,
  type Density,
  type Theme,
} from "../lib/device";
import { DEFAULT_PREFS, prefsQuery, useUpdatePrefs } from "../lib/queries";

const SECTIONS = [
  { id: "appearance", label: "Appearance" },
  { id: "search", label: "Search" },
  { id: "providers", label: "Providers" },
  { id: "ai", label: "AI answers" },
  { id: "domains", label: "Blocked sites" },
  { id: "bangs", label: "Bangs" },
  { id: "browser", label: "Browser setup" },
];

const LANGUAGES = [
  { value: "auto", label: "Automatic" },
  { value: "all", label: "All languages" },
  { value: "en", label: "English" },
  { value: "fr", label: "Français" },
  { value: "nl", label: "Nederlands" },
  { value: "de", label: "Deutsch" },
  { value: "es", label: "Español" },
  { value: "it", label: "Italiano" },
  { value: "pt", label: "Português" },
  { value: "ja", label: "日本語" },
];

export function SettingsPage() {
  useEffect(() => {
    document.title = "Settings – ze-search";
  }, []);

  return (
    <div className="mx-auto max-w-[56rem] px-4 pt-4 pb-24 sm:px-6">
      <header className="mb-8 flex items-center gap-3">
        <BackLink label="Back" />
        <h1 className="text-xl font-semibold tracking-tight">Settings</h1>
      </header>

      {/* minmax(0,1fr) on mobile too: an implicit auto track grows to the widest
          control and pushes the whole page past the viewport. */}
      <div className="grid grid-cols-[minmax(0,1fr)] gap-10 md:grid-cols-[11rem_minmax(0,1fr)]">
        <nav aria-label="Settings sections" className="hidden md:block">
          <ul className="sticky top-6 space-y-0.5">
            {SECTIONS.map((s) => (
              <li key={s.id}>
                <a
                  href={`#${s.id}`}
                  // Scroll without pushing a history entry per section, so Back
                  // still leaves settings in one step.
                  onClick={(e) => {
                    e.preventDefault();
                    document.getElementById(s.id)?.scrollIntoView();
                  }}
                  className="block rounded-lg px-3 py-1.5 text-sm text-muted hover:bg-raised hover:text-fg"
                >
                  {s.label}
                </a>
              </li>
            ))}
          </ul>
        </nav>
        <div className="space-y-10">
          <AppearanceSection />
          <SearchSection />
          <ProvidersSection />
          <AISection />
          <DomainsSection />
          <BangsSection />
          <BrowserSection />
        </div>
      </div>
    </div>
  );
}

function AppearanceSection() {
  const theme = useTheme();
  const density = useDensity();
  return (
    <Section id="appearance" title="Appearance" description="Saved on this device only.">
      <Segmented<Theme>
        label="Theme"
        value={theme}
        onChange={setTheme}
        options={[
          { value: "system", label: "System", icon: <Monitor aria-hidden className="size-3.5" /> },
          { value: "light", label: "Light", icon: <Sun aria-hidden className="size-3.5" /> },
          { value: "dark", label: "Dark", icon: <Moon aria-hidden className="size-3.5" /> },
          {
            value: "black",
            label: "Black",
            icon: <Circle aria-hidden className="size-3.5 fill-current" />,
          },
        ]}
      />
      <Segmented<Density>
        label="Density"
        value={density}
        onChange={setDensity}
        options={[
          { value: "comfortable", label: "Comfortable" },
          { value: "compact", label: "Compact" },
        ]}
      />
    </Section>
  );
}

function SaveStatus({
  state,
  savedAt,
  onRetry,
}: {
  state: "idle" | "pending" | "success" | "error";
  savedAt: number;
  onRetry: () => void;
}) {
  // Hide "Saved" a moment after each successful save.
  const [hiddenAt, setHiddenAt] = useState(0);
  useEffect(() => {
    if (state !== "success") return;
    const t = setTimeout(() => setHiddenAt(savedAt), 1800);
    return () => clearTimeout(t);
  }, [state, savedAt]);
  const showSaved = hiddenAt !== savedAt;

  if (state === "pending")
    return (
      <span className="inline-flex items-center gap-1 text-muted">
        <Loader2 aria-hidden className="size-3.5 animate-spin" /> Saving…
      </span>
    );
  if (state === "error")
    return (
      <span className="inline-flex items-center gap-1.5 text-danger">
        <TriangleAlert aria-hidden className="size-3.5" /> Couldn't save.
        <button
          type="button"
          onClick={onRetry}
          className="font-medium underline underline-offset-2"
        >
          Retry
        </button>
      </span>
    );
  if (state === "success" && showSaved)
    return (
      <span className="inline-flex items-center gap-1 text-ok">
        <Check aria-hidden className="size-3.5" /> Saved
      </span>
    );
  return null;
}

function SearchSection() {
  const { data, isError } = useQuery(prefsQuery);
  const prefs = data ?? DEFAULT_PREFS;
  const mutation = useUpdatePrefs();
  const update = (patch: Partial<Prefs>) => mutation.mutate({ ...prefs, ...patch });

  // Never let edits made before the real values load overwrite them with defaults.
  if (!data) {
    return (
      <Section id="search" title="Search" description="Shared by all your devices.">
        <p className={`py-4 text-sm ${isError ? "text-danger" : "text-muted"}`}>
          {isError ? "Couldn't load preferences. Reload the page to try again." : "Loading…"}
        </p>
      </Section>
    );
  }

  return (
    <Section
      id="search"
      title="Search"
      description="Shared by all your devices."
      status={
        isError ? (
          <span className="text-danger">Couldn't load preferences.</span>
        ) : (
          <SaveStatus
            state={mutation.status}
            savedAt={mutation.submittedAt}
            onRetry={() => mutation.variables && mutation.mutate(mutation.variables)}
          />
        )
      }
    >
      <SelectRow
        label="Safe search"
        description="Also applies to images. Your server fetches images for you, so your browser never contacts image hosts."
        value={String(prefs.safeSearch)}
        onChange={(v) => update({ safeSearch: Number(v) })}
        options={[
          { value: "0", label: "Off" },
          { value: "1", label: "Moderate" },
          { value: "2", label: "Strict" },
        ]}
      />
      <SelectRow
        label="Results language"
        value={prefs.language}
        onChange={(v) => update({ language: v })}
        options={LANGUAGES}
      />
      <Switch
        label="Open results in a new tab"
        checked={prefs.openInNewTab}
        onChange={(v) => update({ openInNewTab: v })}
      />
      <Switch
        label="Show site icons"
        description="Icons are fetched by your server and cached; your browser never contacts the sites."
        checked={prefs.favicons}
        onChange={(v) => update({ favicons: v })}
      />
      <Switch
        label="Search suggestions"
        description="Unfinished queries are sent to your SearXNG autocomplete backend while you type."
        checked={prefs.suggestions}
        onChange={(v) => update({ suggestions: v })}
      />
    </Section>
  );
}

function DomainsSection() {
  const qc = useQueryClient();
  const { data: rules = [], isPending } = useQuery({
    queryKey: ["domain-rules"],
    queryFn: listDomainRules,
  });
  const [domain, setDomain] = useState("");
  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ["domain-rules"] });
    // Rules are applied server-side; cached result pages must refresh.
    invalidateResults(qc);
  };
  const add = useMutation({
    mutationFn: createDomainRule,
    onSuccess: () => {
      setDomain("");
      invalidate();
    },
  });
  const remove = useMutation({ mutationFn: deleteDomainRule, onSuccess: invalidate });

  function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (domain.trim()) add.mutate({ domain: domain.trim(), action: "block" });
  }

  return (
    <Section
      id="domains"
      title="Blocked sites"
      description="Results from these sites and their subdomains are hidden."
    >
      <form onSubmit={onSubmit} className="flex gap-2 py-4">
        <label htmlFor="block-domain" className="sr-only">
          Domain to block
        </label>
        <input
          id="block-domain"
          value={domain}
          onChange={(e) => {
            setDomain(e.target.value);
            add.reset();
          }}
          placeholder="example.com"
          autoCapitalize="off"
          autoCorrect="off"
          spellCheck={false}
          inputMode="url"
          aria-invalid={add.isError}
          aria-describedby={add.isError ? "block-domain-err" : undefined}
          className="h-10 min-w-0 flex-1 rounded-xl border border-line bg-bg px-3 text-sm text-fg outline-none placeholder:text-muted focus:border-muted aria-[invalid=true]:border-danger"
        />
        <button
          type="submit"
          disabled={add.isPending || !domain.trim()}
          className="h-10 rounded-xl bg-fg px-4 text-sm font-medium text-bg disabled:opacity-50"
        >
          Block
        </button>
      </form>
      {add.isError && (
        <p id="block-domain-err" className="-mt-2 pb-3 text-sm text-danger">
          {add.error instanceof ApiError ? add.error.message : "Couldn't add this domain."}
        </p>
      )}
      {!isPending && rules.length === 0 && (
        <p className="py-4 text-sm text-muted">No blocked sites yet.</p>
      )}
      {rules.map((r) => (
        <div key={r.id} className="flex items-center justify-between gap-4 py-2.5">
          <span className="truncate font-mono text-sm text-fg">{r.domain}</span>
          <button
            type="button"
            aria-label={`Unblock ${r.domain}`}
            onClick={() => remove.mutate(r.id)}
            className="grid size-8 shrink-0 place-items-center rounded-lg text-muted hover:bg-raised hover:text-danger"
          >
            <Trash2 aria-hidden className="size-4" />
          </button>
        </div>
      ))}
    </Section>
  );
}

function CopyField({ label, value }: { label: string; value: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="py-3">
      <div className="mb-1.5 text-sm text-fg-soft">{label}</div>
      <div className="flex gap-2">
        <code className="min-w-0 flex-1 truncate rounded-lg border border-line bg-bg px-3 py-2 font-mono text-[0.82rem] text-fg">
          {value}
        </code>
        <button
          type="button"
          aria-label={`Copy ${label}`}
          onClick={() => {
            void navigator.clipboard?.writeText(value).then(() => {
              setCopied(true);
              setTimeout(() => setCopied(false), 1500);
            });
          }}
          className="grid size-9 shrink-0 place-items-center rounded-lg border border-line text-muted hover:text-fg"
        >
          {copied ? (
            <Check aria-hidden className="size-4 text-ok" />
          ) : (
            <Copy aria-hidden className="size-4" />
          )}
        </button>
      </div>
    </div>
  );
}

function BrowserSection() {
  const origin = window.location.origin;
  return (
    <Section
      id="browser"
      title="Browser setup"
      description="Make ze-search your default search engine."
    >
      <CopyField label="Search URL" value={`${origin}/search?q=%s`} />
      <CopyField label="Suggestions URL (optional)" value={`${origin}/suggest?q=%s`} />
      <div className="space-y-4 py-4 text-sm leading-relaxed text-fg-soft">
        <div>
          <h3 className="font-medium text-fg">Helium, Chrome, Edge, Brave (desktop)</h3>
          <p>
            Open{" "}
            <code className="font-mono text-[0.82rem] break-all">
              chrome://settings/searchEngines
            </code>
            . ze-search may already be listed under “Inactive shortcuts”; activate it, or click{" "}
            <em>Add</em> next to “Site search” and paste the search URL. Then choose{" "}
            <em>Make default</em>.
          </p>
        </div>
        <div>
          <h3 className="font-medium text-fg">Waterfox / Firefox (Android)</h3>
          <p>
            Settings → Search → Default search engine → <em>Add search engine</em>. Name it
            “ze-search” and paste the search URL (use{" "}
            <code className="font-mono text-[0.82rem]">%s</code> as shown). Add the suggestions URL
            if offered, then select it as default.
          </p>
        </div>
        <div>
          <h3 className="font-medium text-fg">Firefox family (desktop)</h3>
          <p>
            While on this site, right-click the address bar and choose <em>Add “ze-search”</em>,
            then pick it in Settings → Search → Default search engine.
          </p>
        </div>
      </div>
    </Section>
  );
}
