import { Outlet, useRouterState } from "@tanstack/react-router";
import { useAuthCoordinator } from "../lib/auth";

export function RootLayout() {
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  // Installation management (/manage) stays completely isolated from personal profile state.
  useAuthCoordinator(!pathname.startsWith("/manage"));
  return <Outlet />;
}
