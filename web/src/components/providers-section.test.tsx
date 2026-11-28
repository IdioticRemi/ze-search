// @vitest-environment jsdom
import { notifyManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vite-plus/test";
import type { ProviderInput, ProviderInstance, ProvidersResponse, ProviderType } from "../gen/api";
import { ProvidersSection, type ProvidersApi } from "./providers-section";

const TYPES: ProviderType[] = [
  {
    type: "brave",
    name: "Brave Search",
    description: "Independent web index via the Brave Search API.",
    verticals: ["web", "images", "news", "videos"],
    pricingNote: "Pay-as-you-go; free credit requires attribution.",
    privacyNote: "Queries are sent to Brave. Results are not cached or sent to AI answers.",
    keyUrl: "https://api-dashboard.search.brave.com/",
  },
  {
    type: "marginalia",
    name: "Marginalia",
    description: "Independent index focused on non-commercial, text-heavy websites.",
    verticals: ["web"],
    pricingNote: "Free public key (1 req / 5 s) or free non-commercial key.",
    privacyNote: "Queries are sent to Marginalia. Free-key results are CC BY-NC-SA 4.0.",
    keyUrl: "https://about.marginalia-search.com/article/api/",
  },
  {
    type: "mojeek",
    name: "Mojeek",
    description: "Independent crawler-based web search.",
    verticals: ["web"],
    pricingNote: "£2 per 1,000 queries (Startup tier).",
    privacyNote: "No user tracking. Mojeek keeps API queries up to 90 days solely to fix faults.",
    keyUrl: "https://www.mojeek.com/services/search/web-search-api/",
  },
  {
    type: "searxng",
    name: "SearXNG",
    description: "Self-hosted metasearch engine.",
    verticals: ["web", "images", "maps", "news", "videos"],
  },
];

const SEARX: ProviderInstance = {
  id: 1,
  type: "searxng",
  name: "SearXNG",
  enabled: true,
  useMode: "always",
  position: 0,
  config: { url: "http://127.0.0.1:18081" },
  hasSecrets: false,
  status: { state: "ok", latencyMs: 42 },
};

const BRAVE_FALLBACK: ProviderInstance = {
  id: 2,
  type: "brave",
  name: "Brave Search",
  enabled: true,
  useMode: "fallback",
  position: 1,
  config: {},
  hasSecrets: true,
  status: { state: "unknown" },
};

const MARGINALIA_PUBLIC: ProviderInstance = {
  id: 3,
  type: "marginalia",
  name: "Indie web",
  enabled: true,
  useMode: "always",
  position: 2,
  config: {},
  hasSecrets: false,
  status: { state: "unknown" },
};

let qc: QueryClient;
let root: Root;
let container: HTMLDivElement;

function makeApi(initial: ProvidersResponse): ProvidersApi & {
  create: ReturnType<typeof vi.fn>;
  update: ReturnType<typeof vi.fn>;
  remove: ReturnType<typeof vi.fn>;
  reorder: ReturnType<typeof vi.fn>;
  test: ReturnType<typeof vi.fn>;
} {
  let state = initial;
  return {
    queryKey: ["manage", "providers"],
    list: vi.fn(async () => state),
    create: vi.fn(async () => state),
    update: vi.fn(async (id: number, input: ProviderInput) => {
      state = {
        ...state,
        instances: state.instances.map((p) =>
          p.id === id
            ? {
                ...p,
                name: input.name,
                enabled: input.enabled,
                useMode: input.useMode ?? p.useMode,
                config: input.config,
                hasSecrets:
                  input.secrets !== undefined
                    ? Object.keys(input.secrets).length > 0
                    : p.hasSecrets,
              }
            : p,
        ),
      };
      return state;
    }),
    remove: vi.fn(async (id: number) => {
      state = { ...state, instances: state.instances.filter((p) => p.id !== id) };
      return state;
    }),
    reorder: vi.fn(async (ids: number[]) => {
      const byId = new Map(state.instances.map((p) => [p.id, p]));
      state = { ...state, instances: ids.map((id) => byId.get(id)!).filter(Boolean) };
      return state;
    }),
    test: vi.fn(async () => ({ ok: true, message: "Connected", latencyMs: 55 })),
  };
}

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  notifyManager.setScheduler(queueMicrotask);
  qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
});

afterEach(async () => {
  await act(async () => root.unmount());
  qc.clear();
  container.remove();
  vi.unstubAllGlobals();
  notifyManager.setScheduler((cb) => setTimeout(cb, 0));
});

async function renderSection(api: ProvidersApi) {
  await act(async () => {
    root.render(
      <QueryClientProvider client={qc}>
        <ProvidersSection api={api} />
      </QueryClientProvider>,
    );
  });
}

async function setInput(el: HTMLInputElement, value: string) {
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
    el.dispatchEvent(new Event("change", { bubbles: true }));
  });
}

test("renders concise rows without redundant type/key noise and surfaces fallback, usage, & secret states", async () => {
  const searxWithUsage: ProviderInstance = {
    ...SEARX,
    usage: {
      today: {
        requests: 14,
        errors: 0,
        rateLimited: 0,
        authErrors: 0,
        fallbackUsed: 0,
        avgLatencyMs: 390,
      },
      days7: {
        requests: 280,
        errors: 1,
        rateLimited: 0,
        authErrors: 0,
        fallbackUsed: 0,
        avgLatencyMs: 405,
      },
      days30: {
        requests: 1204,
        errors: 3,
        rateLimited: 0,
        authErrors: 0,
        fallbackUsed: 0,
        avgLatencyMs: 410,
      },
    },
  };
  const braveRestartedWithUsage: ProviderInstance = {
    ...BRAVE_FALLBACK,
    status: { state: "unknown" },
    usage: {
      today: { requests: 0, errors: 0, rateLimited: 0, authErrors: 0, fallbackUsed: 0 },
      days7: {
        requests: 12,
        errors: 0,
        rateLimited: 0,
        authErrors: 0,
        fallbackUsed: 12,
        avgLatencyMs: 310,
      },
      days30: {
        requests: 12,
        errors: 0,
        rateLimited: 0,
        authErrors: 0,
        fallbackUsed: 12,
        avgLatencyMs: 310,
      },
    },
  };
  const unusedFallback: ProviderInstance = {
    id: 5,
    type: "mojeek",
    name: "Unused Fallback",
    enabled: true,
    useMode: "fallback",
    position: 4,
    config: {},
    hasSecrets: true,
    status: { state: "unknown" },
  };
  const singleErrorInstance: ProviderInstance = {
    ...MARGINALIA_PUBLIC,
    usage: {
      today: { requests: 1, errors: 1, rateLimited: 0, authErrors: 0, fallbackUsed: 0 },
      days7: { requests: 1, errors: 1, rateLimited: 0, authErrors: 0, fallbackUsed: 0 },
      days30: { requests: 1, errors: 1, rateLimited: 0, authErrors: 0, fallbackUsed: 0 },
    },
  };
  const brokenMojeek: ProviderInstance = {
    id: 4,
    type: "mojeek",
    name: "Backup Mojeek",
    enabled: true,
    useMode: "fallback",
    position: 3,
    config: {},
    hasSecrets: true,
    secretError: "cannot decrypt",
    status: { state: "error", message: "API key rejected" },
    usage: {
      today: { requests: 0, errors: 0, rateLimited: 0, authErrors: 0, fallbackUsed: 0 },
      days7: { requests: 0, errors: 0, rateLimited: 0, authErrors: 0, fallbackUsed: 0 },
      days30: { requests: 0, errors: 0, rateLimited: 0, authErrors: 0, fallbackUsed: 0 },
    },
  };
  const api = makeApi({
    types: TYPES,
    instances: [
      searxWithUsage,
      braveRestartedWithUsage,
      singleErrorInstance,
      brokenMojeek,
      unusedFallback,
    ],
    encryptionAvailable: true,
  });
  await renderSection(api);

  const text = container.textContent ?? "";
  expect(text).toContain("http://127.0.0.1:18081");
  expect(text).toContain("Fallback");
  // "Not needed yet" appears ONLY on truly unused fallback, not on restarted fallback with 30d usage.
  const rows = [...container.querySelectorAll("#providers > div > div")];
  expect(rows.find((r) => r.textContent?.includes("Brave Search"))?.textContent).not.toContain(
    "Not needed yet",
  );
  expect(rows.find((r) => r.textContent?.includes("Unused Fallback"))?.textContent).toContain(
    "Not needed yet",
  );
  expect(text).toContain("Shared public key (1 req / 5 s)");
  expect(text).toContain("Key unreadable — enter it again");
  expect(text).not.toContain("API key saved");
  expect(text.match(/SearXNG/g)?.length).toBe(1);
  expect(text).toContain("Marginalia");
  // Compact 1-line usage formatting: full count + errors + avg, 0-error omission, singular error without avg, and hidden at 0.
  expect(text).toMatch(/1[.,\s\u00a0]?204 requests · 3 errors · 410 ms avg \(30 days\)/);
  expect(text).toContain("12 requests · 310 ms avg (30 days)");
  expect(text).toContain("1 request · 1 error (30 days)");
  expect(text).not.toContain("0 requests");
});

test("add provider picker defaults paid APIs to fallback, enforces encryptionAvailable & per-type Advanced bounds", async () => {
  const api = makeApi({
    types: TYPES,
    instances: [SEARX],
    encryptionAvailable: false,
  });
  await renderSection(api);

  expect(container.textContent).not.toContain("ZE_SECRET_KEY");

  await act(async () => {
    [...container.querySelectorAll<HTMLButtonElement>("button")]
      .find((b) => b.textContent?.includes("Add provider"))!
      .click();
  });

  // Brave Search: timeout 1000-7000 (default 6000), maxConcurrent 1-8 (default 2).
  const braveRadio = container.querySelector<HTMLInputElement>(
    'input[type="radio"][value="brave"]',
  )!;
  await act(async () => braveRadio.click());

  expect(container.textContent).toContain("ZE_SECRET_KEY");
  expect(container.textContent).toContain("Pay-as-you-go; free credit requires attribution.");
  expect(container.textContent).toContain("Testing uses one API request.");
  expect(
    container.querySelector<HTMLAnchorElement>('a[href="https://api-dashboard.search.brave.com/"]'),
  ).not.toBeNull();

  const numInputs = [
    ...container.querySelectorAll<HTMLInputElement>('details input[type="number"]'),
  ];
  expect(numInputs[0].max).toBe("7000");
  expect(numInputs[0].placeholder).toBe("6000");
  expect(numInputs[1].max).toBe("8");
  expect(numInputs[1].placeholder).toBe("2");

  // Save & Test connection are both disabled when encryption is unavailable for required-key Brave.
  const submitBtn = container.querySelector<HTMLButtonElement>('button[type="submit"]')!;
  const testBtn = [...container.querySelectorAll<HTMLButtonElement>("button")].find((b) =>
    b.textContent?.includes("Test connection"),
  )!;
  expect(submitBtn.disabled).toBe(true);
  expect(testBtn.disabled).toBe(true);

  // Mojeek: maxConcurrent capped at 5.
  const mojeekRadio = container.querySelector<HTMLInputElement>(
    'input[type="radio"][value="mojeek"]',
  )!;
  await act(async () => mojeekRadio.click());
  const mojeekNums = [
    ...container.querySelectorAll<HTMLInputElement>('details input[type="number"]'),
  ];
  expect(mojeekNums[0].max).toBe("7000");
  expect(mojeekNums[1].max).toBe("5");

  // Marginalia: keyless save allowed even without ZE_SECRET_KEY; concurrency disabled & capped at 1 on public key.
  const marginaliaRadio = container.querySelector<HTMLInputElement>(
    'input[type="radio"][value="marginalia"]',
  )!;
  await act(async () => marginaliaRadio.click());
  expect(submitBtn.disabled).toBe(false);
  expect(testBtn.disabled).toBe(false);
  const margNums = [
    ...container.querySelectorAll<HTMLInputElement>('details input[type="number"]'),
  ];
  expect(margNums[0].max).toBe("7000");
  expect(margNums[1].disabled).toBe(true);
  expect(margNums[1].placeholder).toBe("1");

  await act(async () => {
    container
      .querySelector("form")!
      .dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  });
  expect(api.create).toHaveBeenCalledWith(
    expect.objectContaining({
      type: "marginalia",
      name: "Marginalia",
      useMode: "always",
      enabled: true,
    }),
  );
  expect(api.create.mock.calls[0][0].secrets).toBeUndefined();
});

test("Advanced details stays open while clearing a field, and Marginalia backspace keeps stored key unless Use public key is pressed", async () => {
  const dedicatedMarginalia: ProviderInstance = {
    ...MARGINALIA_PUBLIC,
    hasSecrets: true,
  };
  const api = makeApi({
    types: TYPES,
    instances: [SEARX, dedicatedMarginalia],
    encryptionAvailable: true,
  });
  await renderSection(api);

  await act(async () => {
    container.querySelector<HTMLButtonElement>('button[aria-label="Edit Indie web"]')!.click();
  });

  // Open Advanced, type timeout, then clear it -> <details> must remain open.
  const details = container.querySelector<HTMLDetailsElement>("details")!;
  await act(async () => {
    details.open = true;
    details.dispatchEvent(new Event("toggle"));
  });
  const timeoutInput = details.querySelector<HTMLInputElement>('input[type="number"]')!;
  await setInput(timeoutInput, "5000");
  await setInput(timeoutInput, "");
  expect(details.open).toBe(true);

  // Typing into optional API key then backspacing to empty must NOT schedule deletion.
  const keyInput = container.querySelector<HTMLInputElement>('input[type="password"]')!;
  await setInput(keyInput, "temp");
  await setInput(keyInput, "");
  expect(container.textContent).not.toContain("will be removed when you save");

  // Explicit "Use public key" schedules deletion, and "Keep stored key" undoes it.
  const usePublicBtn = [...container.querySelectorAll<HTMLButtonElement>("button")].find(
    (b) => b.textContent === "Use public key",
  )!;
  await act(async () => usePublicBtn.click());
  expect(container.textContent).toContain("will be removed when you save");
  const keepBtn = [...container.querySelectorAll<HTMLButtonElement>("button")].find(
    (b) => b.textContent === "Keep stored key",
  )!;
  await act(async () => keepBtn.click());
  expect(container.textContent).not.toContain("will be removed when you save");

  // Press "Use public key" again and save -> sends secrets: {}.
  await act(async () => {
    [...container.querySelectorAll<HTMLButtonElement>("button")]
      .find((b) => b.textContent === "Use public key")!
      .click();
  });
  await act(async () => {
    container
      .querySelector("form")!
      .dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  });
  expect(api.update).toHaveBeenLastCalledWith(
    3,
    expect.objectContaining({ type: "marginalia", secrets: {} }),
  );
});

test("secretError requires re-entering required API keys and still lets Marginalia switch to public key without encryption", async () => {
  const brokenBrave: ProviderInstance = {
    ...BRAVE_FALLBACK,
    secretError: "cannot decrypt",
  };
  const brokenMarginalia: ProviderInstance = {
    ...MARGINALIA_PUBLIC,
    hasSecrets: true,
    secretError: "cannot decrypt",
  };
  const api = makeApi({
    types: TYPES,
    instances: [SEARX, brokenBrave, brokenMarginalia],
    encryptionAvailable: false,
  });
  await renderSection(api);

  await act(async () => {
    container.querySelector<HTMLButtonElement>('button[aria-label="Edit Brave Search"]')!.click();
  });
  const keyInput = container.querySelector<HTMLInputElement>('input[type="password"]')!;
  expect(keyInput.required).toBe(true);
  expect(keyInput.placeholder).toBe("Enter API key");

  // Marginalia with secretError and encryptionAvailable=false can still click "Use public key" and save secrets: {}.
  await act(async () => {
    container.querySelector<HTMLButtonElement>('button[aria-label="Edit Indie web"]')!.click();
  });
  const usePublicBtn = [...container.querySelectorAll<HTMLButtonElement>("button")].find(
    (b) => b.textContent === "Use public key",
  )!;
  expect(usePublicBtn).toBeDefined();
  await act(async () => usePublicBtn.click());
  await act(async () => {
    container
      .querySelector("form")!
      .dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  });
  expect(api.update).toHaveBeenLastCalledWith(
    3,
    expect.objectContaining({ type: "marginalia", secrets: {} }),
  );
});

test("disabling last always web provider focuses Cancel, restores focus on Escape & confirm, and warns when switching to fallback in editor", async () => {
  const api = makeApi({
    types: TYPES,
    instances: [SEARX, BRAVE_FALLBACK],
    encryptionAvailable: true,
  });
  await renderSection(api);

  const searxSwitch = container.querySelector<HTMLButtonElement>(
    '[role="switch"][aria-label="Enable SearXNG"]',
  )!;
  await act(async () => searxSwitch.click());

  expect(searxSwitch.getAttribute("aria-checked")).toBe("true");
  expect(api.update).not.toHaveBeenCalled();

  const alert = container.querySelector('[role="alert"]')!;
  expect(alert.textContent).toContain("every web search will go to Brave Search");
  const cancelBtn = [...alert.querySelectorAll<HTMLButtonElement>("button")].find(
    (b) => b.textContent === "Cancel",
  )!;
  expect(document.activeElement).toBe(cancelBtn);

  // Escape cancels and returns focus to the switch.
  await act(async () => {
    alert.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
  });
  expect(container.querySelector('[role="alert"]')).toBeNull();
  expect(document.activeElement).toBe(searxSwitch);

  // Switching SearXNG to Fallback only inside the editor names both SearXNG and Brave Search.
  await act(async () => {
    container.querySelector<HTMLButtonElement>('button[aria-label="Edit SearXNG"]')!.click();
  });
  const fallbackSwitch = container.querySelector<HTMLButtonElement>(
    '[role="switch"][aria-label="Fallback only"]',
  )!;
  await act(async () => fallbackSwitch.click());
  expect(container.textContent).toContain("every web search will go to SearXNG and Brave Search");

  // Confirm disable -> calls update preserving useMode and returns focus to switch.
  await act(async () => searxSwitch.click());
  await act(async () => {
    [...container.querySelectorAll<HTMLButtonElement>('[role="alert"] button')]
      .find((b) => b.textContent === "Disable anyway")!
      .click();
  });
  expect(api.update).toHaveBeenCalledWith(
    1,
    expect.objectContaining({ enabled: false, useMode: "always" }),
  );
  expect(document.activeElement).toBe(searxSwitch);

  // Saving the still-open editor must NOT silently re-enable the disabled row.
  await act(async () => {
    container
      .querySelector("form")!
      .dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  });
  expect(api.update).toHaveBeenLastCalledWith(
    1,
    expect.objectContaining({ enabled: false, useMode: "fallback" }),
  );
});

test("deleting last enabled web provider focuses Cancel, restores Delete focus on Cancel, and shows Deleted status after confirm", async () => {
  const api = makeApi({
    types: TYPES,
    instances: [SEARX],
    encryptionAvailable: true,
  });
  await renderSection(api);

  await act(async () => {
    container.querySelector<HTMLButtonElement>('button[aria-label="Edit SearXNG"]')!.click();
  });
  const deleteTrigger = [...container.querySelectorAll<HTMLButtonElement>("button")].find(
    (b) => b.textContent === "Delete",
  )!;
  await act(async () => deleteTrigger.click());

  const alert = container.querySelector('[role="alert"]')!;
  expect(alert.textContent).toContain("leaves no enabled web provider");
  const cancelBtn = [...alert.querySelectorAll<HTMLButtonElement>("button")].find(
    (b) => b.textContent === "Cancel",
  )!;
  expect(document.activeElement).toBe(cancelBtn);

  // Canceling returns focus to the kept-mounted Delete trigger.
  await act(async () => cancelBtn.click());
  expect(document.activeElement).toBe(deleteTrigger);

  // Confirming delete calls remove, shows "Deleted" (not "Saved"), and moves focus to Add provider.
  await act(async () => deleteTrigger.click());
  await act(async () => {
    [...container.querySelectorAll<HTMLButtonElement>('[role="alert"] button')]
      .find((b) => b.textContent === "Delete SearXNG")!
      .click();
  });
  expect(api.remove).toHaveBeenCalledWith(1);
  expect(container.textContent).toContain("Deleted");
  expect(container.textContent).not.toContain("Saved");
  expect(document.activeElement?.textContent).toContain("Add provider");
});

test("reordering providers swaps order and calls reorder API", async () => {
  const api = makeApi({
    types: TYPES,
    instances: [SEARX, BRAVE_FALLBACK],
    encryptionAvailable: true,
  });
  await renderSection(api);

  await act(async () => {
    container
      .querySelector<HTMLButtonElement>('button[aria-label="Move Brave Search up"]')!
      .click();
  });
  expect(api.reorder.mock.calls[0][0]).toEqual([2, 1]);
});

test("Brave tab choice: new instances preselect every tab, existing ones stay web-only until changed", async () => {
  const newsOnlyBrave: ProviderInstance = {
    ...BRAVE_FALLBACK,
    id: 4,
    name: "Brave news",
    useMode: "always",
    config: { verticals: ["news"] },
  };
  const api = makeApi({
    types: TYPES,
    instances: [SEARX, BRAVE_FALLBACK, newsOnlyBrave],
    encryptionAvailable: true,
  });
  await renderSection(api);

  // Rows show which tabs each Brave instance serves; a legacy row has no choice saved.
  const rows = [...container.querySelectorAll<HTMLElement>("div.py-3")];
  expect(rows.find((r) => r.textContent?.includes("Brave Search"))?.textContent).toContain(
    "Web only",
  );
  expect(rows.find((r) => r.textContent?.includes("Brave news"))?.textContent).toContain(
    "Brave Search · News",
  );

  // A news-only Brave is not a web provider, so disabling SearXNG leaves no web provider.
  await act(async () => {
    container.querySelector<HTMLButtonElement>('button[aria-label="Enable SearXNG"]')!.click();
  });
  expect(container.querySelector('[role="alert"]')?.textContent).toContain(
    "only fallback providers enabled",
  );
  await act(async () => {
    [...container.querySelectorAll<HTMLButtonElement>("button")]
      .find((b) => b.textContent === "Cancel")!
      .click();
  });

  // Editing the legacy instance: only Web is checked and it can't be unchecked.
  await act(async () => {
    container.querySelector<HTMLButtonElement>('button[aria-label="Edit Brave Search"]')!.click();
  });
  const tabBox = (label: string) =>
    [...container.querySelectorAll<HTMLLabelElement>("fieldset label")]
      .find((l) => l.textContent === label)!
      .querySelector<HTMLInputElement>('input[type="checkbox"]')!;
  expect(tabBox("Web").checked).toBe(true);
  expect(tabBox("Web").disabled).toBe(true);
  expect(tabBox("News").checked).toBe(false);
  expect(container.textContent).toContain("billed separately");

  await act(async () => tabBox("News").click());
  expect(tabBox("Web").disabled).toBe(false);
  await act(async () => {
    container
      .querySelector("form")!
      .dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  });
  expect(api.update).toHaveBeenCalledWith(
    2,
    expect.objectContaining({ config: { verticals: ["web", "news"] } }),
  );
  expect(container.textContent).toContain("Web, News");

  // A new Brave instance preselects all four tabs.
  await act(async () => {
    [...container.querySelectorAll<HTMLButtonElement>("button")]
      .find((b) => b.textContent?.includes("Add provider"))!
      .click();
  });
  await act(async () =>
    container.querySelector<HTMLInputElement>('input[type="radio"][value="brave"]')!.click(),
  );
  for (const label of ["Web", "Images", "News", "Videos"]) {
    expect(tabBox(label).checked).toBe(true);
  }
  await setInput(container.querySelector<HTMLInputElement>('input[type="password"]')!, "k");
  await act(async () => {
    container
      .querySelector("form")!
      .dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  });
  expect(api.create).toHaveBeenCalledWith(
    expect.objectContaining({
      type: "brave",
      config: { verticals: ["web", "images", "news", "videos"] },
    }),
  );
});

test("unchecking Web on the last always-on web provider warns, and a non-web fallback is never named for web", async () => {
  const braveAlways: ProviderInstance = {
    ...BRAVE_FALLBACK,
    useMode: "always",
    config: { verticals: ["web", "news"] },
  };
  const api = makeApi({
    types: TYPES,
    instances: [{ ...SEARX, enabled: false }, braveAlways],
    encryptionAvailable: true,
  });
  await renderSection(api);
  await act(async () => {
    container.querySelector<HTMLButtonElement>('button[aria-label="Edit Brave Search"]')!.click();
  });
  const webBox = [...container.querySelectorAll<HTMLLabelElement>("fieldset label")]
    .find((l) => l.textContent === "Web")!
    .querySelector<HTMLInputElement>("input")!;
  expect(container.textContent).not.toContain("No web provider will remain");
  await act(async () => webBox.click());
  expect(container.textContent).toContain(
    "No web provider will remain, so searches won't return web results.",
  );

  // As a news-only fallback it no longer handles web, so it is not named for web searches.
  await act(async () => {
    container.querySelector<HTMLButtonElement>('[aria-label="Fallback only"]')!.click();
  });
  expect(container.textContent).not.toContain("every web search will go to Brave Search");
  // Switching to fallback in the same edit still leaves no web provider.
  expect(container.textContent).toContain("No web provider will remain");
});
