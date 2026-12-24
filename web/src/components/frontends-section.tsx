import { useQuery } from "@tanstack/react-query";
import { Trash2 } from "lucide-react";
import { useRef, useState, type FormEvent } from "react";
import type { Frontend } from "../gen/api";
import { ApiError } from "../lib/api";
import { MAX_FRONTENDS, PRESETS } from "../lib/frontends";
import { prefsQuery, useUpdatePrefs } from "../lib/queries";
import { IconButton } from "./controls";
import { Select } from "./select";
import { SaveStatus, Section } from "./settings-section";

const OTHER = "other";
const field =
  "h-10 pointer-coarse:min-h-11 w-full min-w-0 rounded-xl border border-line bg-bg px-3 text-base sm:text-sm text-fg placeholder:text-muted focus-visible:border-link";

const label = (site: string) => PRESETS.find((p) => p.site === site)?.label ?? site;

export function FrontendsSection() {
  const { data: prefs, isError } = useQuery(prefsQuery);
  const save = useUpdatePrefs();
  const [last, setLast] = useState<Frontend[]>([]);
  const [picked, setPicked] = useState(PRESETS[0].site);
  const [domain, setDomain] = useState("");
  const [origin, setOrigin] = useState("");
  const list = useRef<HTMLUListElement>(null);
  const frontends = prefs?.frontends ?? [];
  const rejected =
    save.error instanceof ApiError && save.error.status === 400 ? save.error.message : null;

  // The picked site stays while it is being saved, so a refusal changes nothing.
  const free = PRESETS.filter(
    (p) =>
      !frontends.some((f) => f.site === p.site) ||
      (save.isPending && !!origin && p.site === picked),
  );
  const preset = picked === OTHER ? undefined : (free.find((p) => p.site === picked) ?? free[0]);

  function update(next: Frontend[], onSuccess?: () => void) {
    setLast(next);
    save.mutate({ frontends: next }, { onSuccess });
  }
  function add(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (save.isPending) return;
    // Keep showing the submitted site while it saves, or if it is refused.
    setPicked(preset?.site ?? OTHER);
    const site = preset?.site ?? domain.trim();
    const form = e.currentTarget;
    update([...frontends, { site, origin: origin.trim() }], () => {
      setDomain("");
      setOrigin("");
      // The form is about to hide; don't take focus from anywhere else.
      if (frontends.length + 1 >= MAX_FRONTENDS && form.contains(document.activeElement))
        document.getElementById("frontends")?.focus();
    });
  }
  function remove(i: number) {
    // The next row slides under this button; after the last row, step back.
    if (i === frontends.length - 1)
      (
        list.current?.children[i - 1]?.querySelector("button") ??
        document.getElementById("frontends")
      )?.focus();
    update(frontends.filter((_, j) => j !== i));
  }

  return (
    <Section
      id="frontends"
      title="Preferred front ends"
      description="Open links to a site somewhere else, such as YouTube in your own Invidious, on all your devices. Your browser rewrites the links; nothing is contacted until you open one."
      status={
        <SaveStatus
          state={rejected ? "idle" : save.status}
          savedAt={save.submittedAt}
          onRetry={() => save.mutate({ frontends: last })}
        />
      }
    >
      {!prefs ? (
        <p className={`py-4 text-sm ${isError ? "text-danger" : "text-muted"}`}>
          {isError ? "Couldn't load front ends. Reload the page to try again." : "Loading…"}
        </p>
      ) : (
        <>
          {frontends.length === 0 ? (
            <p className="py-4 text-sm text-muted">None. Links open on their own site.</p>
          ) : (
            <ul ref={list} aria-label="Front ends" className="py-2">
              {frontends.map((f, i) => (
                <li key={i} className="flex items-center gap-3 py-1.5">
                  <div className="min-w-0 flex-1 text-sm">
                    <p className="wrap-anywhere text-fg">{label(f.site)}</p>
                    <p className="font-mono text-[0.78rem] wrap-anywhere text-muted">{f.origin}</p>
                  </div>
                  <IconButton label={`Remove ${label(f.site)}`} onClick={() => remove(i)}>
                    <Trash2 aria-hidden className="size-4" />
                  </IconButton>
                </li>
              ))}
            </ul>
          )}
          {rejected && (
            <p role="alert" className="py-3 text-sm text-danger">
              Not saved: {rejected}.
            </p>
          )}
          {frontends.length >= MAX_FRONTENDS && !save.isPending ? (
            <p className="py-4 text-sm text-muted">
              That's the maximum of {MAX_FRONTENDS}. Remove one to add another.
            </p>
          ) : (
            <form onSubmit={add} aria-label="Add a front end" className="space-y-2 py-4">
              <div className="flex flex-wrap gap-2">
                <Select
                  label="Site"
                  value={preset?.site ?? OTHER}
                  onChange={setPicked}
                  items={[
                    ...free.map((p) => ({ value: p.site, label: p.label })),
                    { value: OTHER, label: "Another site" },
                  ]}
                  triggerClassName="h-10 w-40"
                />
                {!preset && (
                  <input
                    aria-label="Site domain"
                    required
                    maxLength={253}
                    value={domain}
                    onChange={(e) => setDomain(e.target.value)}
                    placeholder="example.com"
                    autoCapitalize="off"
                    autoComplete="off"
                    spellCheck={false}
                    className={`${field} flex-[1_1_10rem] font-mono`}
                  />
                )}
                <input
                  type="url"
                  aria-label="Front end address"
                  aria-describedby="frontends-hint"
                  required
                  maxLength={300}
                  value={origin}
                  onChange={(e) => setOrigin(e.target.value)}
                  placeholder={preset?.placeholder ?? "https://frontend.example"}
                  autoComplete="off"
                  className={`${field} flex-[2_1_14rem] font-mono`}
                />
                <button
                  type="submit"
                  className="h-10 rounded-xl bg-action px-4 text-sm font-medium text-on-action pointer-coarse:min-h-11"
                >
                  Add
                </button>
              </div>
              <p id="frontends-hint" className="text-[0.8125rem] text-muted">
                {preset?.hint ??
                  "Subdomains are included; to cover only one, enter it, such as en.wikipedia.org. The front end must use the same paths as the site."}
              </p>
            </form>
          )}
        </>
      )}
    </Section>
  );
}
