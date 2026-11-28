import { Link } from "@tanstack/react-router";
import { ApiError } from "../lib/api";
import { useAuthSession } from "../lib/auth";
import { VERTICALS, type VerticalId } from "../lib/verticals";

const linkCls =
  "inline-flex h-9 items-center rounded-lg border border-line-strong px-3 text-sm font-medium text-fg hover:bg-raised pointer-coarse:min-h-11";
const primaryLinkCls =
  "inline-flex h-9 items-center rounded-lg bg-fg px-3 text-sm font-medium text-bg hover:opacity-90 pointer-coarse:min-h-11";

export function SetupGapState({
  error,
  q,
  type,
}: {
  error: unknown;
  q: string;
  type?: VerticalId;
}) {
  const { keyMode } = useAuthSession();
  const label = VERTICALS.find((v) => v.id === (type ?? "web"))?.label ?? "This tab";
  const off = error instanceof ApiError && error.code === "vertical_disabled";
  const web = !type || type === "web";
  const title = off
    ? `${label} is turned off`
    : web
      ? "No search providers yet"
      : `No provider serves ${label} yet`;
  const message = off
    ? keyMode
      ? "The installation manager turned this tab off for everyone."
      : "Turn it back on in Settings under Search tabs."
    : keyMode
      ? "The installation manager adds providers in Installation management."
      : "Add one in Settings to start searching. Your server contacts providers; your browser never does.";

  return (
    <div role="alert" className="rounded-xl border border-line bg-surface px-5 py-6">
      <p className="font-medium text-fg">{title}</p>
      <p className="mt-1 text-sm text-muted">{message}</p>
      <div className="mt-4 flex flex-wrap gap-2">
        {!keyMode && (
          <Link to="/settings" hash={off ? "tabs" : "providers"} className={primaryLinkCls}>
            {off ? "Open search tabs" : "Add a provider"}
          </Link>
        )}
        {keyMode && !off && (
          <a href="/manage" className={primaryLinkCls}>
            Open Installation management
          </a>
        )}
        {!web && (
          <Link to="/search" search={{ q }} className={keyMode && off ? primaryLinkCls : linkCls}>
            Search the web instead
          </Link>
        )}
      </div>
    </div>
  );
}
