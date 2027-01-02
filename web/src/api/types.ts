/**
 * OpsBay API contract types — mirrors docs/API_CONTRACT.md (v1).
 */

export type Role = 'admin' | 'operator' | 'viewer';

export interface User {
  id: string;
  username: string;
  email: string;
  role: Role | string;
  created_at?: string;
}

export interface Domain {
  id: string;
  name: string;
  document_root: string;
  php_version: string;
  ssl_enabled: boolean;
  status: string;
  created_at: string;
  updated_at: string;
}

export interface AuditEvent {
  id: string;
  actor: string;
  action: string;
  target: string;
  ip: string;
  created_at: string;
}

export interface Metrics {
  cpu_percent: number;
  mem_used_bytes: number;
  mem_total_bytes: number;
  disk_used_bytes: number;
  disk_total_bytes: number;
  net_rx_bytes: number;
  net_tx_bytes: number;
  timestamp: string;
}

export interface HostInfo {
  hostname: string;
  os: string;
  kernel: string;
  uptime_seconds: number;
  load_avg: number[];
}

export interface Process {
  pid: number;
  ppid: number;
  name: string;
  user: string;
  state: string;
  threads: number;
  cpu_percent: number;
  mem_percent: number;
  rss_bytes: number;
  vsz_bytes: number;
  started_at: string;
  cmdline: string;
}

export interface ProcessListResponse {
  items: Process[];
  total: number;
  host: HostInfo;
}

/** Server -> client frames on `/api/v1/ws/metrics`. */
export type MetricsSocketMessage =
  | { type: 'snapshot'; data: { host: HostInfo; metrics: Metrics; history: Metrics[] } }
  | { type: 'metrics'; data: Metrics }
  | { type: 'pong' };

export interface Counts {
  domains: number;
  users: number;
  audit_events: number;
}

export interface Overview {
  host: HostInfo;
  metrics: Metrics;
  counts: Counts;
  recent_audit: AuditEvent[];
}

export interface LoginResponse {
  token: string;
  expires_at: string;
  user: User;
}

export interface MeResponse {
  user: User;
}

export interface OkResponse {
  ok: boolean;
}

export interface ListResponse<T> {
  items: T[];
  total: number;
}

/** `GET /api/v1/audit` also echoes the window it applied. */
export interface AuditListResponse extends ListResponse<AuditEvent> {
  limit: number;
  offset: number;
}

export interface DomainResponse {
  domain: Domain;
}

export interface UserResponse {
  user: User;
}

export interface DomainPayload {
  name: string;
  document_root: string;
  php_version: string;
  ssl_enabled: boolean;
}

export type DomainPatch = Partial<DomainPayload> & { status?: string };

export interface CreateUserPayload {
  username: string;
  email: string;
  password: string;
  role: Role;
}

export interface HealthResponse {
  status: string;
  service: string;
  version: string;
  time: string;
}

/* ------------------------------------------------------------------ */
/* Web server config generator                                         */
/* ------------------------------------------------------------------ */

export type VHostServer = 'nginx' | 'caddy';

export interface VHostIssue {
  severity: 'error' | 'warn';
  line: number;
  message: string;
}

export interface VHostValidation {
  ok: boolean;
  issues: VHostIssue[];
}

export interface VHostPreview {
  domain_id: string;
  domain: string;
  server: VHostServer;
  filename: string;
  config: string;
  warnings: string[];
  validation: VHostValidation;
  generated_at: string;
}

export interface WebserverEntry {
  name: string;
  available: boolean;
  path: string;
  version: string;
  config_dir: string;
}

export interface WebserverStatus {
  reload_enabled: boolean;
  servers: WebserverEntry[];
}

export interface VHostApplyResult {
  server: VHostServer;
  path: string;
  written: boolean;
  tested: boolean;
  reloaded: boolean;
  output: string;
  applied_at: string;
}

export interface VHostApplyResponse {
  filename: string;
  result: VHostApplyResult;
}

/* ------------------------------------------------------------------ */
/* SSL / TLS certificates                                              */
/* ------------------------------------------------------------------ */

export type CertificateStatus = 'valid' | 'expiring' | 'expired' | 'pending';
export type CertificateSource = 'imported' | 'self-signed' | 'acme';

export interface Certificate {
  id: string;
  domain_id: string;
  common_name: string;
  sans: string[];
  issuer: string;
  serial: string;
  key_type: string;
  fingerprint: string;
  not_before: string;
  not_after: string;
  days_left: number;
  status: CertificateStatus;
  source: CertificateSource;
  auto_renew: boolean;
  created_at: string;
  updated_at: string;
}

export interface CertificateSummary {
  total: number;
  valid: number;
  expiring: number;
  expired: number;
  pending: number;
  challenges: number;
  next_expiry: string | null;
}

export interface CertificateResponse {
  certificate: Certificate;
}

export interface CertificateIssueResponse {
  certificate: Certificate;
  cert_pem: string;
}

export interface CertificateChallengeResponse {
  certificate_id: string;
  token: string;
  key_authorization: string;
  path: string;
  expires_at: string;
}

export interface ImportCertificatePayload {
  domain_id?: string;
  common_name: string;
  sans?: string[];
  cert_pem: string;
  key_pem?: string;
  auto_renew?: boolean;
}

export interface SelfSignedPayload {
  domain_id?: string;
  common_name: string;
  sans?: string[];
  days?: number;
}

/* ------------------------------------------------------------------ */
/* Certificate auto-renewal                                            */
/* ------------------------------------------------------------------ */

export type RenewalOutcome = 'success' | 'failed' | 'skipped';
export type RenewalTrigger = 'scheduler' | 'manual' | 'api';

/** One entry of the renewal audit trail (`GET /certificates/renewals`). */
export interface RenewalRecord {
  id: string;
  certificate_id: string;
  common_name: string;
  source: CertificateSource;
  trigger: RenewalTrigger;
  outcome: RenewalOutcome;
  message: string;
  not_before: string;
  not_after: string;
  days_added: number;
  actor: string;
  created_at: string;
}

export interface RenewalListResponse {
  items: RenewalRecord[];
  total: number;
  limit: number;
  offset: number;
}

/** `POST /certificates/renewals/run` — summary of one renewal sweep. */
export interface RenewalRunResponse {
  ran_at: string;
  window_days: number;
  scanned: number;
  renewed: number;
  failed: number;
  skipped: number;
  items: RenewalRecord[];
}

/** `POST /certificates/{id}/auto-renew` body. */
export interface AutoRenewPayload {
  enabled: boolean;
}

/* ------------------------------------------------------------------ */
/* File manager                                                        */
/* ------------------------------------------------------------------ */

/** A single directory entry inside the file-manager root. */
export interface FileEntry {
  name: string;
  /** Path relative to the file-manager root. */
  path: string;
  is_dir: boolean;
  is_symlink: boolean;
  size: number;
  /** Octal permission string, e.g. "0644". */
  mode: string;
  mod_time: string;
  /** Lower-case extension without the dot ("" for directories / no ext). */
  ext: string;
}

export interface FileListResponse {
  path: string;
  root: string;
  /** "" when listing the root. */
  parent: string;
  entries: FileEntry[];
  total: number;
}

export interface FileStatResponse {
  entry: FileEntry;
}

export interface FileContentResponse {
  path: string;
  content: string;
  size: number;
  truncated: boolean;
  binary: boolean;
  mode: string;
  mod_time: string;
}

export interface FileWriteResponse {
  entry: FileEntry;
  created: boolean;
}

export interface FileMkdirResponse {
  entry: FileEntry;
}

export interface FileUploadResponse {
  uploaded: FileEntry[];
  total: number;
}

export type FileCompressFormat = 'tar.gz' | 'zip';

export interface FileCompressResponse {
  entry: FileEntry;
}

export interface FileExtractResponse {
  extracted: number;
  dest: string;
}

export interface FileUsage {
  path: string;
  files: number;
  dirs: number;
  bytes: number;
}

/* ------------------------------------------------------------------ */
/* API keys                                                            */
/* ------------------------------------------------------------------ */

export interface ApiKey {
  id: string;
  name: string;
  /** First characters of the secret — safe to display. */
  prefix: string;
  /** Effective role of the key ('admin' | 'operator' | 'viewer'). */
  role: Role | string;
  user_id: string;
  /** Owner username. */
  username: string;
  created_at: string;
  last_used_at?: string | null;
  expires_at?: string | null;
  revoked_at?: string | null;
  /** True when the key is neither revoked nor expired. */
  active: boolean;
}

export type ApiKeyListResponse = ListResponse<ApiKey>;

export interface ApiKeyCreatePayload {
  name: string;
  role?: string;
  /** 0 or omitted = never expires (max 3650). */
  expires_in_days?: number;
}

/** `POST /api/v1/api-keys` — `secret` is returned exactly once. */
export interface ApiKeyCreateResponse {
  api_key: ApiKey;
  secret: string;
}

/* ------------------------------------------------------------------ */
/* Two-factor authentication (TOTP)                                    */
/* ------------------------------------------------------------------ */

export interface TotpStatus {
  enabled: boolean;
  pending: boolean;
}

export interface TotpSetupResponse {
  secret: string;
  otpauth_url: string;
  recovery_codes: string[];
}

export interface TotpEnableResponse {
  ok: boolean;
  recovery_codes: string[];
}

/* ------------------------------------------------------------------ */
/* Cron & scheduled tasks                                              */
/* ------------------------------------------------------------------ */

export type CronRunStatus = '' | 'success' | 'failed' | 'timeout';
export type CronRunTrigger = 'schedule' | 'manual';

export interface CronJob {
  id: string;
  name: string;
  description: string;
  schedule: string;
  command: string;
  working_dir: string;
  timeout_seconds: number;
  enabled: boolean;
  created_by: string;
  created_at: string;
  updated_at: string;
  last_run_at: string | null;
  last_status: CronRunStatus;
  last_duration_ms: number;
  run_count: number;
  fail_count: number;
  next_run_at: string | null;
}

export interface CronRun {
  id: string;
  job_id: string;
  job_name: string;
  trigger: CronRunTrigger;
  status: Exclude<CronRunStatus, ''>;
  exit_code: number;
  started_at: string;
  finished_at: string;
  duration_ms: number;
  stdout: string;
  stderr: string;
  truncated: boolean;
  actor: string;
}

export interface CronJobListResponse {
  items: CronJob[];
  total: number;
}

export interface CronJobResponse {
  job: CronJob;
}

export interface CronRunListResponse {
  items: CronRun[];
  total: number;
  limit: number;
  offset: number;
}

export interface CronRunResponse {
  run: CronRun;
}

export interface CronValidateResponse {
  valid: boolean;
  normalized: string;
  error: string;
  next_runs: string[];
}

export interface CronSummary {
  total_jobs: number;
  enabled_jobs: number;
  total_runs: number;
  failed_runs: number;
  next_run_at: string | null;
}

export interface CronJobPayload {
  name: string;
  schedule: string;
  command: string;
  description?: string;
  working_dir?: string;
  timeout_seconds?: number;
  enabled?: boolean;
}

/** Shape of the JSON error envelope returned by the API. */
export interface ApiErrorEnvelope {
  error?: {
    code?: string;
    message?: string;
  };
}
