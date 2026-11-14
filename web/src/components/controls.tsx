import { useId, type ReactNode } from "react";

/** Accessible on/off switch (button role="switch"). */
export function Switch({
  checked,
  onChange,
  label,
  description,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
  label: string;
  description?: string;
}) {
  const id = useId();
  return (
    <div className="flex items-start justify-between gap-6 py-3">
      <div>
        <label htmlFor={id} className="text-[0.95rem] text-fg">
          {label}
        </label>
        {description && <p className="mt-0.5 text-[0.82rem] text-muted">{description}</p>}
      </div>
      <button
        id={id}
        type="button"
        role="switch"
        aria-checked={checked}
        onClick={() => onChange(!checked)}
        className={[
          "relative mt-0.5 h-6 w-10 shrink-0 rounded-full transition-colors",
          checked ? "bg-fg" : "bg-line-strong",
        ].join(" ")}
      >
        <span
          aria-hidden
          className={[
            "absolute top-0.5 left-0.5 size-5 rounded-full bg-bg shadow-sm transition-transform",
            checked ? "translate-x-4" : "",
          ].join(" ")}
        />
      </button>
    </div>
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
    <div className="flex items-center justify-between gap-6 py-3">
      <span id={`${name}-l`} className="text-[0.95rem] text-fg">
        {label}
      </span>
      <div
        role="radiogroup"
        aria-labelledby={`${name}-l`}
        className="inline-flex rounded-xl border border-line bg-raised p-0.5"
      >
        {options.map((o) => (
          <label
            key={o.value}
            className={[
              "flex cursor-pointer items-center gap-1.5 rounded-[0.6rem] px-3 py-1.5 text-sm has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-link",
              value === o.value ? "bg-surface text-fg shadow-sm" : "text-muted hover:text-fg",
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
            {o.icon}
            {o.label}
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
  options: { value: string; label: string }[];
}) {
  const id = useId();
  return (
    <div className="flex items-center justify-between gap-6 py-3">
      <div>
        <label htmlFor={id} className="text-[0.95rem] text-fg">
          {label}
        </label>
        {description && <p className="mt-0.5 text-[0.82rem] text-muted">{description}</p>}
      </div>
      <select
        id={id}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        className="h-9 max-w-[12rem] cursor-pointer rounded-lg border border-line bg-surface px-2.5 text-sm text-fg hover:border-line-strong"
      >
        {options.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </select>
    </div>
  );
}
