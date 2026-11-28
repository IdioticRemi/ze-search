// @vitest-environment jsdom
import { notifyManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vite-plus/test";
import type { SetupState } from "../gen/api";
import { authSessionQuery } from "../lib/auth";
import { SetupGapState } from "../components/setup-gaps";
import { ApiError } from "../lib/api";
import { SetupPage } from "./setup";

vi.mock("@tanstack/react-router", () => ({
  useNavigate: () => vi.fn(),
  useRouterState: ({ select }: { select: (s: { location: { pathname: string } }) => unknown }) =>
    select({ location: { pathname: "/setup" } }),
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

type Reply = { status: number; body?: unknown };
type Handler = (method: string, body: unknown) => Reply;

const LINK = "L".repeat(43);
let routes: Record<string, Handler>;
let calls: { method: string; path: string; body: unknown }[];
let qc: QueryClient;
let root: Root;
let container: HTMLDivElement;

function state(over: Partial<SetupState> = {}): SetupState {
  return {
    authMode: "none",
    authFromEnv: true,
    keyModeIssues: [],
    step: "providers",
    profileClaimed: false,
    keySaved: false,
    sessionExpiresAt: "2026-11-29T12:00:00Z",
    ...over,
  };
}

const json = (status: number, body?: unknown): Reply => ({ status, body });
const err = (status: number, code: string, error = code): Reply => json(status, { code, error });
const emptyProviders = { types: [], instances: [], encryptionAvailable: true };
const offAI = {
  enabled: false,
  baseUrl: "",
  model: "",
  maxTokens: 0,
  hasApiKey: false,
  encryptionAvailable: true,
  readPages: false,
};

beforeEach(() => {
  notifyManager.setScheduler(queueMicrotask);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("matchMedia", () => ({ matches: false }));
  vi.stubGlobal("scrollTo", () => {});
  calls = [];
  routes = {
    "/setup/api/providers": () => json(200, emptyProviders),
    "/setup/api/ai/config": () => json(200, offAI),
    "/setup/api/tabs": () => json(200, { disabled: [], served: ["web", "images"] }),
  };
  vi.stubGlobal("fetch", async (path: string, init: RequestInit = {}) => {
    const method = init.method ?? "GET";
    const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ method, path, body });
    const h = routes[path];
    const reply = h ? h(method, body) : err(404, "not_found");
    return new Response(reply.body === undefined ? null : JSON.stringify(reply.body), {
      status: reply.status,
      headers: { "Content-Type": "application/json" },
    });
  });
  qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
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

async function flush(times = 3) {
  for (let i = 0; i < times; i++) {
    await act(async () => {
      await new Promise((r) => setTimeout(r, 0));
    });
  }
}

async function render() {
  await act(async () => {
    root.render(
      <QueryClientProvider client={qc}>
        <SetupPage />
      </QueryClientProvider>,
    );
  });
  await flush();
}

const text = () => container.textContent ?? "";
const button = (label: string) =>
  [...container.querySelectorAll("button")].find((b) => b.textContent?.trim() === label);
async function click(el: Element | undefined) {
  if (!el) throw new Error("element not found");
  await act(async () => (el as HTMLElement).click());
  await flush();
}

describe("setup link and session", () => {
  test("opens the link once, strips it from the address bar and shows the auth step", async () => {
    window.history.replaceState(null, "", `/setup#t=${LINK}`);
    routes["/setup/api/session"] = () => json(204);
    routes["/setup/api/state"] = () =>
      json(
        200,
        state({
          authMode: "",
          authFromEnv: false,
          step: "auth",
          keyModeIssues: [{ var: "ZE_SECRET_KEY", problem: "missing" }],
        }),
      );
    await render();

    expect(window.location.hash).toBe("");
    expect(calls[0]).toMatchObject({
      method: "POST",
      path: "/setup/api/session",
      body: { token: LINK },
    });
    expect(text()).toContain("How will people reach ze-search?");
    // Key mode is recommended but blocked until the environment is ready.
    expect(text()).toContain("ZE_SECRET_KEY");
    expect(container.querySelector<HTMLInputElement>('input[aria-label="Command"]')?.value).toBe(
      "openssl rand -base64 32",
    );
    expect(button("Continue")?.disabled).toBe(true);

    routes["/setup/api/auth-mode"] = () => json(204);
    await click(container.querySelector('input[value="none"]') ?? undefined);
    expect(button("Continue")?.disabled).toBe(false);
    await click(button("Continue"));
    expect(calls.find((c) => c.path === "/setup/api/auth-mode")?.body).toEqual({ mode: "none" });
    expect(text()).toContain("Restarting ze-search");
  });

  test.each([
    ["setup_unauthenticated", 401, "ze-search is being set up"],
    ["setup_complete", 404, "ze-search is set up"],
  ])("state error %s explains what to do", async (code, status, heading) => {
    routes["/setup/api/state"] = () => err(status, code);
    await render();
    expect(text()).toContain(heading);
  });

  test("a used link says so, unless this tab already has a session", async () => {
    window.history.replaceState(null, "", `/setup#t=${LINK}`);
    routes["/setup/api/session"] = () => err(401, "setup_link_invalid");
    routes["/setup/api/state"] = () => err(401, "setup_unauthenticated");
    await render();
    expect(text()).toContain("This setup link was already used");
    expect(text()).toContain("ze-search setup link");
  });

  test("reopening a used link in the tab that holds the session continues", async () => {
    window.history.replaceState(null, "", `/setup#t=${LINK}`);
    routes["/setup/api/session"] = () => err(401, "setup_link_invalid");
    routes["/setup/api/state"] = () => json(200, state({ step: "tabs" }));
    await render();
    expect(text()).toContain("Choose search tabs");
  });
});

describe("wizard", () => {
  test("resumes at the step stored on the server", async () => {
    routes["/setup/api/state"] = () => json(200, state({ step: "ai" }));
    await render();
    expect(text()).toContain("AI answers");
    // AI is optional: skipping is the primary action while it's off.
    expect(button("Skip")).toBeTruthy();
    // Unsaved edits are never dropped silently.
    await click(container.querySelector('[role="switch"]') ?? undefined);
    expect(text()).toContain("Your AI changes aren't saved yet.");
    expect(button("Continue without saving")).toBeTruthy();
  });

  test("providers can be skipped, and Continue waits while a provider form is open", async () => {
    routes["/setup/api/state"] = () => json(200, state({ step: "providers" }));
    let saved: unknown;
    routes["/setup/api/progress"] = (_m, body) => {
      saved = body;
      return json(200, state({ step: "tabs" }));
    };
    await render();
    expect(button("Skip for now")?.disabled).toBe(false);

    await click(button("Add provider"));
    expect(button("Skip for now")?.disabled).toBe(true);
    expect(text()).toContain("Add or cancel the provider above to continue.");

    await click(button("Cancel"));
    await click(button("Skip for now"));
    expect(saved).toEqual({ step: "tabs" });
    expect(text()).toContain("Choose search tabs");
  });

  test("key mode: the account key is shown once and Continue needs the saved check", async () => {
    routes["/setup/api/state"] = () =>
      json(200, state({ authMode: "key", step: "profile", ownerProfileId: "prf_x" }));
    routes["/setup/api/profile"] = () =>
      json(200, { profileId: "prf_x", accountKey: "K".repeat(43) });
    let saved: unknown;
    routes["/setup/api/progress"] = (_m, body) => {
      saved = body;
      return json(
        200,
        state({ authMode: "key", step: "providers", keySaved: true, profileClaimed: true }),
      );
    };
    await render();
    await click(button("Create profile"));
    expect(calls.find((c) => c.path === "/setup/api/profile")?.body).toEqual({});
    expect((container.querySelector("#ze-issued-key") as HTMLInputElement).value).toBe(
      "K".repeat(43),
    );
    // The default "Start searching" links would bounce off the setup gate.
    expect(text()).not.toContain("Start searching");
    expect(button("Continue")?.disabled).toBe(true);

    await click(container.querySelector('input[type="checkbox"]') ?? undefined);
    await click(button("Continue"));
    expect(saved).toEqual({ step: "providers", keySaved: true });
  });

  test("key mode after a refresh offers to confirm or replace, never re-issues silently", async () => {
    routes["/setup/api/state"] = () =>
      json(200, state({ authMode: "key", step: "profile", profileClaimed: true }));
    routes["/setup/api/profile"] = () =>
      json(200, { profileId: "prf_x", accountKey: "N".repeat(43) });
    await render();
    expect(calls.some((c) => c.path === "/setup/api/profile")).toBe(false);
    expect(text()).toContain("already shown once");
    await click(button("Replace key"));
    expect(calls.find((c) => c.path === "/setup/api/profile")?.body).toEqual({ replace: true });
  });

  test("done summarises the choices and finishing completes setup", async () => {
    routes["/setup/api/state"] = () => json(200, state({ step: "done" }));
    routes["/setup/api/tabs"] = () =>
      json(200, { disabled: ["images"], served: ["web", "images", "news"] });
    routes["/setup/api/complete"] = () => json(204);
    const assign = vi.fn();
    const { origin, href, search } = window.location;
    vi.stubGlobal("location", { assign, origin, href, search, pathname: "/setup", hash: "" });
    await render();
    expect(text()).toContain("No sign-in (set by ZE_AUTH)");
    expect(text()).toContain("Web, News");
    expect(text()).toContain("None yet. Searches won't work until you add one.");
    expect(text()).toContain("Setup is ready");
    await click(button("Finish setup"));
    expect(calls.some((c) => c.method === "POST" && c.path === "/setup/api/complete")).toBe(true);
    expect(assign).toHaveBeenCalledWith("/");
  });

  test("a session ended elsewhere replaces the wizard with what to do", async () => {
    let ended = false;
    routes["/setup/api/state"] = () =>
      ended ? err(401, "setup_unauthenticated") : json(200, state({ step: "tabs" }));
    routes["/setup/api/progress"] = () => {
      ended = true;
      return err(401, "setup_unauthenticated", "this setup session ended");
    };
    await render();
    await click(button("Continue"));
    await flush();
    expect(text()).toContain("ze-search is being set up");
    expect(text()).not.toContain("Choose search tabs");
  });

  test("a shared settings section hitting an ended session also explains it", async () => {
    let ended = false;
    routes["/setup/api/state"] = () =>
      ended ? err(401, "setup_unauthenticated") : json(200, state({ step: "tabs" }));
    routes["/setup/api/tabs"] = (m) => {
      if (m === "GET") return json(200, { disabled: [], served: ["web", "images"] });
      ended = true;
      return err(401, "setup_unauthenticated");
    };
    await render();
    await click(container.querySelector('[role="switch"]:not([disabled])') ?? undefined);
    await flush();
    expect(text()).toContain("ze-search is being set up");
  });

  test("leaving the providers step with an editor open doesn't block it later", async () => {
    let step: SetupState["step"] = "providers";
    const keyState = () =>
      state({
        authMode: "key",
        step,
        profileClaimed: true,
        keySaved: true,
        ownerProfileId: "prf_x",
      });
    routes["/setup/api/state"] = () => json(200, keyState());
    routes["/setup/api/progress"] = (_m, body) => {
      step = (body as { step: SetupState["step"] }).step;
      return json(200, keyState());
    };
    await render();
    await click(button("Add provider"));
    await click(button("Back"));
    expect(text()).toContain("Your profile");
    await click(button("Continue"));
    expect(button("Skip for now")?.disabled).toBe(false);
  });

  test("a missing public URL mentions the new link it may print", async () => {
    routes["/setup/api/state"] = () =>
      json(
        200,
        state({
          authMode: "",
          authFromEnv: false,
          step: "auth",
          keyModeIssues: [
            { var: "ZE_PUBLIC_URL", problem: "missing" },
            { var: "ZE_SECRET_KEY", problem: "missing" },
          ],
        }),
      );
    await render();
    expect(text()).toContain("If it printed a new setup link, open that one instead.");
    expect(button("Check again")).toBeTruthy();
  });
});

describe("search page setup gaps", () => {
  async function renderGap(authMode: "none" | "key", error: ApiError, type?: "news") {
    qc.setQueryData(authSessionQuery.queryKey, { authMode, authenticated: true });
    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <SetupGapState error={error} q="rust" type={type} />
        </QueryClientProvider>,
      );
    });
  }

  test("no providers links to provider settings in none mode", async () => {
    await renderGap("none", new ApiError(503, "no_providers", "no search provider is configured"));
    expect(text()).toContain("No search providers yet");
    expect(container.querySelector('a[href="/settings#providers"]')).toBeTruthy();
  });

  test("no providers points to Installation management in key mode", async () => {
    await renderGap("key", new ApiError(503, "no_providers", "x"));
    expect(container.querySelector('a[href="/manage"]')).toBeTruthy();
    expect(container.querySelector('a[href^="/settings"]')).toBeNull();
  });

  test("a turned-off tab says so and offers the way back", async () => {
    await renderGap("none", new ApiError(404, "vertical_disabled", "x"), "news");
    expect(text()).toContain("News is turned off");
    expect(container.querySelector('a[href="/settings#tabs"]')).toBeTruthy();
    expect(text()).toContain("Search the web instead");
  });
});

describe("installation tabs", () => {
  test("unserved tabs explain why, and a tab can be turned off and back on", async () => {
    const puts: unknown[] = [];
    let disabled: string[] = [];
    routes["/setup/api/state"] = () => json(200, state({ step: "tabs" }));
    routes["/setup/api/tabs"] = (method, body) => {
      if (method === "PUT") {
        puts.push(body);
        disabled = (body as { disabled: string[] }).disabled;
      }
      return json(200, { disabled, served: ["web", "images"] });
    };
    await render();
    expect(text()).toContain("No provider serves News yet.");
    const sw = (label: string) =>
      container.querySelector(`[role="switch"][aria-label="${label}"]`) as HTMLButtonElement;
    expect(sw("News").disabled).toBe(true);
    expect(sw("Images").getAttribute("aria-checked")).toBe("true");

    await click(sw("Images"));
    expect(sw("Images").getAttribute("aria-checked")).toBe("false");
    await click(sw("Images"));
    expect(puts).toEqual([{ disabled: ["images"] }, { disabled: [] }]);
    expect(sw("Images").getAttribute("aria-checked")).toBe("true");
  });
});
