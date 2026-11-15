import type { ReactNode } from "react";

/** A titled settings card. `status` is announced politely (saving/saved/errors). */
export function Section({
  id,
  title,
  description,
  status,
  children,
}: {
  id: string;
  title: string;
  description?: string;
  status?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section
      id={id}
      tabIndex={-1}
      aria-labelledby={`${id}-h`}
      className="scroll-mt-16 md:scroll-mt-6"
    >
      <div className="mb-2 flex flex-wrap items-baseline justify-between gap-4">
        <h2 id={`${id}-h`} className="text-base font-semibold text-fg">
          {title}
        </h2>
        <div aria-live="polite" className="text-[0.8rem]">
          {status}
        </div>
      </div>
      {description && <p className="mb-2 text-sm text-muted">{description}</p>}
      <div className="divide-y divide-line rounded-2xl border border-line bg-surface px-4 sm:px-5">
        {children}
      </div>
    </section>
  );
}
