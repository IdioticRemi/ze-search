// @vitest-environment jsdom
import { notifyManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vite-plus/test";
import {
  clearProfileClientState,
  onAuthReset,
  parseAccessFragment,
  parsePastedClaimInput,
  safeReturnPath,
  authSessionQuery,
} from "../lib/auth";
import {
  exchangeAccessKey,
  getAuthSession,
  getManageSession,
  loginManage,
  manageGetAIConfig,
  manageListProviders,
  previewClaim,
  redeemClaim,
  setActiveProfileHeader,
} from "../lib/api";
import { DEFAULT_PREFS, prefsQuery } from "../lib/queries";
import { AccessPage } from "./access";
import { ClaimPage } from "./claim";
import { ManagePage } from "./manage";
import { SettingsPage } from "./settings";

const navMock = vi.hoisted(() => ({ navigate: vi.fn() }));

vi.mock("@tanstack/react-router", () => ({
  useNavigate: () => navMock.navigate,
  useCanGoBack: () => false,
  useRouter: () => ({ history: { back: vi.fn() } }),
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
    getManageSession: vi.fn(),
    loginManage: vi.fn(),
    manageListProviders: vi.fn(() => Promise.resolve({ types: [], instances: [] })),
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
  navMock.navigate.mockReset();
  vi.mocked(getAuthSession).mockReset();
  vi.mocked(exchangeAccessKey).mockReset();
  vi.mocked(previewClaim).mockReset();
  vi.mocked(redeemClaim).mockReset();
  vi.mocked(getManageSession).mockReset();
  vi.mocked(loginManage).mockReset();
  vi.mocked(manageListProviders).mockClear();
  vi.mocked(manageGetAIConfig).mockClear();
  setActiveProfileHeader(null);
  localStorage.clear();
  qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});

afterEach(() => {
  act(() => root.unmount());
  container.remove();
  window.history.replaceState(null, "", "/");
});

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

describe("/access fragment bootstrap", () => {
  test("strips fragment immediately via replaceState and prompts before switching signed-in profile", async () => {
    const key = "K".repeat(43);
    window.history.replaceState(null, "", `/access#k=${key}&q=rust`);
    vi.mocked(exchangeAccessKey).mockResolvedValueOnce({
      status: "confirm_switch",
      currentProfileId: "prf_current1111111111111111111",
      targetProfileId: "prf_target22222222222222222222",
    });

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <AccessPage />
        </QueryClientProvider>,
      );
    });
    await flush();

    // Fragment must be stripped immediately from current history entry.
    expect(window.location.hash).toBe("");
    expect(window.location.pathname).toBe("/access");
    expect(exchangeAccessKey).toHaveBeenCalledWith(key, false);
    expect(container.textContent).toContain("Switch active profile?");
    expect(container.textContent).toContain("prf_current1111111111111111111");
    expect(container.textContent).toContain("prf_target22222222222222222222");
  });
});

describe("/claim one-time redemption", () => {
  test("previews without consuming and reveals key once after deliberate confirmation", async () => {
    const tok = "T".repeat(43);
    const issuedKey = "N".repeat(43);
    window.history.replaceState(null, "", `/claim#t=${tok}`);
    vi.mocked(previewClaim).mockResolvedValueOnce({
      kind: "owner_claim",
      profileId: "prf_owner111111111111111111111",
      expiresAt: "2026-11-23T12:15:00Z",
    });
    vi.mocked(redeemClaim).mockResolvedValueOnce({
      profileId: "prf_owner111111111111111111111",
      accountKey: issuedKey,
    });
    vi.mocked(getAuthSession).mockResolvedValueOnce({
      authMode: "key",
      authenticated: true,
      profileId: "prf_owner111111111111111111111",
    });

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <ClaimPage kind="owner_claim" />
        </QueryClientProvider>,
      );
    });
    await flush();

    expect(window.location.hash).toBe("");
    expect(previewClaim).toHaveBeenCalledWith("owner_claim", tok);
    expect(redeemClaim).not.toHaveBeenCalled();

    const btn = [...container.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("Claim profile"),
    );
    expect(btn).toBeTruthy();
    await act(async () => {
      btn!.click();
    });
    await flush();

    expect(redeemClaim).toHaveBeenCalledWith("owner_claim", tok, false);
    expect(container.textContent).toContain("Save your account key now.");
    expect((container.querySelector("#ze-issued-key") as HTMLInputElement | null)?.value).toBe(
      issuedKey,
    );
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
});
