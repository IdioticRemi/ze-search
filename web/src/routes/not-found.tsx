import { Link } from "@tanstack/react-router";

export function NotFound() {
  return (
    <main className="grid min-h-dvh place-items-center px-4 text-center">
      <div>
        <p className="text-sm font-medium text-muted">404</p>
        <h1 className="mt-1 text-xl font-semibold text-fg">This page doesn't exist</h1>
        <Link to="/" className="mt-4 inline-block text-sm text-link hover:underline">
          Back to search
        </Link>
      </div>
    </main>
  );
}
