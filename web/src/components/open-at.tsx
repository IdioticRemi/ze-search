import { Popover } from "@base-ui/react/popover";
import { CalendarClock } from "lucide-react";
import { useId, useState, type Ref } from "react";
import type { Result } from "../gen/api";
import {
  clock,
  hoursAt,
  openAtLabel,
  parseOpenAt,
  type OpenAt,
  type OpenAtGroups,
} from "../lib/opening-hours";
import { PlaceItem } from "./places";
import { Select } from "./select";

const pad = (n: number) => String(n).padStart(2, "0");
const HOURS = Array.from({ length: 24 }, (_, h) => ({ value: pad(h), label: pad(h) }));
const MINUTES = Array.from({ length: 60 }, (_, m) => ({ value: pad(m), label: pad(m) }));

/** The device's wall clock, only used to prefill an empty picker. */
function deviceNow() {
  const d = new Date();
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

const split = (value: string) => ({
  date: value.slice(0, 10),
  hour: value.slice(11, 13),
  minute: value.slice(14, 16),
});

const buttonClass =
  "inline-flex h-9 items-center rounded-lg px-3 text-sm pointer-coarse:min-h-11 focus-visible:outline-link";

export function OpenAtPicker({
  value,
  onChange,
  triggerRef,
  disabled = false,
}: {
  value?: string;
  triggerRef?: Ref<HTMLButtonElement>;
  /** Called on Apply with the new value, or on Clear with undefined. */
  onChange: (value: string | undefined) => void;
  disabled?: boolean;
}) {
  const at = parseOpenAt(value);
  const [thisYear] = useState(() => new Date().getFullYear());
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState(() => split(value ?? deviceNow()));
  // Back/Forward can change the applied value under an open form; never show a stale draft.
  const [applied, setApplied] = useState(value);
  if (applied !== value) {
    setApplied(value);
    setOpen(false);
  }
  if (disabled && open) {
    setOpen(false);
  }
  const dateId = useId();
  const next = `${draft.date}T${draft.hour}:${draft.minute}`;
  const valid = parseOpenAt(next) !== null;
  const commit = (v: string | undefined) => {
    setOpen(false);
    if (!disabled && v !== value) onChange(v);
  };
  return (
    <Popover.Root
      open={open}
      onOpenChange={(nextOpen) => {
        if (nextOpen && disabled) return;
        // Every opening starts from the applied selection, so dismissing discards edits.
        if (nextOpen) setDraft(split(value ?? deviceNow()));
        setOpen(nextOpen);
      }}
    >
      <Popover.Trigger
        ref={triggerRef}
        disabled={disabled}
        className={[
          "inline-flex h-9 max-w-full cursor-pointer items-center gap-1.5 rounded-lg border border-line bg-surface px-2.5 text-sm select-none disabled:cursor-not-allowed disabled:opacity-50 pointer-coarse:min-h-11",
          "hover:border-line-strong data-popup-open:border-line-strong",
          at
            ? "border-link/40 bg-link/8 font-medium text-link hover:border-link/60"
            : "text-fg-soft",
        ].join(" ")}
      >
        <CalendarClock aria-hidden className="size-3.5 shrink-0" />
        <span className="truncate">{at ? `Open ${openAtLabel(at, thisYear)}` : "Open at…"}</span>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Positioner
          side="bottom"
          align="start"
          sideOffset={6}
          collisionPadding={12}
          className="z-50 outline-none"
        >
          <Popover.Popup className="w-[19rem] max-w-[calc(100vw-1.5rem)] rounded-xl border border-line-strong bg-surface p-4 text-fg shadow-[var(--ze-shadow-lg)] outline-none">
            <form
              onSubmit={(e) => {
                e.preventDefault();
                if (valid) commit(next);
              }}
            >
              <Popover.Title className="text-sm font-medium">Open at</Popover.Title>
              <Popover.Description className="mt-0.5 text-[0.8125rem] leading-[1.125rem] text-muted">
                Use the date and local time at the place.
              </Popover.Description>
              <label htmlFor={dateId} className="mt-4 block text-[0.8125rem] text-fg-soft">
                Date
              </label>
              <input
                id={dateId}
                type="date"
                required
                min="0001-01-01"
                max="9999-12-31"
                value={draft.date}
                onChange={(e) => setDraft({ ...draft, date: e.target.value })}
                className="mt-1 h-9 w-full rounded-lg border border-line bg-surface px-2.5 text-base text-fg sm:text-sm hover:border-line-strong focus-visible:outline-link pointer-coarse:min-h-11"
              />
              <fieldset className="mt-3">
                {/* Not <input type="time">: some locales render it as 12-hour AM/PM. */}
                <legend className="text-[0.8125rem] text-fg-soft">Time (24-hour)</legend>
                <div className="mt-1 flex items-center gap-1.5">
                  <Select
                    label="Hour"
                    value={draft.hour}
                    onChange={(hour) => setDraft({ ...draft, hour })}
                    items={HOURS}
                    triggerClassName="w-20 tabular-nums"
                  />
                  <span aria-hidden className="text-muted">
                    :
                  </span>
                  <Select
                    label="Minute"
                    value={draft.minute}
                    onChange={(minute) => setDraft({ ...draft, minute })}
                    items={MINUTES}
                    triggerClassName="w-20 tabular-nums"
                  />
                </div>
              </fieldset>
              <div className="mt-4 flex justify-end gap-2">
                {at && (
                  <button
                    type="button"
                    onClick={() => commit(undefined)}
                    className={`${buttonClass} text-fg-soft hover:bg-hover hover:text-fg`}
                  >
                    Clear
                  </button>
                )}
                <button
                  type="submit"
                  disabled={!valid}
                  className={`${buttonClass} bg-fg font-medium text-bg disabled:opacity-50`}
                >
                  Apply
                </button>
              </div>
            </form>
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
    </Popover.Root>
  );
}

const hiddenText = (closed: number) =>
  `${closed} closed ${closed === 1 ? "place" : "places"} hidden.`;

function ClearFilter({ onClear, disabled = false }: { onClear: () => void; disabled?: boolean }) {
  return (
    <button
      type="button"
      disabled={disabled}
      onClick={onClear}
      className="inline-flex items-center text-sm text-link hover:underline focus-visible:underline disabled:cursor-not-allowed disabled:opacity-50 disabled:no-underline pointer-coarse:min-h-11"
    >
      Clear time filter
    </button>
  );
}

function Section({
  title,
  rows,
  hours,
  newTab,
}: {
  title: string;
  rows: Result[];
  hours: (r: Result) => string;
  newTab: boolean;
}) {
  const id = useId();
  if (!rows.length) return null;
  return (
    <section aria-labelledby={id} className="[section+&]:mt-4">
      <h2 id={id} className="flex items-baseline gap-2 text-sm font-medium text-fg-soft">
        <span>{title}</span>{" "}
        <span className="font-normal text-muted tabular-nums">{rows.length}</span>
      </h2>
      <div className="flex flex-col gap-[calc(var(--ze-result-gap)-1.25rem)]">
        {rows.map((r) =>
          r.place ? (
            <PlaceItem key={r.id} result={r} newTab={newTab} hours={hours(r)} nested />
          ) : null,
        )}
      </div>
    </section>
  );
}

export function OpenAtPlaces({
  groups,
  at,
  newTab,
  onClear,
  disabled = false,
}: {
  groups: OpenAtGroups;
  at: OpenAt;
  newTab: boolean;
  onClear: () => void;
  disabled?: boolean;
}) {
  const { open, unknown, closed } = groups;
  if (!open.length && !unknown.length)
    return (
      <div className="py-6">
        <p>No listed places are open at this time</p>
        <p className="mt-2 flex flex-wrap items-center gap-x-2 text-sm text-muted">
          {hiddenText(closed)}
          <ClearFilter onClear={onClear} disabled={disabled} />
        </p>
      </div>
    );
  return (
    <>
      <Section
        title={`Open at ${clock(at.minute)}`}
        rows={open}
        hours={(r) => hoursAt(r.place?.openingHours, at).text ?? ""}
        newTab={newTab}
      />
      <Section
        title="Hours unknown"
        rows={unknown}
        hours={(r) => r.place?.openingHours ?? ""}
        newTab={newTab}
      />
      {closed > 0 && (
        <p className="flex flex-wrap items-center gap-x-2 text-sm text-muted">
          {hiddenText(closed)}
          <ClearFilter onClear={onClear} disabled={disabled} />
        </p>
      )}
    </>
  );
}
