import { Popover } from "@base-ui/react/popover";
import { Link } from "@tanstack/react-router";
import { Check, SlidersHorizontal, X } from "lucide-react";
import { useId, useState, type Ref } from "react";
import type { HomeArea } from "../gen/api";
import { categoryLabel } from "../lib/map-links";
import {
  RADIUS_KM_OPTIONS,
  type PlaceCategoryOption,
  type PlaceFilterResult,
  type PlaceFilterState,
  type RadiusKm,
} from "../lib/place-filters";

const buttonClass =
  "inline-flex h-9 items-center rounded-lg px-3 text-sm pointer-coarse:min-h-11 focus-visible:outline-link";

const radioRowClass = (selected: boolean) =>
  [
    "relative flex cursor-pointer items-center gap-2 rounded-lg px-2 py-1.5 text-sm select-none hover:bg-hover hover:text-fg pointer-coarse:min-h-11",
    selected ? "bg-link/8 font-medium text-fg" : "text-fg-soft",
  ].join(" ");

function RadioRow({
  name,
  checked,
  onChange,
  label,
  count,
  tabular = false,
}: {
  name: string;
  checked: boolean;
  onChange: () => void;
  label: string;
  count?: number;
  tabular?: boolean;
}) {
  return (
    <label className={radioRowClass(checked)}>
      <input
        type="radio"
        name={name}
        checked={checked}
        onChange={onChange}
        className="peer absolute inset-0 z-10 cursor-pointer opacity-0"
      />
      <span
        aria-hidden
        className="pointer-events-none absolute inset-0 rounded-lg -outline-offset-2 peer-focus-visible:outline-2 peer-focus-visible:outline-link"
      />
      <span className="grid size-4 shrink-0 place-items-center">
        {checked && <Check aria-hidden className="size-3.5 text-link" />}
      </span>
      <span className={`min-w-0 flex-1 truncate ${tabular ? "tabular-nums" : ""}`}>{label}</span>
      {count !== undefined && (
        <>
          {" "}
          <span className="shrink-0 text-xs font-normal text-muted tabular-nums">{count}</span>
        </>
      )}
    </label>
  );
}

const radiusLabel = (km: RadiusKm) => `Within ${km} km`;

function originLabel(homeArea?: HomeArea): string {
  return homeArea?.label ? homeArea.label : "your home area";
}

function sameFilters(a: PlaceFilterState, b: PlaceFilterState): boolean {
  return a.category === b.category && a.radiusKm === b.radiusKm;
}

export function PlaceFiltersPicker({
  value,
  options,
  homeArea,
  prefsLoaded,
  withDistance,
  missingDistance,
  onChange,
  triggerRef,
  disabled = false,
}: {
  value: PlaceFilterState;
  options: readonly PlaceCategoryOption[];
  homeArea?: HomeArea;
  prefsLoaded: boolean;
  withDistance: number;
  missingDistance: number;
  onChange: (next: PlaceFilterState) => void;
  triggerRef?: Ref<HTMLButtonElement>;
  disabled?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState<PlaceFilterState>(value);
  // Back/Forward can change applied filters while open; never show a stale draft.
  const [applied, setApplied] = useState<PlaceFilterState>(value);
  if (!sameFilters(applied, value)) {
    setApplied(value);
    setOpen(false);
  }
  if (disabled && open) {
    setOpen(false);
  }
  const catName = useId();
  const distName = useId();
  const activeCount = (value.category ? 1 : 0) + (value.radiusKm ? 1 : 0);

  const categoryRows =
    value.category && !options.some((o) => o.value === value.category)
      ? [{ value: value.category, label: categoryLabel(value.category), count: 0 }, ...options]
      : options;

  const showCategory = categoryRows.length > 0;
  const showDistanceChoices = withDistance > 0 || value.radiusKm !== undefined;

  const commit = (next: PlaceFilterState) => {
    setOpen(false);
    if (!disabled && !sameFilters(next, value)) onChange(next);
  };

  return (
    <Popover.Root
      open={open}
      onOpenChange={(nextOpen) => {
        if (nextOpen && disabled) return;
        if (nextOpen) setDraft(value);
        setOpen(nextOpen);
      }}
    >
      <Popover.Trigger
        ref={triggerRef}
        disabled={disabled}
        aria-label={activeCount > 0 ? `Filters, ${activeCount} active` : "Filters"}
        className={[
          "inline-flex h-9 max-w-full cursor-pointer items-center gap-1.5 rounded-lg border border-line bg-surface px-2.5 text-sm select-none disabled:cursor-not-allowed disabled:opacity-50 pointer-coarse:min-h-11",
          "hover:border-line-strong data-popup-open:border-line-strong",
          activeCount > 0
            ? "border-link/40 bg-link/8 font-medium text-link hover:border-link/60"
            : "text-fg-soft",
        ].join(" ")}
      >
        <SlidersHorizontal aria-hidden className="size-3.5 shrink-0" />
        <span className="truncate">{activeCount > 0 ? `Filters (${activeCount})` : "Filters"}</span>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Positioner
          side="bottom"
          align="start"
          sideOffset={6}
          collisionPadding={12}
          className="z-50 outline-none"
        >
          <Popover.Popup className="max-h-[var(--available-height)] w-[19rem] max-w-[calc(100vw-1.5rem)] overflow-y-auto rounded-xl border border-line-strong bg-surface p-4 text-fg shadow-[var(--ze-shadow-lg)] outline-none">
            <form
              onSubmit={(e) => {
                e.preventDefault();
                commit(draft);
              }}
            >
              <Popover.Title className="text-sm font-medium">Filter places</Popover.Title>
              <Popover.Description className="mt-0.5 text-[0.8125rem] leading-[1.125rem] text-muted">
                Narrows the places already listed on this page.
              </Popover.Description>

              {showCategory && (
                <fieldset className="mt-4">
                  <legend className="text-[0.8125rem] font-medium text-fg-soft">Category</legend>
                  <div className="mt-1.5 max-h-44 space-y-0.5 overflow-y-auto pr-0.5">
                    <RadioRow
                      name={catName}
                      checked={draft.category === undefined}
                      onChange={() => setDraft({ ...draft, category: undefined })}
                      label="All categories"
                    />
                    {categoryRows.map((opt) => (
                      <RadioRow
                        key={opt.value}
                        name={catName}
                        checked={draft.category === opt.value}
                        onChange={() => setDraft({ ...draft, category: opt.value })}
                        label={opt.label}
                        count={opt.count}
                      />
                    ))}
                  </div>
                </fieldset>
              )}

              <fieldset className="mt-4">
                <legend className="text-[0.8125rem] font-medium text-fg-soft">Distance</legend>
                <p className="mt-0.5 text-xs text-muted">
                  {withDistance > 0 ? (
                    <>From {originLabel(homeArea)}.</>
                  ) : homeArea ? (
                    <>From {originLabel(homeArea)} — distance unavailable for these results.</>
                  ) : prefsLoaded ? (
                    <>
                      Set a{" "}
                      <Link
                        to="/settings"
                        hash="search"
                        className="text-link hover:underline focus-visible:underline"
                      >
                        home area
                      </Link>{" "}
                      to filter by distance.
                    </>
                  ) : (
                    <>Distance unavailable for these results.</>
                  )}
                </p>

                {showDistanceChoices && (
                  <div className="mt-1.5 space-y-0.5">
                    <RadioRow
                      name={distName}
                      checked={draft.radiusKm === undefined}
                      onChange={() => setDraft({ ...draft, radiusKm: undefined })}
                      label="Any distance"
                    />
                    {RADIUS_KM_OPTIONS.map((km) => (
                      <RadioRow
                        key={km}
                        name={distName}
                        checked={draft.radiusKm === km}
                        onChange={() => setDraft({ ...draft, radiusKm: km })}
                        label={radiusLabel(km)}
                        tabular
                      />
                    ))}
                  </div>
                )}

                {withDistance > 0 && missingDistance > 0 && (
                  <p className="mt-1.5 text-xs text-muted">
                    Distance unavailable for {missingDistance}{" "}
                    {missingDistance === 1 ? "place" : "places"}.
                  </p>
                )}
              </fieldset>

              {(activeCount > 0 || showCategory || showDistanceChoices) && (
                <div className="mt-4 flex justify-end gap-2">
                  {activeCount > 0 && (
                    <button
                      type="button"
                      onClick={() => commit({})}
                      className={`${buttonClass} text-fg-soft hover:bg-hover hover:text-fg`}
                    >
                      Clear
                    </button>
                  )}
                  {(showCategory || showDistanceChoices) && (
                    <button type="submit" className={`${buttonClass} bg-fg font-medium text-bg`}>
                      Apply
                    </button>
                  )}
                </div>
              )}
            </form>
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
    </Popover.Root>
  );
}

export function ActivePlaceFilters({
  value,
  visibleCount,
  totalCount,
  homeArea,
  withDistance,
  onClearCategory,
  onClearRadius,
  onClearAll,
  disabled = false,
}: {
  value: PlaceFilterState;
  visibleCount: number;
  totalCount: number;
  homeArea?: HomeArea;
  withDistance: number;
  onClearCategory: () => void;
  onClearRadius: () => void;
  onClearAll: () => void;
  disabled?: boolean;
}) {
  if (!value.category && !value.radiusKm) return null;
  const distText = value.radiusKm
    ? withDistance > 0 || homeArea?.label
      ? `${radiusLabel(value.radiusKm)} of ${originLabel(homeArea)}`
      : radiusLabel(value.radiusKm)
    : "";
  const chipClass =
    "inline-flex h-8 max-w-full items-center gap-1.5 rounded-lg border border-link/40 bg-link/8 px-2.5 text-sm font-medium text-link hover:border-link/60 focus-visible:outline-link disabled:cursor-not-allowed disabled:opacity-50 pointer-coarse:min-h-11";
  return (
    <div
      role="group"
      aria-label="Active place filters"
      className="mb-3 flex flex-wrap items-center gap-2"
    >
      <span className="text-sm text-muted tabular-nums">
        Showing {visibleCount} of {totalCount} {totalCount === 1 ? "place" : "places"}
      </span>
      {value.category && (
        <button
          type="button"
          disabled={disabled}
          onClick={onClearCategory}
          aria-label={`Remove category filter: ${categoryLabel(value.category)}`}
          className={chipClass}
        >
          <span className="min-w-0 truncate">{categoryLabel(value.category)}</span>
          <X aria-hidden className="size-3.5 shrink-0" />
        </button>
      )}
      {value.radiusKm && (
        <button
          type="button"
          disabled={disabled}
          onClick={onClearRadius}
          aria-label={`Remove distance filter: ${distText}`}
          className={chipClass}
        >
          <span className="min-w-0 truncate">{distText}</span>
          <X aria-hidden className="size-3.5 shrink-0" />
        </button>
      )}
      <button
        type="button"
        disabled={disabled}
        onClick={onClearAll}
        className="inline-flex h-8 items-center text-sm text-link hover:underline focus-visible:underline disabled:cursor-not-allowed disabled:opacity-50 disabled:no-underline pointer-coarse:min-h-11"
      >
        Clear filters
      </button>
    </div>
  );
}

export function PlaceFilterEmpty({
  value,
  filtered,
  homeArea,
  hasOpenAt,
  onClearCategory,
  onClearRadius,
  onClearAll,
  disabled = false,
}: {
  value: PlaceFilterState;
  filtered: PlaceFilterResult;
  homeArea?: HomeArea;
  hasOpenAt: boolean;
  onClearCategory: () => void;
  onClearRadius: () => void;
  onClearAll: () => void;
  disabled?: boolean;
}) {
  const parts: string[] = [];
  if (value.category) parts.push(categoryLabel(value.category));
  if (value.radiusKm) {
    parts.push(
      filtered.withDistance > 0 || homeArea?.label
        ? `${radiusLabel(value.radiusKm).toLowerCase()} of ${originLabel(homeArea)}`
        : radiusLabel(value.radiusKm).toLowerCase(),
    );
  }
  const clearCount = (value.category ? 1 : 0) + (value.radiusKm ? 1 : 0) + (hasOpenAt ? 1 : 0);
  const actionClass =
    "inline-flex items-center text-sm text-link hover:underline focus-visible:underline disabled:cursor-not-allowed disabled:opacity-50 disabled:no-underline pointer-coarse:min-h-11";
  return (
    <div className="py-6">
      <p className="text-fg">No places match your filters</p>
      <p className="mt-1 text-sm wrap-anywhere text-muted">
        0 of {filtered.total} {filtered.total === 1 ? "place matches" : "places match"}{" "}
        {parts.join(" · ")}.
        {filtered.missingDistanceExcluded > 0 && (
          <>
            {" "}
            {filtered.missingDistanceExcluded}{" "}
            {filtered.missingDistanceExcluded === 1 ? "place has" : "places have"}{" "}
            {filtered.withDistance > 0 || homeArea?.label
              ? `no distance from ${originLabel(homeArea)}.`
              : "no distance available."}
          </>
        )}
      </p>
      <div className="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1">
        {value.category && (
          <button
            type="button"
            disabled={disabled}
            onClick={onClearCategory}
            className={actionClass}
          >
            Clear category filter
          </button>
        )}
        {value.radiusKm && (
          <button type="button" disabled={disabled} onClick={onClearRadius} className={actionClass}>
            Clear distance filter
          </button>
        )}
        {clearCount > 1 && (
          <button type="button" disabled={disabled} onClick={onClearAll} className={actionClass}>
            Clear all filters
          </button>
        )}
      </div>
    </div>
  );
}
