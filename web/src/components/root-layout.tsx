import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Outlet, useNavigate, useRouterState } from "@tanstack/react-router";
import type { Frontend } from "../gen/api";
import {
  authSessionQuery,
  setPendingRotatedKey,
  useAuthCoordinator,
  usePendingRotatedKey,
} from "../lib/auth";
import { FrontendsContext } from "../lib/frontends";
import { prefsQuery } from "../lib/queries";
import { HistoryPurgeFailedNotice, RotatedKeyScreen } from "./auth-views";
import { SavedNotices } from "./save-toggle";

const NO_FRONTENDS: Frontend[] = [];

export function RootLayout() {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const isManage = pathname.startsWith("/manage") || pathname.startsWith("/setup");
  // Installation management (/manage) and first-run setup stay isolated from personal profile state.
  useAuthCoordinator(!isManage);
  // Pages load the preferences themselves, once signed in; this only reads them.
  const frontends = useQuery({ ...prefsQuery, enabled: false }).data?.frontends;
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
    <FrontendsContext value={frontends ?? NO_FRONTENDS}>
      {!isManage && <HistoryPurgeFailedNotice />}
      <Outlet />
      {!isManage && <SavedNotices />}
    </FrontendsContext>
  );
}
