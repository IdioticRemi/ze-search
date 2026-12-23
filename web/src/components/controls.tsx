import { Select } from "./select";
import { useId, type ReactNode, type Ref } from "react";

/** Accessible on/off switch (button role="switch"). */
export function Switch({
  checked,
  onChange,
  label,
  description,
  disabled,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
  label: string;
  description?: string;
  disabled?: boolean;
}) {
  const id = useId();
  return (
    <label
      className={
        disabled
          ? "flex items-start justify-between gap-4 py-3"
          : "flex cursor-pointer items-start justify-between gap-4 py-3"
      }
    >
      <span className="min-w-0 [overflow-wrap:anywhere]">
        <span className={`text-[0.95rem] ${disabled ? "text-muted" : "text-fg"}`}>{label}</span>
        {description && (
          <span id={id} className="mt-0.5 block text-[0.82rem] leading-relaxed text-muted">
            {description}
          </span>
        )}
      </span>
      <SwitchButton
        describedBy={description ? id : undefined}
        checked={checked}
        disabled={disabled}
        onChange={onChange}
        label={label}
        className="mt-0.5"
      />
    </label>
  );
}

export function SwitchButton({
  ref,
  describedBy,
  id,
  checked,
  disabled,
  onChange,
  label,
  className = "",
}: {
  ref?: Ref<HTMLButtonElement>;
  describedBy?: string;
  id?: string;
  checked: boolean;
  disabled?: boolean;
  onChange: (v: boolean) => void;
  label: string;
  className?: string;
}) {
  return (
    <button
      ref={ref}
      id={id}
      type="button"
      role="switch"
      aria-label={label}
      aria-describedby={describedBy}
      aria-checked={checked}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className={`relative h-6 w-10 shrink-0 rounded-full transition-colors disabled:opacity-50 pointer-coarse:before:absolute pointer-coarse:before:-inset-x-0.5 pointer-coarse:before:-inset-y-2.5 ${checked ? "bg-control" : "bg-muted"} ${className}`}
    >
      <span
        aria-hidden
        className={`absolute top-0.5 left-0.5 size-5 rounded-full bg-bg shadow-sm transition-transform ${checked ? "translate-x-4" : ""}`}
      />
    </button>
  );
}

/** Segmented control built on native radio inputs. */
export function Segmented<T extends string>({
  value,
  onChange,
  options,
  label,
}: {
  value: T;
  onChange: (v: T) => void;
  options: { value: T; label: string; icon?: ReactNode }[];
  label: string;
}) {
  const name = useId();
  return (
    // On phones the group drops below its label and splits the full width
    // evenly; four labelled options don't fit beside the label at ~390px.
    <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-2 py-3">
      <span id={`${name}-l`} className="text-[0.95rem] text-fg">
        {label}
      </span>
      <div
        role="radiogroup"
        aria-labelledby={`${name}-l`}
        className="grid w-full grid-flow-col auto-cols-fr rounded-xl border border-line bg-raised p-0.5 sm:inline-flex sm:w-auto"
      >
        {options.map((o) => (
          <label
            key={o.value}
            className={[
              "flex min-h-11 cursor-pointer items-center justify-center gap-1.5 rounded-[0.6rem] px-1.5 py-1.5 text-sm has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-link sm:min-h-0 sm:px-3 pointer-coarse:min-h-11",
              value === o.value
                ? "bg-surface font-medium text-fg shadow-sm ring-1 ring-line"
                : "text-muted hover:text-fg",
            ].join(" ")}
          >
            <input
              type="radio"
              name={name}
              value={o.value}
              checked={value === o.value}
              onChange={() => onChange(o.value)}
              className="sr-only"
            />
            {/* Icons are dropped on phones: four icon+label pairs don't fit at 320px. */}
            {o.icon && <span className="hidden shrink-0 sm:inline-flex">{o.icon}</span>}
            <span className="whitespace-nowrap">{o.label}</span>
          </label>
        ))}
      </div>
    </div>
  );
}

export function SelectRow({
  value,
  onChange,
  label,
  description,
  options,
}: {
  value: string;
  onChange: (v: string) => void;
  label: string;
  description?: string;
  options: readonly { value: string; label: string }[];
}) {
  const id = useId();
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-2 py-3">
      <div className={description ? "w-full sm:w-auto sm:min-w-0 sm:flex-1" : undefined}>
        <label htmlFor={id} className="text-[0.95rem] text-fg">
          {label}
        </label>
        {description && <p className="mt-0.5 text-[0.82rem] text-muted">{description}</p>}
      </div>
      <Select
        id={id}
        value={value}
        onChange={onChange}
        items={options}
        align="end"
        triggerClassName="min-w-[9rem] max-w-[13rem]"
      />
    </div>
  );
}

export function IconButton(props: {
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
