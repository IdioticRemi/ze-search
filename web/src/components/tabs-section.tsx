import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { TabSettings, TabSettingsInput, Vertical } from "../gen/api";
import { getTabs, putTabs } from "../lib/api";
import { VERTICALS } from "../lib/verticals";
import { Switch } from "./controls";
import { SaveStatus, Section } from "./settings-section";

export type TabsApi = {
  queryKey: readonly string[];
  get: () => Promise<TabSettings>;
  put: (t: TabSettingsInput) => Promise<TabSettings>;
};

const DEFAULT_TABS_API: TabsApi = { queryKey: ["tabs"], get: getTabs, put: putTabs };

const DESCRIPTIONS: Partial<Record<Vertical, string>> = {
  maps: "Answered by OpenStreetMap services through your SearXNG.",
};

/** Installation-wide search tabs: Settings (none), /manage (key) and first-run setup. */
export function TabsSection({
  api = DEFAULT_TABS_API,
  description = "Turned-off tabs are hidden for everyone. Each device can still hide more under Appearance.",
  embedded = false,
}: {
  api?: TabsApi;
  description?: string;
  embedded?: boolean;
}) {
  const qc = useQueryClient();
  const { data, isPending, isError } = useQuery({ queryKey: api.queryKey, queryFn: api.get });
  const save = useMutation({
    mutationFn: api.put,
    onSuccess: (next) => {
      qc.setQueryData(api.queryKey, next);
      void qc.invalidateQueries({ queryKey: ["verticals"] });
    },
  });
  const disabled = save.isPending ? (save.variables?.disabled ?? []) : (data?.disabled ?? []);

  function toggle(id: Vertical, on: boolean) {
    const next = on ? disabled.filter((v) => v !== id) : [...disabled, id];
    save.mutate({ disabled: next });
  }

  const status = (
    <SaveStatus
      state={save.status}
      savedAt={save.submittedAt}
      onRetry={() => save.variables && save.mutate(save.variables)}
    />
  );

  return (
    <Section
      id="tabs"
      title="Search tabs"
      description={description}
      status={status}
      embedded={embedded}
    >
      {isPending && <p className="py-4 text-sm text-muted">Loading…</p>}
      {isError && <p className="py-4 text-sm text-danger">Couldn't load search tabs.</p>}
      {data && (
        <>
          <div className="flex justify-between gap-6 py-3 text-[0.95rem]">
            <span className="text-fg">Web</span>
            <span className="text-sm text-muted">Always on</span>
          </div>
          {VERTICALS.filter((v) => v.id !== "web").map((v) => {
            const served = data.served.includes(v.id);
            return (
              <Switch
                key={v.id}
                label={v.label}
                checked={served && !disabled.includes(v.id)}
                disabled={!served || save.isPending}
                description={served ? DESCRIPTIONS[v.id] : `No provider serves ${v.label} yet.`}
                onChange={(on) => toggle(v.id, on)}
              />
            );
          })}
        </>
      )}
    </Section>
  );
}
