import { Link } from "@tanstack/react-router";

export function NotFound() {
  return (
    <main className="grid min-h-dvh place-items-center px-4 text-center">
      <div>
        <p className="text-sm font-medium text-muted">404</p>
        <h1 className="mt-1 text-xl font-semibold text-fg">This page doesn't exist</h1>
        <Link
          to="/"
          className="mt-5 inline-flex min-h-11 items-center rounded-xl bg-fg px-4 text-sm font-medium text-bg hover:opacity-90"
        >
          Back to search
        </Link>
      </div>
    </main>
  );
}
