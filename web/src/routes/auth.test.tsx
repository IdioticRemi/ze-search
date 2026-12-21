// @vitest-environment jsdom
import {
  notifyManager,
  onlineManager,
  QueryClient,
  QueryClientProvider,
} from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vite-plus/test";
import {
  applyAuthSession,
  authSessionQuery,
  clearCapturedAccess,
  clearCapturedClaim,
  clearProfileClientState,
  dismissHistoryPurgeFailures,
  onAuthReset,
  parseAccessFragment,
  parsePastedClaimInput,
  resumeTarget,
  safeReturnPath,
  setPendingRotatedKey,
  setRotatedKeyLost,
  useAuthCoordinator,
  useAuthSession,
  useProfileMutation,
} from "../lib/auth";
import {
  ApiError,
  deleteProfile,
  exchangeAccessKey,
  fetchSearch,
  getActiveProfileHeader,
  getAIConfig,
  getAIStatus,
  getAuthSession,
  getManageSession,
  getPrefs,
  listProviders,
  loginManage,
  manageGetAIConfig,
  manageListProviders,
  previewClaim,
  putPrefs,
  redeemClaim,
  rotateProfileKey,
  setActiveProfileHeader,
} from "../lib/api";
import { RootLayout } from "../components/root-layout";
import { DEFAULT_PREFS, prefsQuery, searchQuery, useUpdatePrefs } from "../lib/queries";
import { getHistoryState, recordSearchHistory, setSearchHistoryEnabled } from "../lib/history";
import { AccessPage } from "./access";
import { CLAIM_RETRY_MS, ClaimPage } from "./claim";
import { HomePage } from "./home";
import { ManagePage } from "./manage";
import { SettingsPage } from "./settings";

const navMock = vi.hoisted(() => ({ navigate: vi.fn(), pathname: "/" }));

vi.mock("@tanstack/react-router", () => ({
  useNavigate: () => navMock.navigate,
  useCanGoBack: () => false,
  useRouter: () => ({ history: { back: vi.fn() } }),
  useRouterState: ({ select }: { select: (s: { location: { pathname: string } }) => unknown }) =>
    select({ location: { pathname: navMock.pathname } }),
  Outlet: () => <div data-testid="outlet">OutletView</div>,
  Link: ({
    children,
    to = "/",
    hash,
  }: {
    children: React.ReactNode;
    to?: string;
    hash?: string;
  }) => <a href={`${to}${hash ? `#${hash}` : ""}`}>{children}</a>,
}));

vi.mock("../lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../lib/api")>();
  return {
    ...actual,
    getAuthSession: vi.fn(),
    exchangeAccessKey: vi.fn(),
    previewClaim: vi.fn(),
    redeemClaim: vi.fn(),
    rotateProfileKey: vi.fn(),
    putPrefs: vi.fn(),
    getManageSession: vi.fn(),
    loginManage: vi.fn(),
    manageListProviders: vi.fn(() =>
      Promise.resolve({ types: [], instances: [], encryptionAvailable: true }),
    ),
    manageGetAIConfig: vi.fn(() =>
      Promise.resolve({
        enabled: false,
        baseUrl: "",
        model: "",
        maxTokens: 0,
        hasApiKey: false,
        encryptionAvailable: true,
        readPages: false,
      }),
    ),
    getAIStatus: vi.fn(() => Promise.resolve({ enabled: true, readPages: false })),
    getAIConfig: vi.fn(() =>
      Promise.resolve({
        enabled: false,
        baseUrl: "",
        model: "",
        maxTokens: 0,
        hasApiKey: false,
        encryptionAvailable: true,
        readPages: false,
      }),
    ),
    listProviders: vi.fn(() =>
      Promise.resolve({ types: [], instances: [], encryptionAvailable: true }),
    ),
    getPrefs: vi.fn(() => Promise.resolve(DEFAULT_PREFS)),
    getVerticals: vi.fn(() => Promise.resolve({ verticals: ["web"] })),
    listDomainRules: vi.fn(() => Promise.resolve([])),
    listDomainTags: vi.fn(() => Promise.resolve([])),
    listTagLists: vi.fn(() => Promise.resolve([])),
    listLenses: vi.fn(() => Promise.resolve([])),
    listCustomBangs: vi.fn(() => Promise.resolve([])),
  };
});

let qc: QueryClient;
let root: Root;
let container: HTMLDivElement;

beforeEach(() => {
  notifyManager.setScheduler(queueMicrotask);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  vi.stubGlobal("matchMedia", () => ({ matches: false }));
  navMock.navigate.mockReset();
  vi.mocked(getAuthSession).mockReset();
  vi.mocked(exchangeAccessKey).mockReset();
  vi.mocked(previewClaim).mockReset();
  vi.mocked(redeemClaim).mockReset();
  vi.mocked(rotateProfileKey).mockReset();
  vi.mocked(putPrefs).mockReset();
  vi.mocked(getManageSession).mockReset();
  vi.mocked(loginManage).mockReset();
  vi.mocked(manageListProviders).mockClear();
  vi.mocked(manageGetAIConfig).mockClear();
  vi.mocked(listProviders).mockClear();
  vi.mocked(getAIConfig).mockClear();
  vi.mocked(getAIStatus).mockClear();
  vi.mocked(getPrefs).mockClear();
  clearCapturedAccess();
  clearCapturedClaim();
  setPendingRotatedKey(null);
  setRotatedKeyLost(null);
  dismissHistoryPurgeFailures();
  setActiveProfileHeader(null);
  window.__zeBoot = undefined;
  localStorage.clear();
  qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});

afterEach(() => {
  act(() => root.unmount());
  qc.clear();
  container.remove();
  window.history.replaceState(null, "", "/");
  vi.unstubAllGlobals();
});

/** Waits out the claim page's back-off between failed session checks. */
async function waitClaimRetries() {
  await act(() => new Promise((r) => setTimeout(r, CLAIM_RETRY_MS * 3 + 100)));
  await flush();
}
async function flush() {
  await act(async () => {
    await new Promise((r) => setTimeout(r, 0));
  });
}

describe("auth URL and fragment helpers", () => {
  test("parseAccessFragment preserves Unicode, literal +, & and bangs", () => {
    const key = "A".repeat(43);
    const parsed = parseAccessFragment(`#k=${key}&q=${encodeURIComponent("c++ & café !w rust")}`);
    expect(parsed.key).toBe(key);
    expect(parsed.q).toBe("c++ & café !w rust");
  });

  test("safeReturnPath rejects external URLs and allows only same-origin search/settings", () => {
    expect(safeReturnPath("https://evil.example/search?q=x")).toBeNull();
    expect(safeReturnPath("//evil.example/search?q=x")).toBeNull();
    expect(safeReturnPath("/access#k=secret")).toBeNull();
    expect(safeReturnPath("/manage")).toBeNull();
    expect(safeReturnPath("/search?q=hello+world")).toBe("/search?q=hello+world");
    expect(safeReturnPath("/settings")).toBe("/settings");
    expect(safeReturnPath("/alerts")).toBe("/alerts");
  });

  test("resumeTarget binds a resumed search to the signed-in profile and never resumes another profile's page", () => {
    const A = "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa";
    const B = "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb";
    expect(resumeTarget(null, A, undefined)).toBeNull();
    // Unowned entry: bound to whoever signed in, so a cookie switch before arrival is refused.
    expect(resumeTarget("/search?q=caf%C3%A9+%26", B, undefined)).toBe(
      `/search?q=caf%C3%A9+%26&_p=${B}`,
    );
    // Entry stamped for A: resumed for A, never for B.
    expect(resumeTarget("/search?q=cats", A, A)).toBe(`/search?q=cats&_p=${A}`);
    expect(resumeTarget("/search?q=cats", B, A)).toBeNull();
    expect(resumeTarget("/settings", B, undefined)).toBe("/settings");
  });

  test("parsePastedClaimInput extracts invite, owner_claim and recovery links", () => {
    const tok = "B".repeat(43);
    expect(parsePastedClaimInput(`https://search.example/invite#t=${tok}`)).toEqual({
      kind: "invite",
      token: tok,
    });
    expect(parsePastedClaimInput(`https://search.example/claim#t=${tok}`)).toEqual({
      kind: "owner_claim",
      token: tok,
    });
    expect(parsePastedClaimInput(`https://search.example/recover#t=${tok}`)).toEqual({
      kind: "recovery",
      token: tok,
    });
  });

  test("clearProfileClientState wipes caches, invokes stream resets, and preserves device prefs", () => {
    localStorage.setItem("ze.theme", "dark");
    localStorage.setItem("ze.verticals.available", '["web"]');
    qc.setQueryData(["search", "secret"], { results: [] });
    qc.setQueryData(["ai", "answer", "secret"], { status: "done" });
    setActiveProfileHeader("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");
    const resetFn = vi.fn();
    const unsub = onAuthReset(resetFn);

    clearProfileClientState(qc, false);
    unsub();

    expect(resetFn).toHaveBeenCalledTimes(1);
    expect(qc.getQueryData(["search", "secret"])).toBeUndefined();
    expect(qc.getQueryData(["ai", "answer", "secret"])).toBeUndefined();
    expect(localStorage.getItem("ze.theme")).toBe("dark");
    expect(localStorage.getItem("ze.verticals.available")).toBeNull();
  });
});

describe("Personal Settings vs /manage boundary", () => {
  test("key-mode Settings shows Account and private template warning, hides Providers", async () => {
    qc.setQueryData(authSessionQuery.queryKey, {
      authMode: "key",
      authenticated: true,
      profileId: "prf_member11111111111111111111",
    });
    qc.setQueryData(prefsQuery.queryKey, { ...DEFAULT_PREFS, favicons: false });

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <SettingsPage />
        </QueryClientProvider>,
      );
    });
    await flush();

    expect(container.querySelector("#account")).toBeTruthy();
    expect(container.querySelector("#providers")).toBeNull();
    expect(container.textContent).toContain("prf_member11111111111111111111");
    expect(container.textContent).toContain("Private keyed search template");
    // Must not expose installation AI endpoint config in personal settings.
    expect(container.textContent).not.toContain("Find models");
  });

  test("/manage loads only management endpoints and never calls profile session", async () => {
    vi.mocked(getManageSession).mockResolvedValueOnce({
      authMode: "key",
      authenticated: true,
      expiresAt: "2026-11-23T12:15:00Z",
    });

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <ManagePage />
        </QueryClientProvider>,
      );
    });
    await flush();

    expect(container.textContent).toContain("Installation management");
    expect(manageListProviders).toHaveBeenCalled();
    expect(manageGetAIConfig).toHaveBeenCalled();
    expect(getAuthSession).not.toHaveBeenCalled();
  });

  test("queued Profile A prefs edit cannot steal Profile B header when B also queues a save", async () => {
    setActiveProfileHeader("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");
    qc.setQueryData(prefsQuery.queryKey, {
      ...DEFAULT_PREFS,
      homeArea: { label: "SecretA", lat: 50, lon: 4, countryCode: "be" },
    });

    let rejectFirst!: (err: unknown) => void;
    vi.mocked(putPrefs)
      .mockImplementationOnce(
        () =>
          new Promise((_res, rej) => {
            rejectFirst = rej;
          }),
      )
      .mockImplementationOnce((payload) => Promise.resolve({ ...DEFAULT_PREFS, ...payload }));

    let mutatePrefs!: (patch: {
      openInNewTab?: boolean;
      favicons?: boolean;
      safeSearch?: 0 | 1 | 2;
    }) => void;
    function Harness() {
      const m = useUpdatePrefs();
      mutatePrefs = m.mutate;
      return null;
    }

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <Harness />
        </QueryClientProvider>,
      );
    });

    // Queue two edits under Profile A (first is in flight, second queued).
    await act(async () => {
      mutatePrefs({ openInNewTab: true });
      mutatePrefs({ favicons: false });
    });

    // Switch browser to Profile B and queue a B edit BEFORE Profile A's first save settles.
    clearProfileClientState(qc, false);
    setActiveProfileHeader("prf_bbbbbbbbbbbbbbbbbbbbbbbbbb");
    qc.setQueryData(prefsQuery.queryKey, {
      ...DEFAULT_PREFS,
      homeArea: { label: "HomeB", lat: 48, lon: 2, countryCode: "fr" },
    });
    await act(async () => {
      mutatePrefs({ safeSearch: 2 });
    });

    // Profile A's first save now rejects with 409.
    await act(async () => {
      rejectFirst(new ApiError(409, "profile_mismatch", "profile switched"));
    });
    await flush();
    await flush();

    // Exact 2 putPrefs calls: A's first (in-flight) and B's save. A's queued second edit
    // MUST NEVER send A's patch/homeArea under Profile B's header!
    expect(putPrefs).toHaveBeenCalledTimes(2);
    expect(putPrefs).toHaveBeenNthCalledWith(
      1,
      expect.objectContaining({
        homeArea: { label: "SecretA", lat: 50, lon: 4, countryCode: "be" },
      }),
      "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
    );
    expect(putPrefs).toHaveBeenNthCalledWith(
      2,
      expect.objectContaining({
        safeSearch: 2,
        favicons: true,
        homeArea: { label: "HomeB", lat: 48, lon: 2, countryCode: "fr" },
      }),
      "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
    );
  });

  test("useAuthCoordinator resetQueries immediately unmounts Profile A and refetches session", async () => {
    setActiveProfileHeader("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");
    vi.mocked(getAuthSession).mockResolvedValueOnce({
      authMode: "key",
      authenticated: true,
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
    });

    function CoordinatorAndSettings() {
      useAuthCoordinator(true);
      return <SettingsPage />;
    }

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <CoordinatorAndSettings />
        </QueryClientProvider>,
      );
    });
    await flush();
    expect(container.textContent).toContain("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");

    // Simulate cross-tab sign-out / 401 invalidation with a pending refetch so we verify
    // BOTH synchronous unmount of Profile A AND an actual /api/auth/session refetch!
    let resolveNextSession!: (v: { authMode: "key"; authenticated: false }) => void;
    vi.mocked(getAuthSession).mockImplementationOnce(
      () =>
        new Promise((res) => {
          resolveNextSession = res;
        }),
    );

    await act(async () => {
      window.dispatchEvent(new StorageEvent("storage", { key: "ze.auth.ping", newValue: "2" }));
    });
    await flush();

    // Profile A must already be unmounted while session refetch is in flight.
    expect(container.textContent).not.toContain("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");
    expect(getAuthSession).toHaveBeenCalledTimes(2);

    await act(async () => {
      resolveNextSession({ authMode: "key", authenticated: false });
    });
    await flush();
    expect(container.textContent).toContain("Private search profiles");
  });

  test("RootLayout RotatedKeyScreen keeps session observer mounted and clears key on cross-tab Profile B sign-in", async () => {
    navMock.pathname = "/settings";
    const newKey = "R".repeat(43);
    setPendingRotatedKey({
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
      accountKey: newKey,
    });
    vi.mocked(getAuthSession).mockResolvedValueOnce({ authMode: "key", authenticated: false });

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <RootLayout />
        </QueryClientProvider>,
      );
    });
    await flush();
    expect(container.textContent).toContain("Account key replaced");
    expect((container.querySelector("#ze-issued-key") as HTMLInputElement | null)?.value).toBe(
      newKey,
    );

    // Another tab signs in as Profile B and triggers cross-tab invalidation (storage ping).
    vi.mocked(getAuthSession).mockResolvedValueOnce({
      authMode: "key",
      authenticated: true,
      profileId: "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
    });
    await act(async () => {
      window.dispatchEvent(new StorageEvent("storage", { key: "ze.auth.ping", newValue: "1" }));
    });
    await flush();
    await flush();

    expect(getAuthSession).toHaveBeenCalledTimes(2);
    expect(container.textContent).not.toContain(newKey);
    expect(container.textContent).toContain("OutletView");
  });

  test("ClaimPage clears issued key and stale preview on cross-tab sign-out or profile switch", async () => {
    const issuedKey = "C".repeat(43);
    window.history.replaceState(null, "", "/claim#t=claimtok-switch");
    vi.mocked(getAuthSession).mockResolvedValue({ authMode: "key", authenticated: false });
    vi.mocked(previewClaim).mockResolvedValueOnce({
      kind: "owner_claim",
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
      expiresAt: "2026-11-24T00:00:00Z",
    });
    vi.mocked(redeemClaim).mockResolvedValueOnce({
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
      accountKey: issuedKey,
    });

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <ClaimPage kind="owner_claim" />
        </QueryClientProvider>,
      );
    });
    await flush();

    // After redeem, getAuthSession returns the newly claimed Profile A.
    vi.mocked(getAuthSession).mockResolvedValueOnce({
      authMode: "key",
      authenticated: true,
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
    });
    const btn = [...container.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("Claim profile"),
    )!;
    await act(async () => {
      btn.click();
    });
    await flush();
    expect((container.querySelector("#ze-issued-key") as HTMLInputElement | null)?.value).toBe(
      issuedKey,
    );

    // Tab 2 signs out (or switches to Profile B) -> clearProfileClientState fires onAuthReset!
    await act(async () => {
      clearProfileClientState(qc, false);
    });
    await flush();

    // Must hide Profile A's key AND must NOT fall back to Profile A's stale preview/profileId.
    expect(container.textContent).not.toContain(issuedKey);
    expect(container.textContent).not.toContain("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");
    expect(container.textContent).toContain("Session changed");
  });

  test("ClaimPage never flashes 'Session changed' while redeeming and retries a failed follow-up session check", async () => {
    const issuedKey = "K".repeat(43);
    window.history.replaceState(null, "", "/claim#t=claimtok-noflash");
    vi.mocked(getAuthSession).mockResolvedValueOnce({ authMode: "key", authenticated: false });
    vi.mocked(previewClaim).mockResolvedValueOnce({
      kind: "owner_claim",
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
      expiresAt: "2026-11-24T00:00:00Z",
    });
    vi.mocked(redeemClaim).mockResolvedValueOnce({
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
      accountKey: issuedKey,
    });

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <ClaimPage kind="owner_claim" />
        </QueryClientProvider>,
      );
    });
    await flush();

    // Cross-tab sign-out BEFORE redemption must not destroy the unredeemed claim page.
    await act(async () => {
      clearProfileClientState(qc, false);
    });
    await flush();
    expect(container.textContent).not.toContain("Session changed");
    expect(container.textContent).toContain("Claim profile");

    // Defer follow-up getAuthSession() to prove "Session changed" never flashes mid-redemption,
    // then reject it: the retry confirms the claimed profile before the key is shown.
    let rejectSession!: (err: unknown) => void;
    vi.mocked(getAuthSession)
      .mockImplementationOnce(
        () =>
          new Promise((_res, rej) => {
            rejectSession = rej;
          }),
      )
      .mockResolvedValue({
        authMode: "key",
        authenticated: true,
        profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
      });
    const btn = [...container.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("Claim profile"),
    )!;
    await act(async () => {
      btn.click();
    });
    await flush();
    expect(container.textContent).not.toContain("Session changed");

    await act(async () => {
      rejectSession(new ApiError(0, "network_error", "offline"));
    });
    await waitClaimRetries();
    expect(container.textContent).not.toContain("Session changed");
    expect((container.querySelector("#ze-issued-key") as HTMLInputElement | null)?.value).toBe(
      issuedKey,
    );
  });

  test("useProfileMutation binds profile synchronously and refuses to delete Profile B after offline switch", async () => {
    setActiveProfileHeader("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");
    const fetchSpy = vi
      .spyOn(globalThis, "fetch")
      .mockResolvedValue(new Response(null, { status: 204 }));
    onlineManager.setOnline(false);

    let runDelete!: () => void;
    function Harness() {
      const m = useProfileMutation({ mutationFn: deleteProfile });
      runDelete = () => m.mutate();
      return null;
    }

    try {
      await act(async () => {
        root.render(
          <QueryClientProvider client={qc}>
            <Harness />
          </QueryClientProvider>,
        );
      });
      await act(async () => {
        runDelete();
      });
      // Immediately ran under networkMode:"always" with Profile A's header, never deferred to B!
      expect(fetchSpy).toHaveBeenCalledTimes(1);
      const firstHeaders = fetchSpy.mock.calls[0]?.[1]?.headers as Record<string, string>;
      expect(firstHeaders["X-Ze-Profile"]).toBe("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");

      // Switching to Profile B and coming back online must not fire any deferred call for B.
      clearProfileClientState(qc, false);
      setActiveProfileHeader("prf_bbbbbbbbbbbbbbbbbbbbbbbbbb");
      onlineManager.setOnline(true);
      await flush();
      expect(fetchSpy).toHaveBeenCalledTimes(1);
    } finally {
      onlineManager.setOnline(true);
      fetchSpy.mockRestore();
    }
  });

  test("AccessPage refuses to redirect to /search if session switches before search handoff", async () => {
    window.history.replaceState(null, "", "/access#k=secretkey&q=%21priv+query");
    vi.mocked(exchangeAccessKey).mockResolvedValueOnce({
      status: "authenticated",
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
    });
    // Another tab switched the cookie to Profile B before /access completed handoff!
    vi.mocked(getAuthSession).mockResolvedValueOnce({
      authMode: "key",
      authenticated: true,
      profileId: "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
    });

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <AccessPage />
        </QueryClientProvider>,
      );
    });
    await flush();

    expect(container.textContent).toContain("session changed before search could run");
    expect(navMock.navigate).not.toHaveBeenCalled();
    expect(localStorage.getItem("ze.auth.ping")).not.toBeNull();
  });

  test("ClaimPage broadcasts when the redeem response is lost after the cookie may have switched", async () => {
    window.history.replaceState(null, "", "/claim#t=claimtok-lost-body");
    vi.mocked(getAuthSession).mockResolvedValue({ authMode: "key", authenticated: false });
    vi.mocked(previewClaim).mockResolvedValueOnce({
      kind: "owner_claim",
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
      expiresAt: "2026-11-24T00:00:00Z",
    });
    vi.mocked(redeemClaim).mockRejectedValueOnce(new TypeError("network error"));
    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <ClaimPage kind="owner_claim" />
        </QueryClientProvider>,
      );
    });
    await flush();
    expect(localStorage.getItem("ze.auth.ping")).toBeNull();
    await act(async () => {
      [...container.querySelectorAll("button")]
        .find((b) => b.textContent?.includes("Claim profile"))!
        .click();
    });
    await flush();
    expect(localStorage.getItem("ze.auth.ping")).not.toBeNull();
    // The link may already be used: say how to recover instead of a bare network error.
    expect(container.textContent).toContain("Connection lost");
    expect(container.textContent).toContain("replace its key in Settings → Account");
  });

  test("a lost rotate-key response tells every tab to recheck and says how to recover", async () => {
    setActiveProfileHeader("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");
    qc.setQueryData(authSessionQuery.queryKey, {
      authMode: "key",
      authenticated: true,
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
    });
    vi.mocked(getAuthSession).mockResolvedValue({ authMode: "key", authenticated: false });
    vi.mocked(rotateProfileKey).mockRejectedValueOnce(new TypeError("network error"));
    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <SettingsPage />
        </QueryClientProvider>,
      );
    });
    await flush();
    await act(async () => {
      [...container.querySelectorAll("button")]
        .find((b) => b.textContent?.includes("Replace key"))!
        .click();
    });
    await act(async () => {
      [...container.querySelectorAll("button")]
        .find((b) => b.textContent?.includes("Confirm key replacement"))!
        .click();
    });
    await flush();

    expect(localStorage.getItem("ze.auth.ping")).not.toBeNull();
    expect(container.textContent).toContain(
      "The connection dropped while replacing the account key",
    );
    expect(container.textContent).toContain("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");
  });

  test("an auth reset aborts a boot search prefetch still in flight", () => {
    const abort = new AbortController();
    window.__zeBoot = { search: "?q=cats", res: new Promise(() => {}), abort };
    clearProfileClientState(qc, false);
    expect(abort.signal.aborted).toBe(true);
    expect(window.__zeBoot).toBeUndefined();
  });

  test.each([{ reset: true }, { reset: false }])(
    "a boot search prefetch adopted by its query (reset: $reset)",
    async ({ reset }) => {
      const abort = new AbortController();
      let resolveBoot!: (r: Response) => void;
      const res = new Promise<Response>((resolve, reject) => {
        resolveBoot = resolve;
        abort.signal.addEventListener("abort", () => reject(abort.signal.reason));
      });
      window.__zeBoot = { search: "?q=cats", res, abort };
      const fetchSpy = vi.spyOn(globalThis, "fetch").mockRejectedValue(new TypeError("offline"));
      try {
        const search = qc.fetchQuery(searchQuery({ q: "cats" }));
        await flush();
        expect(window.__zeBoot).toBeUndefined();
        if (reset) {
          clearProfileClientState(qc, false);
          await expect(search).rejects.toThrow();
          await flush();
          expect(abort.signal.aborted).toBe(true);
        } else {
          resolveBoot(Response.json({ query: "cats", results: [{ title: "BootHit" }] }));
          expect((await search).results[0]?.title).toBe("BootHit");
          expect(abort.signal.aborted).toBe(false);
        }
        expect(fetchSpy).not.toHaveBeenCalled();
      } finally {
        fetchSpy.mockRestore();
      }
    },
  );

  test("key sign-in broadcasts on a lost response but not on a refused key", async () => {
    qc.setQueryData(authSessionQuery.queryKey, { authMode: "key", authenticated: false });
    vi.mocked(getAuthSession).mockResolvedValue({ authMode: "key", authenticated: false });
    const fetchSpy = vi
      .spyOn(globalThis, "fetch")
      .mockResolvedValueOnce(
        Response.json({ code: "invalid_key", error: "That key isn't valid." }, { status: 401 }),
      )
      .mockRejectedValueOnce(new TypeError("network error"));
    try {
      await act(async () => {
        root.render(
          <QueryClientProvider client={qc}>
            <SettingsPage />
          </QueryClientProvider>,
        );
      });
      await flush();
      const submitKey = async () => {
        const input = container.querySelector<HTMLInputElement>('input[type="password"]')!;
        await act(async () => {
          Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(
            input,
            "K".repeat(43),
          );
          input.dispatchEvent(new Event("input", { bubbles: true }));
        });
        await act(async () => {
          input.closest("form")!.requestSubmit();
        });
        await flush();
      };
      await submitKey();
      expect(localStorage.getItem("ze.auth.ping")).toBeNull();
      await submitKey();
      expect(localStorage.getItem("ze.auth.ping")).not.toBeNull();
    } finally {
      fetchSpy.mockRestore();
    }
  });

  test("AccessPage broadcasts when the exchange response is lost, but not on an API refusal", async () => {
    window.history.replaceState(null, "", "/access#k=secretkey&q=cats");
    vi.mocked(exchangeAccessKey).mockRejectedValueOnce(new ApiError(401, "invalid_key", "nope"));
    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <AccessPage />
        </QueryClientProvider>,
      );
    });
    await flush();
    expect(localStorage.getItem("ze.auth.ping")).toBeNull();
    await act(async () => root.unmount());

    // Set-Cookie may have landed before the body was lost.
    root = createRoot(container);
    window.history.replaceState(null, "", "/access#k=secretkey&q=cats");
    vi.mocked(exchangeAccessKey).mockRejectedValueOnce(new TypeError("network error"));
    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <AccessPage />
        </QueryClientProvider>,
      );
    });
    await flush();
    expect(localStorage.getItem("ze.auth.ping")).not.toBeNull();
  });

  test("AccessPage tells other tabs to drop the old profile when the follow-up session check fails", async () => {
    window.history.replaceState(null, "", "/access#k=secretkey&q=cats");
    vi.mocked(exchangeAccessKey).mockResolvedValueOnce({
      status: "authenticated",
      profileId: "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
    });
    vi.mocked(getAuthSession).mockRejectedValueOnce(new ApiError(0, "network_error", "offline"));

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <AccessPage />
        </QueryClientProvider>,
      );
    });
    await flush();

    expect(container.textContent).toContain("Could not verify the signed-in profile");
    // The exchange already set B's cookie: a tab still showing A must be told.
    expect(localStorage.getItem("ze.auth.ping")).not.toBeNull();
  });

  test("canceled authSessionQuery lookup cannot overwrite activeProfileHeader after resetQueries", async () => {
    let resolveA!: (v: { authMode: "key"; authenticated: true; profileId: string }) => void;
    vi.mocked(getAuthSession)
      .mockImplementationOnce(
        () =>
          new Promise((res) => {
            resolveA = res;
          }),
      )
      .mockResolvedValueOnce({
        authMode: "key",
        authenticated: true,
        profileId: "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
      });

    const pA = qc.fetchQuery(authSessionQuery);
    clearProfileClientState(qc, false);
    await qc.resetQueries({ queryKey: authSessionQuery.queryKey });
    await qc.fetchQuery(authSessionQuery);
    expect(getActiveProfileHeader()).toBe("prf_bbbbbbbbbbbbbbbbbbbbbbbbbb");

    // Releasing the stale Profile A response must NOT overwrite Profile B's header or cached session!
    resolveA({
      authMode: "key",
      authenticated: true,
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
    });
    await pA.catch(() => {});
    expect(getActiveProfileHeader()).toBe("prf_bbbbbbbbbbbbbbbbbbbbbbbbbb");
    expect(qc.getQueryData(authSessionQuery.queryKey)).toEqual({
      authMode: "key",
      authenticated: true,
      profileId: "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
    });
  });

  test("superseded in-flight authSessionQuery cannot overwrite applyAuthSession cache", async () => {
    let resolveStale!: (v: { authMode: "key"; authenticated: false }) => void;
    vi.mocked(getAuthSession).mockImplementationOnce(
      () =>
        new Promise((res) => {
          resolveStale = res;
        }),
    );

    const stalePromise = qc.fetchQuery(authSessionQuery);
    // While the old session lookup is still in flight, user signs into Profile B via applyAuthSession.
    applyAuthSession(
      qc,
      { authMode: "key", authenticated: true, profileId: "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb" },
      false,
    );

    // Late stale response resolves as signed out — MUST NOT overwrite Profile B in cache or header!
    resolveStale({ authMode: "key", authenticated: false });
    await stalePromise.catch(() => {});

    expect(getActiveProfileHeader()).toBe("prf_bbbbbbbbbbbbbbbbbbbbbbbbbb");
    expect(qc.getQueryData(authSessionQuery.queryKey)).toEqual({
      authMode: "key",
      authenticated: true,
      profileId: "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
    });
  });

  test("ClaimPage still reveals the key after a harmless epoch bump once the live session confirms the claimed profile", async () => {
    const issuedKey = "H".repeat(43);
    window.history.replaceState(null, "", "/claim#t=claimtok-harmless-bump");
    vi.mocked(getAuthSession).mockResolvedValueOnce({ authMode: "key", authenticated: false });
    vi.mocked(previewClaim).mockResolvedValueOnce({
      kind: "owner_claim",
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
      expiresAt: "2026-11-24T00:00:00Z",
    });
    vi.mocked(redeemClaim).mockResolvedValueOnce({
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
      accountKey: issuedKey,
    });
    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <ClaimPage kind="owner_claim" />
        </QueryClientProvider>,
      );
    });
    await flush();

    let resolveFirst!: (v: { authMode: "key"; authenticated: boolean; profileId?: string }) => void;
    vi.mocked(getAuthSession)
      .mockImplementationOnce(
        () =>
          new Promise((res) => {
            resolveFirst = res;
          }),
      )
      .mockResolvedValue({
        authMode: "key",
        authenticated: true,
        profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
      });
    await act(async () => {
      [...container.querySelectorAll("button")]
        .find((b) => b.textContent?.includes("Claim profile"))!
        .click();
    });
    await flush();
    // A focus refetch in this tab notices the new cookie and bumps the epoch.
    await act(async () => {
      clearProfileClientState(qc, false);
      resolveFirst({
        authMode: "key",
        authenticated: true,
        profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
      });
    });
    await flush();

    expect(container.textContent).not.toContain("Session changed");
    expect((container.querySelector("#ze-issued-key") as HTMLInputElement | null)?.value).toBe(
      issuedKey,
    );
  });

  test("ClaimPage never assumes the session when every follow-up check fails, even with no observed epoch change", async () => {
    const issuedKey = "F".repeat(43);
    window.history.replaceState(null, "", "/claim#t=claimtok-all-fail");
    vi.mocked(getAuthSession).mockResolvedValueOnce({ authMode: "key", authenticated: false });
    vi.mocked(previewClaim).mockResolvedValueOnce({
      kind: "owner_claim",
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
      expiresAt: "2026-11-24T00:00:00Z",
    });
    vi.mocked(redeemClaim).mockResolvedValueOnce({
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
      accountKey: issuedKey,
    });
    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <ClaimPage kind="owner_claim" />
        </QueryClientProvider>,
      );
    });
    await flush();
    // Another tab may have switched the shared cookie without this tab hearing yet.
    vi.mocked(getAuthSession).mockRejectedValue(new ApiError(0, "network_error", "offline"));
    await act(async () => {
      [...container.querySelectorAll("button")]
        .find((b) => b.textContent?.includes("Claim profile"))!
        .click();
    });
    await waitClaimRetries();

    expect(container.textContent).not.toContain(issuedKey);
    expect(container.querySelector("#ze-issued-key")).toBeNull();
    // The cookie already changed: other tabs are told to drop cached profile state.
    expect(localStorage.getItem("ze.auth.ping")).not.toBeNull();
    // The browser may still be signed in to the claimed profile: offer self-service first.
    expect(container.textContent).toContain("Couldn't confirm your session");
    expect(container.textContent).toContain("replace its key in Settings → Account");
    expect(container.textContent).toContain("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");
  });

  test("ClaimPage refuses to synthesize Profile A key when another tab switches during failed follow-up session check", async () => {
    const issuedKey = "S".repeat(43);
    window.history.replaceState(null, "", "/claim#t=claimtok-race-fail");
    vi.mocked(getAuthSession).mockResolvedValueOnce({ authMode: "key", authenticated: false });
    vi.mocked(previewClaim).mockResolvedValueOnce({
      kind: "owner_claim",
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
      expiresAt: "2026-11-24T00:00:00Z",
    });
    vi.mocked(redeemClaim).mockResolvedValueOnce({
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
      accountKey: issuedKey,
    });

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <ClaimPage kind="owner_claim" />
        </QueryClientProvider>,
      );
    });
    await flush();

    let rejectSession!: (err: unknown) => void;
    vi.mocked(getAuthSession)
      .mockImplementationOnce(
        () =>
          new Promise((_res, rej) => {
            rejectSession = rej;
          }),
      )
      .mockRejectedValue(new ApiError(0, "network_error", "offline"));
    const btn = [...container.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("Claim profile"),
    )!;
    await act(async () => {
      btn.click();
    });
    await flush();

    // Another tab switches to Profile B while follow-up getAuthSession is pending, then getAuthSession fails.
    await act(async () => {
      clearProfileClientState(qc, false);
      setActiveProfileHeader("prf_bbbbbbbbbbbbbbbbbbbbbbbbbb");
      rejectSession(new ApiError(0, "network_error", "aborted"));
    });
    await waitClaimRetries();

    expect(container.textContent).not.toContain(issuedKey);
    expect(container.querySelector("#ze-issued-key")).toBeNull();
    expect(container.textContent).toContain("ask the server operator for a recovery link");
  });

  test("key rotation preserves one-time replacement key even if concurrent session refresh observes revoked session and unmounts Settings", async () => {
    const rotatedKey = "Z".repeat(43);
    setActiveProfileHeader("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");
    qc.setQueryData(authSessionQuery.queryKey, {
      authMode: "key",
      authenticated: true,
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
    });

    let resolveRotate!: (v: { profileId: string; accountKey: string }) => void;
    vi.mocked(rotateProfileKey).mockImplementationOnce(
      () =>
        new Promise((res) => {
          resolveRotate = res;
        }),
    );
    // Live server confirms browser is signed out (from rotation's own revocation).
    vi.mocked(getAuthSession).mockResolvedValue({ authMode: "key", authenticated: false });

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <SettingsPage />
        </QueryClientProvider>,
      );
    });
    await flush();

    const openRotateBtn = [...container.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("Replace key"),
    )!;
    await act(async () => {
      openRotateBtn.click();
    });
    const confirmBtn = [...container.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("Confirm key replacement"),
    )!;
    await act(async () => {
      confirmBtn.click();
    });

    // Simulate a background session refresh observing the just-revoked session AND
    // unmounting AccountSection (switching SettingsPage to SignInGate) BEFORE rotate-key responds!
    await act(async () => {
      clearProfileClientState(qc, false);
      qc.setQueryData(authSessionQuery.queryKey, { authMode: "key", authenticated: false });
    });
    await flush();
    expect(container.textContent).toContain("Private search profiles");

    await act(async () => {
      resolveRotate({ profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa", accountKey: rotatedKey });
    });
    await flush();

    // Replacement key MUST still be shown so the user is not locked out!
    expect(container.textContent).toContain("Account key replaced");
    expect((container.querySelector("#ze-issued-key") as HTMLInputElement | null)?.value).toBe(
      rotatedKey,
    );
  });

  test("late rotation response never reveals Profile A key when another tab switched to Profile B", async () => {
    const rotatedKey = "Q".repeat(43);
    setActiveProfileHeader("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");
    qc.setQueryData(authSessionQuery.queryKey, {
      authMode: "key",
      authenticated: true,
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
    });

    let resolveRotate!: (v: { profileId: string; accountKey: string }) => void;
    vi.mocked(rotateProfileKey).mockImplementationOnce(
      () =>
        new Promise((res) => {
          resolveRotate = res;
        }),
    );

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <SettingsPage />
        </QueryClientProvider>,
      );
    });
    await flush();

    const openRotateBtn = [...container.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("Replace key"),
    )!;
    await act(async () => {
      openRotateBtn.click();
    });
    const confirmBtn = [...container.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("Confirm key replacement"),
    )!;
    await act(async () => {
      confirmBtn.click();
    });

    // Simulate Tab 2 signing into Profile B: coordinator clears activeProfileHeader to null
    // while session recheck is in flight, and live /api/auth/session now returns Profile B!
    vi.mocked(getAuthSession).mockResolvedValue({
      authMode: "key",
      authenticated: true,
      profileId: "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
    });
    await act(async () => {
      clearProfileClientState(qc, false);
    });
    await act(async () => {
      resolveRotate({ profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa", accountKey: rotatedKey });
    });
    await flush();

    // Profile A's rotated key MUST NEVER appear, and Profile B's session is applied!
    expect(container.textContent).not.toContain(rotatedKey);
    expect(getActiveProfileHeader()).toBe("prf_bbbbbbbbbbbbbbbbbbbbbbbbbb");
    // ...but the user is told which profile's key was hidden and how to recover.
    expect(container.textContent).toContain("so the new key was not shown");
    expect(container.textContent).toContain("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");
  });

  test("hidden rotation key still shows the recovery notice after Settings unmounted to the sign-in gate", async () => {
    const rotatedKey = "R".repeat(43);
    setActiveProfileHeader("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");
    qc.setQueryData(authSessionQuery.queryKey, {
      authMode: "key",
      authenticated: true,
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
    });
    let resolveRotate!: (v: { profileId: string; accountKey: string }) => void;
    vi.mocked(rotateProfileKey).mockImplementationOnce(
      () =>
        new Promise((res) => {
          resolveRotate = res;
        }),
    );
    vi.mocked(getAuthSession).mockRejectedValue(new Error("offline"));

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <SettingsPage />
        </QueryClientProvider>,
      );
    });
    await flush();
    await act(async () => {
      [...container.querySelectorAll("button")]
        .find((b) => b.textContent?.includes("Replace key"))!
        .click();
    });
    await act(async () => {
      [...container.querySelectorAll("button")]
        .find((b) => b.textContent?.includes("Confirm key replacement"))!
        .click();
    });
    // A background refresh observes the revoked session and unmounts AccountSection.
    await act(async () => {
      clearProfileClientState(qc, false);
      qc.setQueryData(authSessionQuery.queryKey, { authMode: "key", authenticated: false });
    });
    await flush();
    expect(container.textContent).toContain("Private search profiles");

    await act(async () => {
      resolveRotate({ profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa", accountKey: rotatedKey });
    });
    await flush();

    expect(container.textContent).not.toContain(rotatedKey);
    expect(container.textContent).toContain("so the new key was not shown");
  });

  test("fetchSearch aborts instead of falling back to Profile B when __zeBoot carries _p=prf_A", async () => {
    setActiveProfileHeader("prf_bbbbbbbbbbbbbbbbbbbbbbbbbb");
    window.__zeBoot = {
      search: "?q=cats&_p=prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
      res: Promise.resolve(new Response(null, { status: 409 })),
    };
    const fetchSpy = vi.spyOn(globalThis, "fetch");
    try {
      await expect(fetchSearch({ q: "cats" })).rejects.toThrow("profile switched");
      expect(fetchSpy).not.toHaveBeenCalled();
    } finally {
      fetchSpy.mockRestore();
    }
  });

  test("ClaimPage recovers from 409 confirm_switch_required when active profile changes from A to B", async () => {
    const issuedKey = "M".repeat(43);
    window.history.replaceState(null, "", "/invite#t=invtok-switch-recover");
    vi.mocked(getAuthSession)
      .mockResolvedValueOnce({
        authMode: "key",
        authenticated: true,
        profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
      })
      .mockResolvedValueOnce({
        authMode: "key",
        authenticated: true,
        profileId: "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
      })
      .mockResolvedValueOnce({
        authMode: "key",
        authenticated: true,
        profileId: "prf_cccccccccccccccccccccccccc",
      });
    vi.mocked(previewClaim).mockResolvedValueOnce({
      kind: "invite",
      expiresAt: "2026-11-24T00:00:00Z",
      currentProfileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
    });
    vi.mocked(redeemClaim)
      .mockRejectedValueOnce(
        new ApiError(
          409,
          "confirm_switch_required",
          "confirm switching away from profile prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
        ),
      )
      .mockResolvedValueOnce({
        profileId: "prf_cccccccccccccccccccccccccc",
        accountKey: issuedKey,
      });

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <ClaimPage kind="invite" />
        </QueryClientProvider>,
      );
    });
    await flush();
    expect(container.textContent).toContain("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");

    // User confirms switch away from A, but Tab 2 already switched to B -> server returns 409!
    await act(async () => {
      (container.querySelector('input[type="checkbox"]') as HTMLInputElement).click();
    });
    const getRedeemBtn = () =>
      [...container.querySelectorAll("button")].find((b) =>
        b.textContent?.includes("Create private profile"),
      )!;
    await act(async () => {
      getRedeemBtn().click();
    });
    await flush();
    await flush();

    // Live session refreshed to B -> checkbox must now name B (NOT stale A!) and be unchecked.
    expect(container.textContent).toContain("prf_bbbbbbbbbbbbbbbbbbbbbbbbbb");
    expect(container.textContent).not.toContain("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");
    const cb = container.querySelector('input[type="checkbox"]') as HTMLInputElement;
    expect(cb.checked).toBe(false);

    // User confirms switching away from B -> submits expectedCurrentProfileId = prf_B and succeeds!
    await act(async () => {
      cb.click();
    });
    await act(async () => {
      getRedeemBtn().click();
    });
    await flush();
    await flush();

    expect(redeemClaim).toHaveBeenNthCalledWith(
      2,
      "invite",
      "invtok-switch-recover",
      true,
      "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
    );
    expect((container.querySelector("#ze-issued-key") as HTMLInputElement | null)?.value).toBe(
      issuedKey,
    );
  });

  test("AccessPage re-prompts with updated profile when switch confirmation hits stale currentProfileId", async () => {
    window.history.replaceState(null, "", "/access#k=targetkey43");
    vi.mocked(exchangeAccessKey)
      .mockResolvedValueOnce({
        status: "confirm_switch",
        currentProfileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
        targetProfileId: "prf_cccccccccccccccccccccccccc",
      })
      .mockResolvedValueOnce({
        status: "confirm_switch",
        currentProfileId: "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
        targetProfileId: "prf_cccccccccccccccccccccccccc",
      })
      .mockResolvedValueOnce({
        status: "authenticated",
        profileId: "prf_cccccccccccccccccccccccccc",
      });
    vi.mocked(getAuthSession).mockResolvedValueOnce({
      authMode: "key",
      authenticated: true,
      profileId: "prf_cccccccccccccccccccccccccc",
    });

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <AccessPage />
        </QueryClientProvider>,
      );
    });
    await flush();
    expect(container.textContent).toContain("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");

    const switchBtn = () =>
      [...container.querySelectorAll("button")].find((b) =>
        b.textContent?.includes("Switch profile"),
      )!;
    // First confirm names A, server says browser is now B -> re-prompts naming B!
    await act(async () => {
      switchBtn().click();
    });
    await flush();
    expect(exchangeAccessKey).toHaveBeenNthCalledWith(
      2,
      "targetkey43",
      true,
      "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
    );
    expect(container.textContent).toContain("prf_bbbbbbbbbbbbbbbbbbbbbbbbbb");

    // Second confirm names B -> succeeds!
    await act(async () => {
      switchBtn().click();
    });
    await flush();
    expect(exchangeAccessKey).toHaveBeenNthCalledWith(
      3,
      "targetkey43",
      true,
      "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
    );
    expect(navMock.navigate).toHaveBeenCalledWith({ to: "/", replace: true });
  });

  test("fetchSearch discards cross-profile or stale-401 __zeBoot responses", async () => {
    setActiveProfileHeader("prf_bbbbbbbbbbbbbbbbbbbbbbbbbb");
    window.__zeBoot = {
      search: "?q=cats",
      res: Promise.resolve(
        new Response(JSON.stringify({ query: "cats", results: [{ title: "ProfileA" }] }), {
          status: 200,
          headers: {
            "Content-Type": "application/json",
            "X-Ze-Profile": "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
          },
        }),
      ),
    };
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
      new Response(JSON.stringify({ query: "cats", results: [{ title: "ProfileB" }] }), {
        status: 200,
        headers: {
          "Content-Type": "application/json",
          "X-Ze-Profile": "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
        },
      }),
    );
    try {
      const res = await fetchSearch({ q: "cats" });
      expect(fetchSpy).toHaveBeenCalledTimes(1);
      expect(res.results[0]?.title).toBe("ProfileB");
    } finally {
      fetchSpy.mockRestore();
    }
  });

  test("authSessionQuery wipes previous profile caches when session switches profiles", async () => {
    setActiveProfileHeader("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");
    qc.setQueryData(prefsQuery.queryKey, {
      ...DEFAULT_PREFS,
      homeArea: { label: "ProfileACity", lat: 50, lon: 4, countryCode: "be" },
    });
    vi.mocked(getAuthSession).mockResolvedValueOnce({
      authMode: "key",
      authenticated: true,
      profileId: "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
    });

    await qc.fetchQuery(authSessionQuery);

    // Switching from A to B on session refetch must wipe A's cached prefs!
    expect(qc.getQueryData(prefsQuery.queryKey)).toBeUndefined();
  });

  test("cold load null -> profile preserves and adopts matching __zeBoot search prefetch", async () => {
    setActiveProfileHeader(null);
    window.__zeBoot = {
      search: "?q=cats",
      res: Promise.resolve(
        new Response(JSON.stringify({ query: "cats", results: [{ title: "BootHitA" }] }), {
          status: 200,
          headers: {
            "Content-Type": "application/json",
            "X-Ze-Profile": "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
          },
        }),
      ),
    };
    vi.mocked(getAuthSession).mockResolvedValueOnce({
      authMode: "key",
      authenticated: true,
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
    });

    await qc.fetchQuery(authSessionQuery);
    const fetchSpy = vi.spyOn(globalThis, "fetch");
    try {
      const res = await fetchSearch({ q: "cats" });
      expect(fetchSpy).not.toHaveBeenCalled();
      expect(res.results[0]?.title).toBe("BootHitA");
    } finally {
      fetchSpy.mockRestore();
    }
  });

  test("pendingRotatedKey stays visible while signed out, and clears if a different profile signs in", async () => {
    const newKey = "R".repeat(43);
    setPendingRotatedKey({
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
      accountKey: newKey,
    });
    // Refetch while signed out keeps rotated key visible.
    vi.mocked(getAuthSession).mockResolvedValueOnce({ authMode: "key", authenticated: false });
    await qc.fetchQuery(authSessionQuery);
    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <SettingsPage />
        </QueryClientProvider>,
      );
    });
    expect(container.textContent).toContain("Account key replaced");

    // Another tab signing into Profile B clears Profile A's rotated key immediately!
    vi.mocked(getAuthSession).mockResolvedValueOnce({
      authMode: "key",
      authenticated: true,
      profileId: "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
    });
    await qc.fetchQuery(authSessionQuery);
    await flush();
    expect(container.textContent).not.toContain(newKey);
  });

  test("ClaimPage rejects late getAuthSession response if authEpoch changed while in flight", async () => {
    const issuedKey = "Z".repeat(43);
    window.history.replaceState(null, "", "/invite#t=invtok-late-sess");
    vi.mocked(getAuthSession).mockResolvedValueOnce({ authMode: "key", authenticated: false });
    vi.mocked(previewClaim).mockResolvedValueOnce({
      kind: "invite",
      expiresAt: "2030-01-01T00:00:00Z",
    });
    vi.mocked(redeemClaim).mockResolvedValueOnce({
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
      accountKey: issuedKey,
    });

    let resolveLateSession!: (v: {
      authMode: "key";
      authenticated: boolean;
      profileId?: string;
    }) => void;
    vi.mocked(getAuthSession)
      .mockImplementationOnce(
        () =>
          new Promise((res) => {
            resolveLateSession = res;
          }),
      )
      // The retry asks the live server, which now reports Profile B.
      .mockResolvedValue({
        authMode: "key",
        authenticated: true,
        profileId: "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
      });

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <ClaimPage kind="invite" />
        </QueryClientProvider>,
      );
    });
    await flush();

    const createBtn = [...container.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("Create private profile"),
    )!;
    await act(async () => {
      createBtn.click();
    });
    await flush();

    // Another tab switches to Profile B while ClaimPage's getAuthSession() is in flight!
    await act(async () => {
      applyAuthSession(
        qc,
        {
          authMode: "key",
          authenticated: true,
          profileId: "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
        },
        false,
      );
    });

    // Now the stale getAuthSession() (captured before the switch) resolves with Profile A!
    await act(async () => {
      resolveLateSession({
        authMode: "key",
        authenticated: true,
        profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
      });
    });
    await flush();

    // Profile A's permanent key MUST NOT be revealed and Profile B MUST remain active!
    expect(container.textContent).not.toContain(issuedKey);
    expect(container.textContent).toContain("Session changed");
    expect(getActiveProfileHeader()).toBe("prf_bbbbbbbbbbbbbbbbbbbbbbbbbb");
  });

  test("ClaimPage switch confirmation automatically unchecks if active profile changes A -> B", async () => {
    window.history.replaceState(null, "", "/invite#t=invtok-bind-confirm");
    qc.setQueryData(authSessionQuery.queryKey, {
      authMode: "key",
      authenticated: true,
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
    });
    vi.mocked(previewClaim).mockResolvedValueOnce({
      kind: "invite",
      expiresAt: "2030-01-01T00:00:00Z",
      currentProfileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
    });

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <ClaimPage kind="invite" />
        </QueryClientProvider>,
      );
    });
    await flush();

    const checkbox = container.querySelector('input[type="checkbox"]') as HTMLInputElement;
    expect(checkbox.checked).toBe(false);
    await act(async () => {
      checkbox.click();
    });
    expect(checkbox.checked).toBe(true);

    // Cross-tab switch updates live session to Profile B before the user submits!
    await act(async () => {
      qc.setQueryData(authSessionQuery.queryKey, {
        authMode: "key",
        authenticated: true,
        profileId: "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
      });
    });
    await flush();

    const checkboxAfter = container.querySelector('input[type="checkbox"]') as HTMLInputElement;
    const submitBtn = [...container.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("Create private profile"),
    ) as HTMLButtonElement;
    expect(checkboxAfter.checked).toBe(false);
    expect(submitBtn.disabled).toBe(true);
    expect(container.textContent).toContain("prf_bbbbbbbbbbbbbbbbbbbbbbbbbb");
  });

  test("rotate-key retries on harmless mid-flight epoch bump (never silently loses key) and never applies stale B over C", async () => {
    const rotatedKey = "K".repeat(43);
    setActiveProfileHeader("prf_aaaaaaaaaaaaaaaaaaaaaaaaaa");
    qc.setQueryData(authSessionQuery.queryKey, {
      authMode: "key",
      authenticated: true,
      profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa",
    });

    let resolveRotate!: (v: { profileId: string; accountKey: string }) => void;
    vi.mocked(rotateProfileKey).mockImplementationOnce(
      () =>
        new Promise((res) => {
          resolveRotate = res;
        }),
    );

    let resolveFirstCheck!: (v: {
      authMode: "key";
      authenticated: boolean;
      profileId?: string;
    }) => void;
    vi.mocked(getAuthSession)
      .mockImplementationOnce(
        () =>
          new Promise((res) => {
            resolveFirstCheck = res;
          }),
      )
      .mockResolvedValueOnce({ authMode: "key", authenticated: false });

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <SettingsPage />
        </QueryClientProvider>,
      );
    });
    await flush();

    await act(async () => {
      [...container.querySelectorAll("button")]
        .find((b) => b.textContent?.includes("Replace key"))!
        .click();
    });
    await act(async () => {
      [...container.querySelectorAll("button")]
        .find((b) => b.textContent?.includes("Confirm key replacement"))!
        .click();
    });

    // Trigger onSuccessAfterEpochChange via an auth reset while rotate-key is in flight.
    await act(async () => {
      clearProfileClientState(qc, false);
      qc.setQueryData(authSessionQuery.queryKey, { authMode: "key", authenticated: false });
    });
    await act(async () => {
      resolveRotate({ profileId: "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa", accountKey: rotatedKey });
    });
    await flush();

    // Another harmless 401 bumps authEpoch while getAuthSession() attempt #1 is in flight!
    await act(async () => {
      clearProfileClientState(qc, false);
    });
    // Attempt #1 resolves with a stale different-profile response; because authEpoch changed,
    // it MUST NOT apply B — it retries and confirms unauthenticated on attempt #2, revealing the key!
    await act(async () => {
      resolveFirstCheck({
        authMode: "key",
        authenticated: true,
        profileId: "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb",
      });
    });
    await flush();

    expect(container.textContent).toContain("Account key replaced");
    expect((container.querySelector("#ze-issued-key") as HTMLInputElement | null)?.value).toBe(
      rotatedKey,
    );
  });
});

describe("unknown auth mode retry state", () => {
  test.each([
    {
      name: "signed-out key mode",
      session: { authMode: "key", authenticated: false },
    },
    {
      name: "signed-in key mode",
      session: {
        authMode: "key",
        authenticated: true,
        profileId: "prf_member11111111111111111111",
      },
    },
    {
      name: "confirmed none mode",
      session: { authMode: "none", authenticated: true },
    },
  ])(
    "Settings shows a connection error and withholds installation controls/requests until retry resolves ($name)",
    async ({ session }) => {
      vi.mocked(getAuthSession).mockRejectedValueOnce(
        new ApiError(0, "network", "Can't reach ze-search. Check your connection and try again."),
      );

      await act(async () => {
        root.render(
          <QueryClientProvider client={qc}>
            <SettingsPage />
          </QueryClientProvider>,
        );
      });
      await flush();

      // Connection error + retry action shown; no none-mode or installation controls rendered.
      expect(container.querySelector('[role="alert"]')?.textContent).toContain(
        "Couldn't connect to ze-search",
      );
      expect(container.textContent).toContain(
        "Can't reach ze-search. Check your connection and try again.",
      );
      expect(container.querySelector("#providers")).toBeNull();
      expect(container.textContent).not.toContain("Find models");
      expect(container.textContent).not.toContain("Endpoint URL");
      expect(container.textContent).not.toContain("Private search profiles");
      expect(listProviders).not.toHaveBeenCalled();
      expect(getAIConfig).not.toHaveBeenCalled();
      expect(getAIStatus).not.toHaveBeenCalled();
      expect(getPrefs).not.toHaveBeenCalled();

      // Defer retry resolution so we verify the retry button disables while checking
      // and installation controls stay hidden until the mode is confirmed.
      let resolveRetry!: (s: typeof session) => void;
      vi.mocked(getAuthSession).mockImplementationOnce(
        () =>
          new Promise((res) => {
            resolveRetry = res;
          }),
      );
      const retryBtn = [...container.querySelectorAll("button")].find((b) =>
        b.textContent?.includes("Try again"),
      )!;
      expect(retryBtn).toBeTruthy();

      await act(async () => {
        retryBtn.click();
      });
      await flush();

      expect(getAuthSession).toHaveBeenCalledTimes(2);
      expect(retryBtn.disabled).toBe(true);
      expect(container.querySelector("#providers")).toBeNull();
      expect(listProviders).not.toHaveBeenCalled();
      expect(getAIConfig).not.toHaveBeenCalled();

      await act(async () => {
        resolveRetry(session);
      });
      await flush();

      if (session.authMode === "key" && !session.authenticated) {
        expect(container.textContent).toContain("Private search profiles");
        expect(container.querySelector("#providers")).toBeNull();
        expect(listProviders).not.toHaveBeenCalled();
        expect(getAIConfig).not.toHaveBeenCalled();
        expect(getPrefs).not.toHaveBeenCalled();
      } else if (session.authMode === "key" && session.authenticated) {
        expect(container.querySelector("#account")).toBeTruthy();
        expect(container.querySelector("#providers")).toBeNull();
        expect(container.textContent).toContain(session.profileId);
        expect(container.textContent).not.toContain("Find models");
        expect(listProviders).not.toHaveBeenCalled();
        expect(getAIConfig).not.toHaveBeenCalled();
        expect(getAIStatus).toHaveBeenCalled();
        expect(getPrefs).toHaveBeenCalled();
      } else {
        expect(container.querySelector("#providers")).toBeTruthy();
        expect(container.querySelector("#account")).toBeNull();
        expect(container.textContent).toContain("Find models");
        expect(listProviders).toHaveBeenCalled();
        expect(getAIConfig).toHaveBeenCalled();
        expect(getPrefs).toHaveBeenCalled();
      }
    },
  );

  test.each([
    {
      name: "signed-out key mode",
      session: { authMode: "key", authenticated: false },
    },
    {
      name: "signed-in key mode",
      session: {
        authMode: "key",
        authenticated: true,
        profileId: "prf_home1111111111111111111111",
      },
    },
    {
      name: "confirmed none mode",
      session: { authMode: "none", authenticated: true },
    },
  ])("Home shows a connection error until retry resolves ($name)", async ({ session }) => {
    vi.mocked(getAuthSession)
      .mockRejectedValueOnce(new TypeError("Failed to fetch"))
      .mockResolvedValueOnce(session);

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <HomePage />
        </QueryClientProvider>,
      );
    });
    await flush();

    expect(container.querySelector('[role="alert"]')?.textContent).toContain(
      "Couldn't connect to ze-search",
    );
    expect(container.querySelector('a[href="/settings"]')).toBeNull();
    expect(container.textContent).not.toContain("Wikipedia");
    expect(getPrefs).not.toHaveBeenCalled();

    const retryBtn = [...container.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("Try again"),
    )!;
    await act(async () => {
      retryBtn.click();
    });
    await flush();

    if (session.authMode === "key" && !session.authenticated) {
      expect(container.textContent).toContain("Private search profiles");
      expect(container.querySelector('a[href="/settings"]')).toBeNull();
      expect(getPrefs).not.toHaveBeenCalled();
    } else {
      expect(container.querySelector('a[href="/settings"]')).toBeTruthy();
      expect(container.textContent).toContain("Wikipedia");
      expect(getPrefs).toHaveBeenCalled();
    }
  });

  test("offline cold load still attempts session check and shows retry instead of a blank screen", async () => {
    onlineManager.setOnline(false);
    vi.mocked(getAuthSession).mockRejectedValueOnce(
      new ApiError(0, "network", "Can't reach ze-search. Check your connection and try again."),
    );
    try {
      await act(async () => {
        root.render(
          <QueryClientProvider client={qc}>
            <SettingsPage />
          </QueryClientProvider>,
        );
      });
      await flush();
      expect(getAuthSession).toHaveBeenCalledTimes(1);
      expect(container.querySelector('[role="alert"]')?.textContent).toContain(
        "Couldn't connect to ze-search",
      );
      expect(container.querySelector("#providers")).toBeNull();
    } finally {
      onlineManager.setOnline(true);
    }
  });

  test("unexpected authMode payload is treated as unknown and retried safely", async () => {
    vi.mocked(getAuthSession)
      .mockResolvedValueOnce({ authMode: "", authenticated: false })
      .mockResolvedValueOnce({ authMode: "key", authenticated: false });

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <SettingsPage />
        </QueryClientProvider>,
      );
    });
    await flush();

    expect(container.querySelector('[role="alert"]')?.textContent).toContain(
      "Received an unexpected response from ze-search.",
    );
    expect(container.querySelector("#providers")).toBeNull();
    expect(listProviders).not.toHaveBeenCalled();
    expect(getAIConfig).not.toHaveBeenCalled();

    const retryBtn = [...container.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("Try again"),
    )!;
    await act(async () => {
      retryBtn.click();
    });
    await flush();

    expect(container.textContent).toContain("Private search profiles");
    expect(listProviders).not.toHaveBeenCalled();
    expect(getAIConfig).not.toHaveBeenCalled();
  });

  test("same-profile cross-tab auth ping keeps local history; different profile or sign-out purges it", async () => {
    const A = "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa";
    const B = "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb";
    setSearchHistoryEnabled(A, true);
    recordSearchHistory(A, "keep for same profile");
    setActiveProfileHeader(A);
    qc.setQueryData(authSessionQuery.queryKey, {
      authMode: "key",
      authenticated: true,
      profileId: A,
    });

    function Coord() {
      useAuthCoordinator(true);
      useAuthSession();
      return null;
    }
    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <Coord />
        </QueryClientProvider>,
      );
    });

    // Same profile signs in in another tab: keep A's history.
    vi.mocked(getAuthSession).mockResolvedValueOnce({
      authMode: "key",
      authenticated: true,
      profileId: A,
    });
    await act(async () => {
      window.dispatchEvent(new StorageEvent("storage", { key: "ze.auth.ping" }));
    });
    await flush();
    expect(getHistoryState(A).entries.map((e) => e.q)).toEqual(["keep for same profile"]);

    // Different profile signs in in another tab: purge A's history.
    setActiveProfileHeader(A);
    vi.mocked(getAuthSession).mockResolvedValueOnce({
      authMode: "key",
      authenticated: true,
      profileId: B,
    });
    await act(async () => {
      window.dispatchEvent(new StorageEvent("storage", { key: "ze.auth.ping" }));
    });
    await flush();
    expect(getHistoryState(A).enabled).toBe(false);
  });

  test("overlapping dual BroadcastChannel + storage auth notifications still purge outgoing profile", async () => {
    const A = "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa";
    const B = "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb";
    setSearchHistoryEnabled(A, true);
    recordSearchHistory(A, "outgoing secret");
    setActiveProfileHeader(A);
    qc.setQueryData(authSessionQuery.queryKey, {
      authMode: "key",
      authenticated: true,
      profileId: A,
    });

    function Coord() {
      useAuthCoordinator(true);
      useAuthSession();
      return null;
    }
    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <Coord />
        </QueryClientProvider>,
      );
    });

    let resolveLatest:
      | ((s: { authMode: "key"; authenticated: true; profileId: string }) => void)
      | undefined;
    vi.mocked(getAuthSession).mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveLatest = resolve;
        }),
    );

    // Event 1 via BroadcastChannel + Event 2 via storage ping before fetch resolves.
    const ch = new BroadcastChannel("ze-auth");
    await act(async () => {
      ch.postMessage("changed");
      await new Promise((r) => setTimeout(r, 0));
      window.dispatchEvent(new StorageEvent("storage", { key: "ze.auth.ping" }));
    });
    ch.close();
    expect(resolveLatest).toBeDefined();
    await act(async () => {
      resolveLatest!({ authMode: "key", authenticated: true, profileId: B });
    });
    await flush();
    expect(getHistoryState(A).enabled).toBe(false);
  });

  test("RootLayout surfaces a sticky alert when auth purge fails and a later empty-profile purge does not clear it", async () => {
    const A = "prf_aaaaaaaaaaaaaaaaaaaaaaaaaa";
    const B = "prf_bbbbbbbbbbbbbbbbbbbbbbbbbb";
    setSearchHistoryEnabled(A, true);
    recordSearchHistory(A, "unremovable entry");
    sessionStorage.setItem("ze.history.skip_once", "1");
    setActiveProfileHeader(A);
    const removeSpy = vi.spyOn(Storage.prototype, "removeItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    try {
      clearProfileClientState(qc, false);
    } finally {
      removeSpy.mockRestore();
    }
    // Purging a different empty profile must not clear the sticky failure for A,
    // and the purge branch still clears skip_once when storage is writable.
    setActiveProfileHeader(B);
    clearProfileClientState(qc, false);
    expect(sessionStorage.getItem("ze.history.skip_once")).toBeNull();

    qc.setQueryData(authSessionQuery.queryKey, {
      authMode: "key",
      authenticated: true,
      profileId: B,
    });
    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <RootLayout />
        </QueryClientProvider>,
      );
    });
    await flush();
    expect(container.querySelector('[role="alert"]')?.textContent).toContain(
      "Could not remove saved local search history",
    );
    // Survives full-page navigation (e.g. /access?q=... window.location.replace).
    expect(sessionStorage.getItem("ze.history.purge_warn")).toBe("1");
    await act(async () => {
      container.querySelector<HTMLButtonElement>("button")!.click();
    });
    expect(sessionStorage.getItem("ze.history.purge_warn")).toBeNull();
  });
});
