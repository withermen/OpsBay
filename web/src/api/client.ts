import type {
  ApiErrorEnvelope,
  AuditEvent,
  CertificateChallengeResponse,
  CertificateIssueResponse,
  CertificateResponse,
  CertificateSummary,
  Certificate,
  CreateUserPayload,
  Domain,
  DomainPatch,
  DomainPayload,
  DomainResponse,
  HealthResponse,
  ImportCertificatePayload,
  ListResponse,
  LoginResponse,
  MeResponse,
  Metrics,
  OkResponse,
  Overview,
  ProcessListResponse,
  SelfSignedPayload,
  User,
  UserResponse,
  VHostApplyResponse,
  VHostPreview,
  WebserverStatus,
} from './types';

export const TOKEN_KEY = 'opsbay_token';
export const THEME_KEY = 'opsbay_theme';
export const API_PREFIX = '/api/v1';

/**
 * Base URL for API calls. Empty string means "same origin" — Vite's dev proxy
 * forwards `/api` to http://127.0.0.1:2082, and in production the control panel
 * is served by the same Go binary.
 */
export const API_BASE: string = (import.meta.env.VITE_API_BASE ?? '').replace(/\/+$/, '');

/* ------------------------------------------------------------------ */
/* Token storage                                                       */
/* ------------------------------------------------------------------ */

export function getToken(): string | null {
  try {
    return window.localStorage.getItem(TOKEN_KEY);
  } catch {
    return null;
  }
}

export function setToken(token: string): void {
  try {
    window.localStorage.setItem(TOKEN_KEY, token);
  } catch {
    /* storage unavailable (private mode) — session stays in memory only */
  }
}

export function clearToken(): void {
  try {
    window.localStorage.removeItem(TOKEN_KEY);
  } catch {
    /* ignore */
  }
}

/* ------------------------------------------------------------------ */
/* Errors                                                              */
/* ------------------------------------------------------------------ */

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(message: string, status: number, code = 'error') {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
  }
}

/** Extract `{ error: { code, message } }` out of a response body. */
function extractError(body: unknown, status: number): ApiError {
  const envelope = body as ApiErrorEnvelope | null;
  const message =
    envelope && typeof envelope === 'object' && envelope.error && typeof envelope.error.message === 'string'
      ? envelope.error.message
      : typeof body === 'string' && body.trim().length > 0 && body.length < 300
        ? body.trim()
        : `Request failed with status ${status}`;
  const code =
    envelope && typeof envelope === 'object' && envelope.error && typeof envelope.error.code === 'string'
      ? envelope.error.code
      : 'error';
  return new ApiError(message, status, code);
}

/* ------------------------------------------------------------------ */
/* Core request                                                        */
/* ------------------------------------------------------------------ */

type Query = Record<string, string | number | boolean | undefined | null>;

interface RequestOptions {
  method?: 'GET' | 'POST' | 'PATCH' | 'DELETE';
  body?: unknown;
  query?: Query;
  /** Skip the Authorization header (login endpoint). */
  anonymous?: boolean;
  signal?: AbortSignal;
}

function buildUrl(path: string, query?: Query): string {
  const url = `${API_BASE}${path}`;
  if (!query) return url;
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query)) {
    if (value === undefined || value === null) continue;
    params.set(key, String(value));
  }
  const qs = params.toString();
  return qs ? `${url}?${qs}` : url;
}

/** Called when the API answers 401 so the app can bounce to /login. */
let unauthorizedHandler: (() => void) | null = null;

export function onUnauthorized(handler: (() => void) | null): void {
  unauthorizedHandler = handler;
}

export async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const { method = 'GET', body, query, anonymous = false, signal } = options;

  const headers: Record<string, string> = { Accept: 'application/json' };
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  if (!anonymous) {
    const token = getToken();
    if (token) headers.Authorization = `Bearer ${token}`;
  }

  let response: Response;
  try {
    response = await fetch(buildUrl(path, query), {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      signal,
    });
  } catch (err) {
    if (err instanceof DOMException && err.name === 'AbortError') throw err;
    const detail = err instanceof Error ? err.message : 'network error';
    throw new ApiError(`Cannot reach the OpsBay API (${detail})`, 0, 'network_error');
  }

  if (response.status === 401 && !anonymous) {
    clearToken();
    if (unauthorizedHandler) unauthorizedHandler();
    throw new ApiError('Your session has expired. Please sign in again.', 401, 'unauthorized');
  }

  const contentType = response.headers.get('content-type') ?? '';
  const isJson = contentType.includes('application/json');
  let payload: unknown = null;
  if (response.status !== 204) {
    try {
      payload = isJson ? await response.json() : await response.text();
    } catch {
      payload = null;
    }
  }

  if (!response.ok) throw extractError(payload, response.status);

  return payload as T;
}

/* ------------------------------------------------------------------ */
/* Typed convenience wrappers                                          */
/* ------------------------------------------------------------------ */

export const api = {
  get: <T>(path: string, query?: Query, signal?: AbortSignal) =>
    request<T>(path, { method: 'GET', query, signal }),
  post: <T>(path: string, body?: unknown) => request<T>(path, { method: 'POST', body }),
  patch: <T>(path: string, body?: unknown) => request<T>(path, { method: 'PATCH', body }),
  del: <T>(path: string, body?: unknown) => request<T>(path, { method: 'DELETE', body }),
};

/* ------------------------------------------------------------------ */
/* Endpoint helpers                                                    */
/* ------------------------------------------------------------------ */

export const endpoints = {
  health: () => request<HealthResponse>('/health', { anonymous: true }),

  login: (username: string, password: string) =>
    request<LoginResponse>(`${API_PREFIX}/auth/login`, {
      method: 'POST',
      body: { username, password },
      anonymous: true,
    }),
  logout: () => request<OkResponse>(`${API_PREFIX}/auth/logout`, { method: 'POST' }),
  me: () => request<MeResponse>(`${API_PREFIX}/auth/me`),

  overview: (signal?: AbortSignal) => request<Overview>(`${API_PREFIX}/overview`, { signal }),
  metricsCurrent: () => request<Metrics>(`${API_PREFIX}/metrics/current`),
  metricsHistory: (points = 30, signal?: AbortSignal) =>
    request<ListResponse<Metrics>>(`${API_PREFIX}/metrics/history`, { query: { points }, signal }),

  domains: (signal?: AbortSignal) => request<ListResponse<Domain>>(`${API_PREFIX}/domains`, { signal }),
  domain: (id: string) => request<DomainResponse>(`${API_PREFIX}/domains/${encodeURIComponent(id)}`),
  createDomain: (payload: DomainPayload) =>
    request<DomainResponse>(`${API_PREFIX}/domains`, { method: 'POST', body: payload }),
  patchDomain: (id: string, payload: DomainPatch) =>
    request<DomainResponse>(`${API_PREFIX}/domains/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: payload,
    }),
  deleteDomain: (id: string) =>
    request<OkResponse>(`${API_PREFIX}/domains/${encodeURIComponent(id)}`, { method: 'DELETE' }),

  users: (signal?: AbortSignal) => request<ListResponse<User>>(`${API_PREFIX}/users`, { signal }),
  createUser: (payload: CreateUserPayload) =>
    request<UserResponse>(`${API_PREFIX}/users`, { method: 'POST', body: payload }),

  audit: (limit = 50, signal?: AbortSignal) =>
    request<ListResponse<AuditEvent>>(`${API_PREFIX}/audit`, { query: { limit }, signal }),

  processes: (
    params: { limit?: number; sort?: string; q?: string; state?: string } = {},
    signal?: AbortSignal,
  ) =>
    request<ProcessListResponse>(`${API_PREFIX}/processes`, {
      query: { limit: params.limit, sort: params.sort, q: params.q, state: params.state },
      signal,
    }),

  /**
   * Render (and structurally validate) the nginx/caddy virtual host for a
   * domain. `https` is sent explicitly as '1'/'0' whenever it is defined so the
   * server can tell "not specified" apart from "false".
   */
  vhost: (
    id: string,
    params: {
      server?: 'nginx' | 'caddy';
      https?: boolean;
      proxy?: string;
      aliases?: string;
      body_size?: string;
    } = {},
    signal?: AbortSignal,
  ) =>
    request<VHostPreview>(`${API_PREFIX}/domains/${encodeURIComponent(id)}/vhost`, {
      query: {
        server: params.server,
        https: params.https === undefined ? undefined : params.https ? '1' : '0',
        proxy: params.proxy || undefined,
        aliases: params.aliases || undefined,
        body_size: params.body_size || undefined,
      },
      signal,
    }),

  /** Install + reload the rendered vhost (dry-run unless the host opted in). */
  applyVhost: (
    id: string,
    params: { server?: 'nginx' | 'caddy'; https?: boolean; proxy?: string; aliases?: string; body_size?: string } = {},
  ) =>
    request<VHostApplyResponse>(`${API_PREFIX}/domains/${encodeURIComponent(id)}/vhost/apply`, {
      method: 'POST',
      query: {
        server: params.server,
        https: params.https === undefined ? undefined : params.https ? '1' : '0',
        proxy: params.proxy || undefined,
        aliases: params.aliases || undefined,
        body_size: params.body_size || undefined,
      },
    }),

  webserverStatus: (signal?: AbortSignal) =>
    request<WebserverStatus>(`${API_PREFIX}/webserver/status`, { signal }),

  certificates: (params: { status?: string; domain_id?: string } = {}, signal?: AbortSignal) =>
    request<ListResponse<Certificate>>(`${API_PREFIX}/certificates`, {
      query: { status: params.status, domain_id: params.domain_id },
      signal,
    }),
  certificateSummary: (signal?: AbortSignal) =>
    request<CertificateSummary>(`${API_PREFIX}/certificates/summary`, { signal }),
  certificate: (id: string) =>
    request<CertificateResponse>(`${API_PREFIX}/certificates/${encodeURIComponent(id)}`),
  importCertificate: (payload: ImportCertificatePayload) =>
    request<CertificateResponse>(`${API_PREFIX}/certificates`, { method: 'POST', body: payload }),
  issueSelfSigned: (payload: SelfSignedPayload) =>
    request<CertificateIssueResponse>(`${API_PREFIX}/certificates/self-signed`, {
      method: 'POST',
      body: payload,
    }),
  renewCertificate: (id: string) =>
    request<CertificateIssueResponse>(`${API_PREFIX}/certificates/${encodeURIComponent(id)}/renew`, {
      method: 'POST',
    }),
  createChallenge: (id: string) =>
    request<CertificateChallengeResponse>(`${API_PREFIX}/certificates/${encodeURIComponent(id)}/challenge`, {
      method: 'POST',
    }),
  deleteCertificate: (id: string) =>
    request<OkResponse>(`${API_PREFIX}/certificates/${encodeURIComponent(id)}`, { method: 'DELETE' }),
};

/* ------------------------------------------------------------------ */
/* WebSocket helpers                                                   */
/* ------------------------------------------------------------------ */

/**
 * Absolute `ws(s)://` URL for a streaming endpoint. When `API_BASE` is empty
 * the socket shares the page origin (Vite proxies `/api` in dev, the Go binary
 * serves both in production); otherwise the host is derived from `API_BASE`.
 */
export function websocketUrl(path: string, query?: Query): string {
  const base = API_BASE || window.location.origin;
  const url = new URL(`${API_BASE}${path}`, base);
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
  if (query) {
    for (const [key, value] of Object.entries(query)) {
      if (value === undefined || value === null) continue;
      url.searchParams.set(key, String(value));
    }
  }
  return url.toString();
}

/** Human-friendly message for any thrown value. */
export function errorMessage(err: unknown, fallback = 'Something went wrong'): string {
  if (err instanceof ApiError) return err.message;
  if (err instanceof Error) return err.message || fallback;
  return fallback;
}
