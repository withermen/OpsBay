import type {
  ApiErrorEnvelope,
  ApiKeyCreatePayload,
  ApiKeyCreateResponse,
  ApiKeyListResponse,
  AuditListResponse,
  AutoRenewPayload,
  CertificateChallengeResponse,
  CertificateIssueResponse,
  CertificateResponse,
  CertificateSummary,
  Certificate,
  CreateUserPayload,
  CronJobListResponse,
  CronJobPayload,
  CronJobResponse,
  CronRunListResponse,
  CronRunResponse,
  CronSummary,
  CronValidateResponse,
  Domain,
  DomainPatch,
  DomainPayload,
  DomainResponse,
  FileCompressFormat,
  FileCompressResponse,
  FileContentResponse,
  FileExtractResponse,
  FileListResponse,
  FileMkdirResponse,
  FileStatResponse,
  FileUploadResponse,
  FileUsage,
  FileWriteResponse,
  HealthResponse,
  ImportCertificatePayload,
  ListResponse,
  LoginResponse,
  MeResponse,
  Metrics,
  OkResponse,
  Overview,
  ProcessListResponse,
  RenewalListResponse,
  RenewalRunResponse,
  SelfSignedPayload,
  TotpEnableResponse,
  TotpSetupResponse,
  TotpStatus,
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
  method?: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE';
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

  /**
   * `totp` carries a 6-digit TOTP code or one of the recovery codes. It is
   * omitted from the body when empty so the server can answer `totp_required`.
   * The request is anonymous, so a 401 never clears the session token.
   */
  login: (username: string, password: string, totp?: string) =>
    request<LoginResponse>(`${API_PREFIX}/auth/login`, {
      method: 'POST',
      body: totp && totp.trim() ? { username, password, totp: totp.trim() } : { username, password },
      anonymous: true,
    }),
  logout: () => request<OkResponse>(`${API_PREFIX}/auth/logout`, { method: 'POST' }),
  me: () => request<MeResponse>(`${API_PREFIX}/auth/me`),

  /* ---------------------------------------------------------------- */
  /* Two-factor authentication (TOTP)                                  */
  /* ---------------------------------------------------------------- */

  totpStatus: () => request<TotpStatus>(`${API_PREFIX}/auth/2fa`),
  totpSetup: () => request<TotpSetupResponse>(`${API_PREFIX}/auth/2fa/setup`, { method: 'POST' }),
  totpEnable: (code: string) =>
    request<TotpEnableResponse>(`${API_PREFIX}/auth/2fa/enable`, {
      method: 'POST',
      body: { code },
    }),
  totpDisable: (password: string) =>
    request<OkResponse>(`${API_PREFIX}/auth/2fa/disable`, {
      method: 'POST',
      body: { password },
    }),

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

  audit: (
    params: { limit?: number; offset?: number; actor?: string; action?: string; q?: string } = {},
    signal?: AbortSignal,
  ) =>
    request<AuditListResponse>(`${API_PREFIX}/audit`, {
      query: {
        limit: params.limit,
        offset: params.offset,
        actor: params.actor || undefined,
        action: params.action || undefined,
        q: params.q || undefined,
      },
      signal,
    }),

  /* ---------------------------------------------------------------- */
  /* API keys                                                          */
  /* ---------------------------------------------------------------- */

  apiKeys: (signal?: AbortSignal) => request<ApiKeyListResponse>(`${API_PREFIX}/api-keys`, { signal }),
  createApiKey: (payload: ApiKeyCreatePayload) =>
    request<ApiKeyCreateResponse>(`${API_PREFIX}/api-keys`, { method: 'POST', body: payload }),
  revokeApiKey: (id: string) =>
    request<OkResponse>(`${API_PREFIX}/api-keys/${encodeURIComponent(id)}`, { method: 'DELETE' }),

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

  /** Renewal audit trail, newest first. `certificate_id` narrows it to one cert. */
  renewals: (params: { certificate_id?: string; limit?: number; offset?: number } = {}, signal?: AbortSignal) =>
    request<RenewalListResponse>(`${API_PREFIX}/certificates/renewals`, {
      query: {
        certificate_id: params.certificate_id || undefined,
        limit: params.limit,
        offset: params.offset,
      },
      signal,
    }),
  /** Trigger one renewal sweep. `window_days` is omitted when undefined so the server default applies. */
  runRenewals: (payload: { window_days?: number }) =>
    request<RenewalRunResponse>(`${API_PREFIX}/certificates/renewals/run`, {
      method: 'POST',
      body: payload,
    }),
  setAutoRenew: (id: string, payload: AutoRenewPayload) =>
    request<CertificateResponse>(`${API_PREFIX}/certificates/${encodeURIComponent(id)}/auto-renew`, {
      method: 'POST',
      body: payload,
    }),

  /* ---------------------------------------------------------------- */
  /* Cron & scheduled tasks                                            */
  /* ---------------------------------------------------------------- */

  cronJobs: (signal?: AbortSignal) =>
    request<CronJobListResponse>(`${API_PREFIX}/cron/jobs`, { signal }),
  createCronJob: (payload: CronJobPayload) =>
    request<CronJobResponse>(`${API_PREFIX}/cron/jobs`, { method: 'POST', body: payload }),
  cronJob: (id: string, signal?: AbortSignal) =>
    request<CronJobResponse>(`${API_PREFIX}/cron/jobs/${encodeURIComponent(id)}`, { signal }),
  updateCronJob: (id: string, payload: Partial<CronJobPayload>) =>
    request<CronJobResponse>(`${API_PREFIX}/cron/jobs/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: payload,
    }),
  deleteCronJob: (id: string) =>
    request<OkResponse>(`${API_PREFIX}/cron/jobs/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  runCronJob: (id: string) =>
    request<CronRunResponse>(`${API_PREFIX}/cron/jobs/${encodeURIComponent(id)}/run`, { method: 'POST' }),
  cronRuns: (
    params: { job_id?: string; status?: string; limit?: number; offset?: number } = {},
    signal?: AbortSignal,
  ) =>
    request<CronRunListResponse>(`${API_PREFIX}/cron/runs`, {
      query: {
        job_id: params.job_id || undefined,
        status: params.status || undefined,
        limit: params.limit,
        offset: params.offset,
      },
      signal,
    }),
  cronRun: (id: string, signal?: AbortSignal) =>
    request<CronRunResponse>(`${API_PREFIX}/cron/runs/${encodeURIComponent(id)}`, { signal }),
  validateCron: (schedule: string) =>
    request<CronValidateResponse>(`${API_PREFIX}/cron/validate`, {
      method: 'POST',
      body: { schedule },
    }),
  cronSummary: (signal?: AbortSignal) =>
    request<CronSummary>(`${API_PREFIX}/cron/summary`, { signal }),

  /* ---------------------------------------------------------------- */
  /* File manager                                                      */
  /* ---------------------------------------------------------------- */

  files: (params: { path?: string; hidden?: boolean } = {}, signal?: AbortSignal) =>
    request<FileListResponse>(`${API_PREFIX}/files`, {
      query: { path: params.path ?? '', hidden: params.hidden ? '1' : undefined },
      signal,
    }),
  fileStat: (path: string) =>
    request<FileStatResponse>(`${API_PREFIX}/files/stat`, { query: { path } }),
  fileContent: (path: string) =>
    request<FileContentResponse>(`${API_PREFIX}/files/content`, { query: { path } }),
  writeFile: (path: string, content: string) =>
    request<FileWriteResponse>(`${API_PREFIX}/files/content`, {
      method: 'PUT',
      body: { path, content },
    }),
  fileMkdir: (path: string) =>
    request<FileMkdirResponse>(`${API_PREFIX}/files/mkdir`, { method: 'POST', body: { path } }),
  fileRename: (from: string, to: string) =>
    request<FileStatResponse>(`${API_PREFIX}/files/rename`, { method: 'POST', body: { from, to } }),
  fileChmod: (path: string, mode: string) =>
    request<FileStatResponse>(`${API_PREFIX}/files/chmod`, { method: 'POST', body: { path, mode } }),
  fileDelete: (path: string, recursive = false) =>
    request<OkResponse>(`${API_PREFIX}/files`, {
      method: 'DELETE',
      query: { path, recursive: recursive ? '1' : undefined },
    }),
  fileUpload: (path: string, files: File[]) =>
    uploadFiles(`${API_PREFIX}/files/upload`, { path }, files),
  fileDownload: (path: string) => downloadFile(path),
  fileCompress: (paths: string[], dest: string, format: FileCompressFormat) =>
    request<FileCompressResponse>(`${API_PREFIX}/files/compress`, {
      method: 'POST',
      body: { paths, dest, format },
    }),
  fileExtract: (path: string, dest: string) =>
    request<FileExtractResponse>(`${API_PREFIX}/files/extract`, {
      method: 'POST',
      body: { path, dest },
    }),
  fileUsage: (path: string, signal?: AbortSignal) =>
    request<FileUsage>(`${API_PREFIX}/files/usage`, { query: { path }, signal }),
};

/* ------------------------------------------------------------------ */
/* File manager — binary transports                                    */
/* ------------------------------------------------------------------ */

/**
 * `POST /files/upload` as multipart/form-data. `request()` JSON-encodes bodies,
 * so this uses a dedicated `fetch` that leaves Content-Type unset and lets the
 * browser generate the multipart boundary.
 */
async function uploadFiles(
  path: string,
  query: Query,
  files: File[],
): Promise<FileUploadResponse> {
  const form = new FormData();
  for (const file of files) form.append('file', file, file.name);

  const headers: Record<string, string> = { Accept: 'application/json' };
  const token = getToken();
  if (token) headers.Authorization = `Bearer ${token}`;

  let response: Response;
  try {
    response = await fetch(buildUrl(path, query), { method: 'POST', headers, body: form });
  } catch (err) {
    const detail = err instanceof Error ? err.message : 'network error';
    throw new ApiError(`Cannot reach the OpsBay API (${detail})`, 0, 'network_error');
  }

  if (response.status === 401) {
    clearToken();
    if (unauthorizedHandler) unauthorizedHandler();
    throw new ApiError('Your session has expired. Please sign in again.', 401, 'unauthorized');
  }

  let payload: unknown = null;
  try {
    payload = await response.json();
  } catch {
    payload = null;
  }
  if (!response.ok) throw extractError(payload, response.status);
  return payload as FileUploadResponse;
}

/**
 * `GET /files/download` — fetch the raw bytes with the bearer token, then hand
 * the browser a Blob through a temporary anchor so the download starts without
 * exposing the token in a URL.
 */
async function downloadFile(path: string): Promise<void> {
  const headers: Record<string, string> = {};
  const token = getToken();
  if (token) headers.Authorization = `Bearer ${token}`;

  let response: Response;
  try {
    response = await fetch(buildUrl(`${API_PREFIX}/files/download`, { path }), { headers });
  } catch (err) {
    const detail = err instanceof Error ? err.message : 'network error';
    throw new ApiError(`Cannot reach the OpsBay API (${detail})`, 0, 'network_error');
  }

  if (response.status === 401) {
    clearToken();
    if (unauthorizedHandler) unauthorizedHandler();
    throw new ApiError('Your session has expired. Please sign in again.', 401, 'unauthorized');
  }

  if (!response.ok) {
    let payload: unknown = null;
    try {
      payload = await response.json();
    } catch {
      payload = null;
    }
    throw extractError(payload, response.status);
  }

  const blob = await response.blob();
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement('a');
  anchor.href = url;
  anchor.download = path.split('/').filter(Boolean).pop() ?? 'download';
  anchor.rel = 'noopener';
  anchor.style.display = 'none';
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 10_000);
}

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
