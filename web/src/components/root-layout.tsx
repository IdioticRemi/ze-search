import { useQueryClient } from "@tanstack/react-query";
import { Outlet, useNavigate, useRouterState } from "@tanstack/react-router";
import {
  authSessionQuery,
  setPendingRotatedKey,
  useAuthCoordinator,
  usePendingRotatedKey,
} from "../lib/auth";
import { HistoryPurgeFailedNotice, RotatedKeyScreen } from "./auth-views";
import { SavedNotices } from "./save-toggle";

export function RootLayout() {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const isManage = pathname.startsWith("/manage") || pathname.startsWith("/setup");
  // Installation management (/manage) and first-run setup stay isolated from personal profile state.
  useAuthCoordinator(!isManage);
  const rotatedKey = usePendingRotatedKey();
  if (rotatedKey && !isManage) {
    return (
      <>
        <HistoryPurgeFailedNotice />
        <RotatedKeyScreen
          issued={rotatedKey}
          onContinueSignIn={() => {
            setPendingRotatedKey(null);
            qc.setQueryData(authSessionQuery.queryKey, { authMode: "key", authenticated: false });
            void navigate({ to: "/", replace: true });
          }}
        />
      </>
    );
  }
  return (
    <>
      {!isManage && <HistoryPurgeFailedNotice />}
      <Outlet />
      {!isManage && <SavedNotices />}
    </>
  );
}
