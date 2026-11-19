import type { VerticalId } from "./verticals";
import type {
  VerticalsResponse,
  AIConfig,
  AIConfigInput,
  AIFollowUpRequest,
  AIModelsRequest,
  AIModelsResponse,
  Bang,
  BangInput,
  Lens,
  LensInput,
  ProviderInput,
  ProvidersResponse,
  ProviderTestResult,
  DomainRule,
  DomainRuleInput,
  DomainTags,
  ErrorResponse,
  PaywallChecksResponse,
  Prefs,
  Rates,
  SearchResponse,
  TagList,
} from "../gen/api";

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  constructor(status: number, code: string, message: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

const networkError = () =>
  new ApiError(0, "network", "Can't reach ze-search. Check your connection and try again.");

async function parse<T>(res: Response): Promise<T> {
  if (res.ok) return (res.status === 204 ? undefined : await res.json()) as T;
  let body: Partial<ErrorResponse> = {};
  try {
    body = (await res.json()) as ErrorResponse;
  } catch {
    // non-JSON error body (e.g. reverse proxy page)
  }
  throw new ApiError(res.status, body.code ?? `http_${res.status}`, body.error ?? res.statusText);
}

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers: Record<string, string> = { Accept: "application/json" };
  if (init.body) headers["Content-Type"] = "application/json";
  let res: Response;
  try {
    res = await fetch(path, { ...init, headers, credentials: "same-origin" });
  } catch (err) {
    if (err instanceof DOMException && err.name === "AbortError") throw err;
    throw networkError();
  }
  return parse<T>(res);
}

// ---- search ----

export type SearchParams = {
  q: string;
  page?: string;
  time?: string;
  type?: VerticalId;
  lens?: string;
};

declare global {
  interface Window {
    /** Set by the inline boot script in index.html on direct /search loads. */
    __zeBoot?: { search: string; res: Promise<Response> };
  }
}

/** Consumes the request the boot script started, if it matches exactly. */
function takeBootRequest(p: SearchParams): Promise<Response> | undefined {
  const boot = window.__zeBoot;
  if (!boot) return undefined;
  window.__zeBoot = undefined;
  const b = new URLSearchParams(boot.search);
  const same =
    b.get("q") === p.q &&
    (b.get("page") ?? "") === (p.page ?? "") &&
    (b.get("time") ?? "") === (p.time ?? "") &&
    (b.get("type") ?? "") === (p.type ?? "") &&
    (b.get("lens") ?? "") === (p.lens ?? "");
  return same ? boot.res : undefined;
}

export function searchQueryString(p: SearchParams): string {
  const qs = new URLSearchParams({ q: p.q });
  if (p.page) qs.set("page", p.page);
  if (p.time) qs.set("time", p.time);
  if (p.type) qs.set("type", p.type);
  if (p.lens) qs.set("lens", p.lens);
  return qs.toString();
}

export async function fetchSearch(p: SearchParams, signal?: AbortSignal): Promise<SearchResponse> {
  const boot = takeBootRequest(p);
  if (boot) {
    let res: Response;
    try {
      res = await boot;
    } catch {
      throw networkError();
    }
    return parse<SearchResponse>(res);
  }
  return request<SearchResponse>(`/api/search?${searchQueryString(p)}`, { signal });
}

export const checkPaywalls = (handles: string[], signal?: AbortSignal) =>
  request<PaywallChecksResponse>("/api/paywall-checks", {
    method: "POST",
    body: JSON.stringify({ handles }),
    signal,
  });

export async function fetchSuggestions(q: string, signal?: AbortSignal): Promise<string[]> {
  const res = await request<[string, string[]]>(`/suggest?q=${encodeURIComponent(q)}`, { signal });
  return Array.isArray(res?.[1]) ? res[1] : [];
}

// ---- settings ----

export const listLenses = () => request<Lens[]>("/api/lenses");
export const createLens = (lens: LensInput) =>
  request<Lens>("/api/lenses", { method: "POST", body: JSON.stringify(lens) });
export const updateLens = (id: number, lens: LensInput) =>
  request<Lens>(`/api/lenses/${id}`, { method: "PUT", body: JSON.stringify(lens) });
export const deleteLens = (id: number) => request<void>(`/api/lenses/${id}`, { method: "DELETE" });

export type PrefsUpdate = Omit<Prefs, "articlePaywallCheck"> & {
  articlePaywallCheck?: Prefs["articlePaywallCheck"];
};

export const getPrefs = () => request<Prefs>("/api/prefs");
export const putPrefs = (p: PrefsUpdate) =>
  request<Prefs>("/api/prefs", {
    method: "PUT",
    body: JSON.stringify({ ...p, homeArea: p.homeArea ?? null }),
  });

/** ECB reference rates, downloaded by the server; 404 rates_disabled when turned off. */
export const getRates = (signal?: AbortSignal) => request<Rates>("/api/rates", { signal });

export const listDomainRules = () => request<DomainRule[]>("/api/domain-rules");
export const createDomainRule = (r: DomainRuleInput) =>
  request<DomainRule>("/api/domain-rules", { method: "POST", body: JSON.stringify(r) });
export const deleteDomainRule = (id: number) =>
  request<void>(`/api/domain-rules/${id}`, { method: "DELETE" });

export const listDomainTags = () => request<DomainTags[]>("/api/domain-tags");
export const putDomainTags = (tags: DomainTags) =>
  request<DomainTags>("/api/domain-tags", { method: "PUT", body: JSON.stringify(tags) });

/** Bundled reputation lists; the data itself stays on the server. */
export const listTagLists = () => request<TagList[]>("/api/tag-lists");

export const searchBangs = (q: string, limit = 8, signal?: AbortSignal) =>
  request<Bang[]>(`/api/bangs?q=${encodeURIComponent(q)}&limit=${limit}`, { signal });
export const listCustomBangs = () => request<Bang[]>("/api/bangs/custom");
export const putCustomBang = (b: BangInput) =>
  request<Bang[]>("/api/bangs/custom", { method: "PUT", body: JSON.stringify(b) });
export const deleteCustomBang = (trigger: string) =>
  request<void>(`/api/bangs/custom/${encodeURIComponent(trigger)}`, { method: "DELETE" });

// ---- providers ----

export const listProviders = () => request<ProvidersResponse>("/api/providers");
export const createProvider = (p: ProviderInput) =>
  request<ProvidersResponse>("/api/providers", { method: "POST", body: JSON.stringify(p) });
export const updateProvider = (id: number, p: ProviderInput) =>
  request<ProvidersResponse>(`/api/providers/${id}`, { method: "PUT", body: JSON.stringify(p) });
export const deleteProvider = (id: number) =>
  request<ProvidersResponse>(`/api/providers/${id}`, { method: "DELETE" });
export const reorderProviders = (ids: number[]) =>
  request<ProvidersResponse>("/api/providers/order", {
    method: "PUT",
    body: JSON.stringify({ ids }),
  });
export const testProvider = (p: ProviderInput & { id?: number }) =>
  request<ProviderTestResult>("/api/providers/test", { method: "POST", body: JSON.stringify(p) });

/** Resolves an exact bang trigger (or alias); null when unknown. */
export async function lookupBang(trigger: string, signal?: AbortSignal): Promise<Bang | null> {
  try {
    return await request<Bang>(`/api/bangs/lookup?t=${encodeURIComponent(trigger)}`, { signal });
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) return null;
    throw err;
  }
}

// ---- AI ----

export const getAIConfig = () => request<AIConfig>("/api/ai/config");
export const putAIConfig = (c: AIConfigInput) =>
  request<AIConfig>("/api/ai/config", { method: "PUT", body: JSON.stringify(c) });
export const discoverAIModels = (r: AIModelsRequest) =>
  request<AIModelsResponse>("/api/ai/models", { method: "POST", body: JSON.stringify(r) });

/** URL of the server-sent event stream for an AI answer (see api.AIAnswerMeta). */
export const aiAnswerURL = (p: SearchParams) => `/api/ai/answer?${searchQueryString(p)}`;

// ---- server-sent events over fetch (EventSource can only GET) ----

export type SSEEvent = { event: string; data: string };

/**
 * Incremental SSE parser. Chunks may split a line, or a multi-byte
 * character, anywhere; the streaming TextDecoder and line buffer absorb that.
 * end() flushes a final event even without its trailing blank line.
 */
export function sseParser(onEvent: (e: SSEEvent) => void) {
  const decoder = new TextDecoder();
  let buf = "";
  let event = "";
  let data: string[] = [];
  const line = (l: string) => {
    if (l === "") {
      if (data.length) onEvent({ event: event || "message", data: data.join("\n") });
      event = "";
      data = [];
      return;
    }
    if (l.startsWith(":")) return; // comment / keep-alive
    const i = l.indexOf(":");
    const field = i < 0 ? l : l.slice(0, i);
    let value = i < 0 ? "" : l.slice(i + 1);
    if (value.startsWith(" ")) value = value.slice(1);
    if (field === "event") event = value;
    else if (field === "data") data.push(value);
  };
  const lines = () => {
    for (let i = buf.indexOf("\n"); i >= 0; i = buf.indexOf("\n")) {
      line(buf.slice(0, i).replace(/\r$/, ""));
      buf = buf.slice(i + 1);
    }
  };
  return {
    push(chunk: Uint8Array) {
      buf += decoder.decode(chunk, { stream: true });
      lines();
    },
    end() {
      buf += decoder.decode();
      lines();
      if (buf) line(buf.replace(/\r$/, ""));
      buf = "";
      line("");
    },
  };
}

/**
 * Streams an AI follow-up (same events as aiAnswerURL). Never retries.
 * Aborting `signal` cancels the request, and the server cancels the model
 * call with it. Rejects with ApiError for JSON errors (400, 409…).
 */
export async function streamAIFollowUp(
  body: AIFollowUpRequest,
  signal: AbortSignal,
  onEvent: (e: SSEEvent) => void,
): Promise<void> {
  let res: Response;
  try {
    res = await fetch("/api/ai/followup", {
      method: "POST",
      body: JSON.stringify(body),
      headers: { Accept: "text/event-stream", "Content-Type": "application/json" },
      credentials: "same-origin",
      signal,
    });
  } catch (err) {
    if (err instanceof DOMException && err.name === "AbortError") throw err;
    throw networkError();
  }
  if (!res.ok) await parse<never>(res);
  if (!res.body) throw networkError();
  const reader = res.body.getReader();
  const parser = sseParser(onEvent);
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      parser.push(value);
    }
  } catch (err) {
    if (signal.aborted) throw err;
    throw networkError();
  }
  parser.end();
}

export const getVerticals = () => request<VerticalsResponse>("/api/verticals");
