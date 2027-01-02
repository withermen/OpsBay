import { useCallback, useEffect, useMemo, useState } from 'react';
import { endpoints, errorMessage } from '../api/client';
import type {
  Certificate,
  CertificateChallengeResponse,
  CertificateStatus,
  CertificateSummary,
  Domain,
  RenewalOutcome,
  RenewalRecord,
  RenewalTrigger,
} from '../api/types';
import { Badge, type BadgeTone } from '../components/Badge';
import { Button, IconButton } from '../components/Button';
import { EmptyState } from '../components/EmptyState';
import { Field, Select, Switch, TextInput } from '../components/Field';
import { Icon } from '../components/Icon';
import { Modal } from '../components/Modal';
import { Table, TBody, TableMessageRow, Td, Th, THead } from '../components/Table';
import { useToast } from '../components/Toast';
import { useI18n } from '../lib/i18n';
import { formatDate, formatDateTime } from '../lib/format';
import { useAuth } from '../state/auth';

type Filter = 'all' | CertificateStatus;

const FILTERS: Filter[] = ['all', 'valid', 'expiring', 'expired', 'pending'];

/** Static label keys — `t()` is typed to the dictionary key union. */
const FILTER_LABEL: Record<Filter, 'cert.filterAll' | 'cert.valid' | 'cert.expiring' | 'cert.expired' | 'cert.pending'> = {
  all: 'cert.filterAll',
  valid: 'cert.valid',
  expiring: 'cert.expiring',
  expired: 'cert.expired',
  pending: 'cert.pending',
};

/** Static label keys for renewal outcomes (t() is typed to the key union). */
const OUTCOME_LABEL: Record<RenewalOutcome, 'cert.renewals.outcome.success' | 'cert.renewals.outcome.failed' | 'cert.renewals.outcome.skipped'> = {
  success: 'cert.renewals.outcome.success',
  failed: 'cert.renewals.outcome.failed',
  skipped: 'cert.renewals.outcome.skipped',
};

const TRIGGER_LABEL: Record<RenewalTrigger, 'cert.renewals.trigger.scheduler' | 'cert.renewals.trigger.manual' | 'cert.renewals.trigger.api'> = {
  scheduler: 'cert.renewals.trigger.scheduler',
  manual: 'cert.renewals.trigger.manual',
  api: 'cert.renewals.trigger.api',
};

function outcomeToneOf(outcome: RenewalOutcome): BadgeTone {
  switch (outcome) {
    case 'success':
      return 'success';
    case 'failed':
      return 'danger';
    default:
      return 'neutral';
  }
}

function statusToneOf(status: CertificateStatus): BadgeTone {
  switch (status) {
    case 'valid':
      return 'success';
    case 'expiring':
      return 'warning';
    case 'expired':
      return 'danger';
    default:
      return 'neutral';
  }
}

const EMPTY_SUMMARY: CertificateSummary = {
  total: 0,
  valid: 0,
  expiring: 0,
  expired: 0,
  pending: 0,
  challenges: 0,
  next_expiry: null,
};

/** Splits a comma/whitespace separated SAN list into trimmed entries. */
function parseSans(raw: string): string[] {
  return raw
    .split(/[,\s]+/)
    .map((s) => s.trim().toLowerCase())
    .filter(Boolean);
}

export function CertificatesPage() {
  const toast = useToast();
  const { t } = useI18n();
  const { user } = useAuth();
  const canMutate = user?.role === 'admin' || user?.role === 'operator';

  const [certs, setCerts] = useState<Certificate[]>([]);
  const [summary, setSummary] = useState<CertificateSummary>(EMPTY_SUMMARY);
  const [domains, setDomains] = useState<Domain[]>([]);
  const [filter, setFilter] = useState<Filter>('all');
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const [busyId, setBusyId] = useState<string | null>(null);

  const [importOpen, setImportOpen] = useState(false);
  const [selfSignedOpen, setSelfSignedOpen] = useState(false);
  const [pendingDelete, setPendingDelete] = useState<Certificate | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [challenge, setChallenge] = useState<CertificateChallengeResponse | null>(null);

  // Renewal history + sweep state
  const RENEWAL_PAGE = 10;
  const [renewals, setRenewals] = useState<RenewalRecord[]>([]);
  const [renewalTotal, setRenewalTotal] = useState(0);
  const [renewalOffset, setRenewalOffset] = useState(0);
  const [renewalLoading, setRenewalLoading] = useState(true);
  const [renewalError, setRenewalError] = useState<string | null>(null);
  const [sweeping, setSweeping] = useState(false);

  const load = useCallback(
    async (signal?: AbortSignal) => {
      try {
        const [list, sum] = await Promise.all([
          endpoints.certificates(filter === 'all' ? {} : { status: filter }, signal),
          endpoints.certificateSummary(signal),
        ]);
        setCerts(list.items ?? []);
        setSummary(sum);
        setError(null);
      } catch (err) {
        if (err instanceof DOMException && err.name === 'AbortError') return;
        setError(errorMessage(err, t('cert.loadFailed')));
      } finally {
        setLoading(false);
      }
    },
    [filter, t],
  );

  const loadRenewals = useCallback(
    async (offset: number, signal?: AbortSignal) => {
      try {
        const res = await endpoints.renewals({ limit: RENEWAL_PAGE, offset }, signal);
        setRenewals(res.items ?? []);
        setRenewalTotal(res.total ?? 0);
        setRenewalError(null);
      } catch (err) {
        if (err instanceof DOMException && err.name === 'AbortError') return;
        setRenewalError(errorMessage(err, t('cert.renewals.loadFailed')));
      } finally {
        setRenewalLoading(false);
      }
    },
    [t],
  );

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  useEffect(() => {
    const controller = new AbortController();
    void loadRenewals(renewalOffset, controller.signal);
    return () => controller.abort();
  }, [loadRenewals, renewalOffset]);

  useEffect(() => {
    const controller = new AbortController();
    endpoints
      .domains(controller.signal)
      .then((res) => setDomains(res.items ?? []))
      .catch(() => undefined);
    return () => controller.abort();
  }, []);

  const domainOptions = useMemo(
    () => [
      { value: '', label: t('cert.domainNone') },
      ...domains.map((d) => ({ value: d.id, label: d.name })),
    ],
    [domains, t],
  );

  const domainName = useCallback(
    (id: string) => domains.find((d) => d.id === id)?.name ?? '',
    [domains],
  );

  const onRenew = async (cert: Certificate) => {
    setBusyId(cert.id);
    try {
      await endpoints.renewCertificate(cert.id);
      toast.success(t('cert.renewed'), cert.common_name);
      await load();
    } catch (err) {
      toast.error(t('cert.renewFailed'), errorMessage(err));
    } finally {
      setBusyId(null);
    }
  };

  const onChallenge = async (cert: Certificate) => {
    setBusyId(cert.id);
    try {
      const res = await endpoints.createChallenge(cert.id);
      setChallenge(res);
      await load();
    } catch (err) {
      toast.error(t('cert.challengeFailed'), errorMessage(err));
    } finally {
      setBusyId(null);
    }
  };

  const onAutoRenew = async (cert: Certificate) => {
    setBusyId(cert.id);
    try {
      const res = await endpoints.setAutoRenew(cert.id, { enabled: !cert.auto_renew });
      setCerts((prev) => prev.map((c) => (c.id === cert.id ? res.certificate : c)));
      toast.success(res.certificate.auto_renew ? t('cert.autoRenew.enabled') : t('cert.autoRenew.disabled'), cert.common_name);
    } catch (err) {
      toast.error(t('cert.autoRenew.failed'), errorMessage(err));
    } finally {
      setBusyId(null);
    }
  };

  const onRunSweep = async () => {
    setSweeping(true);
    try {
      const sum = await endpoints.runRenewals({});
      toast.success(
        t('cert.renewals.runSuccess', { renewed: sum.renewed, failed: sum.failed, skipped: sum.skipped }),
      );
      setRenewalOffset(0);
      await Promise.all([load(), loadRenewals(0)]);
    } catch (err) {
      toast.error(t('cert.renewals.runFailed'), errorMessage(err));
    } finally {
      setSweeping(false);
    }
  };

  const confirmDelete = async () => {
    if (!pendingDelete) return;
    setDeleting(true);
    try {
      await endpoints.deleteCertificate(pendingDelete.id);
      toast.success(t('cert.deleted'), pendingDelete.common_name);
      setPendingDelete(null);
      await load();
    } catch (err) {
      toast.error(t('cert.deleteFailed'), errorMessage(err));
    } finally {
      setDeleting(false);
    }
  };

  const tiles: Array<{ key: Filter; label: string; value: number; tone: BadgeTone }> = [
    { key: 'all', label: t('cert.total'), value: summary.total, tone: 'neutral' },
    { key: 'valid', label: t('cert.valid'), value: summary.valid, tone: 'success' },
    { key: 'expiring', label: t('cert.expiring'), value: summary.expiring, tone: 'warning' },
    { key: 'expired', label: t('cert.expired'), value: summary.expired, tone: 'danger' },
    { key: 'pending', label: t('cert.pending'), value: summary.pending, tone: 'neutral' },
  ];

  return (
    <>
      <div className="page-head">
        <div>
          <h1 className="page-head__title">{t('cert.title')}</h1>
          <p className="page-head__desc">{t('cert.subtitle')}</p>
        </div>
        <div className="page-head__actions">
          <Button icon={<Icon name="refresh" size={14} />} onClick={() => void load()} loading={loading}>
            {t('common.refresh')}
          </Button>
          {canMutate ? (
            <>
              <Button
                icon={<Icon name="refresh" size={14} />}
                onClick={() => void onRunSweep()}
                loading={sweeping}
              >
                {t('cert.renewals.run')}
              </Button>
              <Button icon={<Icon name="plus" size={15} />} onClick={() => setImportOpen(true)}>
                {t('cert.import')}
              </Button>
              <Button variant="primary" icon={<Icon name="lock" size={14} />} onClick={() => setSelfSignedOpen(true)}>
                {t('cert.selfSigned')}
              </Button>
            </>
          ) : null}
        </div>
      </div>

      {error ? (
        <div className="alert" role="alert" style={{ marginBottom: 14 }}>
          <span className="alert__icon" aria-hidden="true">
            <Icon name="alert" size={15} />
          </span>
          <span>{error}</span>
        </div>
      ) : null}

      <div className="cert-tiles">
        {tiles.map((tile) => (
          <button
            key={tile.key}
            type="button"
            className={`cert-tile${filter === tile.key ? ' cert-tile--active' : ''}`}
            onClick={() => setFilter(tile.key)}
            aria-pressed={filter === tile.key}
          >
            <span className="cert-tile__label">{tile.label}</span>
            <span className={`cert-tile__value cert-tile__value--${tile.tone}`}>{tile.value}</span>
          </button>
        ))}
      </div>

      <div className="cert-toolbar">
        <div className="seg" role="group" aria-label={t('cert.status')}>
          {FILTERS.map((f) => (
            <button
              key={f}
              type="button"
              className={`seg__btn${filter === f ? ' is-active' : ''}`}
              onClick={() => setFilter(f)}
              aria-pressed={filter === f}
            >
              {t(FILTER_LABEL[f])}
            </button>
          ))}
        </div>
        {summary.next_expiry ? (
          <span className="cert-toolbar__next">
            {t('cert.nextExpiry')}: <strong className="mono">{formatDate(summary.next_expiry)}</strong>
          </span>
        ) : null}
      </div>

      <section className="card">
        <div className="card__body card__body--flush">
          <Table caption={t('cert.title')}>
            <THead>
              <tr>
                <Th>{t('cert.commonName')}</Th>
                <Th>{t('cert.source')}</Th>
                <Th>{t('cert.status')}</Th>
                <Th>{t('cert.issuer')}</Th>
                <Th>{t('cert.expires')}</Th>
                <Th className="cell-right">{t('common.actions')}</Th>
              </tr>
            </THead>
            <TBody>
              {certs.length === 0 ? (
                <TableMessageRow colSpan={6}>
                  <EmptyState
                    icon="lock"
                    title={loading ? t('cert.loading') : filter === 'all' ? t('cert.empty') : t('cert.emptyFilter')}
                    description={filter === 'all' ? t('cert.emptyHint') : t('cert.emptyFilterHint')}
                    action={
                      !loading && canMutate && filter === 'all' ? (
                        <Button variant="primary" icon={<Icon name="plus" size={15} />} onClick={() => setSelfSignedOpen(true)}>
                          {t('cert.selfSigned')}
                        </Button>
                      ) : undefined
                    }
                  />
                </TableMessageRow>
              ) : (
                certs.map((cert) => (
                  <CertificateRows
                    key={cert.id}
                    cert={cert}
                    domainName={domainName(cert.domain_id)}
                    expanded={expandedId === cert.id}
                    busy={busyId === cert.id}
                    canMutate={canMutate}
                    onToggle={() => setExpandedId((prev) => (prev === cert.id ? null : cert.id))}
                    onRenew={() => void onRenew(cert)}
                    onAutoRenew={() => void onAutoRenew(cert)}
                    onChallenge={() => void onChallenge(cert)}
                    onDelete={() => setPendingDelete(cert)}
                  />
                ))
              )}
            </TBody>
          </Table>
        </div>
      </section>

      <section className="card" style={{ marginTop: 18 }}>
        <div className="card__head">
          <div>
            <h2 className="card__title">{t('cert.renewals.title')}</h2>
            <p className="card__hint">{t('cert.renewals.hint')}</p>
          </div>
          <div className="cert-toolbar__next">
            <Button
              icon={<Icon name="refresh" size={14} />}
              onClick={() => void loadRenewals(renewalOffset)}
              loading={renewalLoading}
            >
              {t('common.refresh')}
            </Button>
          </div>
        </div>
        <div className="card__body card__body--flush">
          {renewalError ? (
            <div className="alert" role="alert" style={{ margin: 14 }}>
              <span className="alert__icon" aria-hidden="true">
                <Icon name="alert" size={15} />
              </span>
              <span>{renewalError}</span>
            </div>
          ) : (
            <Table caption={t('cert.renewals.title')}>
              <THead>
                <tr>
                  <Th>{t('cert.renewals.col.when')}</Th>
                  <Th>{t('cert.renewals.col.certificate')}</Th>
                  <Th>{t('cert.renewals.col.source')}</Th>
                  <Th>{t('cert.renewals.col.trigger')}</Th>
                  <Th>{t('cert.renewals.col.outcome')}</Th>
                  <Th className="cell-right">{t('cert.renewals.col.days')}</Th>
                  <Th>{t('cert.renewals.col.message')}</Th>
                </tr>
              </THead>
              <TBody>
                {renewals.length === 0 ? (
                  <TableMessageRow colSpan={7}>
                    <EmptyState
                      icon="refresh"
                      title={renewalLoading ? t('cert.loading') : t('cert.renewals.empty')}
                      description={t('cert.renewals.emptyHint')}
                    />
                  </TableMessageRow>
                ) : (
                  renewals.map((rec) => (
                    <tr key={rec.id}>
                      <Td>
                        <span className="cell-muted">{formatDateTime(rec.created_at)}</span>
                      </Td>
                      <Td>
                        <span className="table__name mono">{rec.common_name}</span>
                      </Td>
                      <Td>
                        <Badge tone={rec.source === 'acme' ? 'info' : rec.source === 'self-signed' ? 'warning' : 'neutral'}>
                          {rec.source}
                        </Badge>
                      </Td>
                      <Td>
                        <span className="cell-muted">{t(TRIGGER_LABEL[rec.trigger])}</span>
                      </Td>
                      <Td>
                        <Badge tone={outcomeToneOf(rec.outcome)} dot>
                          {t(OUTCOME_LABEL[rec.outcome])}
                        </Badge>
                      </Td>
                      <Td className="cell-right">
                        <span className="mono">{rec.days_added > 0 ? `+${rec.days_added}` : '—'}</span>
                      </Td>
                      <Td>
                        <span className="cell-muted renewals-message">{rec.message || '—'}</span>
                      </Td>
                    </tr>
                  ))
                )}
              </TBody>
            </Table>
          )}
        </div>
        {renewalTotal > RENEWAL_PAGE ? (
          <div className="pager">
            <span className="pager__info">
              {t('cert.renewals.showing', {
                from: renewalOffset + 1,
                to: Math.min(renewalOffset + RENEWAL_PAGE, renewalTotal),
                total: renewalTotal,
              })}
            </span>
            <div className="pager__actions">
              <Button
                disabled={renewalOffset === 0 || renewalLoading}
                onClick={() => setRenewalOffset((prev) => Math.max(0, prev - RENEWAL_PAGE))}
              >
                {t('cert.renewals.prev')}
              </Button>
              <Button
                disabled={renewalOffset + RENEWAL_PAGE >= renewalTotal || renewalLoading}
                onClick={() => setRenewalOffset((prev) => prev + RENEWAL_PAGE)}
              >
                {t('cert.renewals.next')}
              </Button>
            </div>
          </div>
        ) : null}
      </section>

      <CertificateFormModal
        mode="import"
        open={importOpen}
        domainOptions={domainOptions}
        onClose={() => setImportOpen(false)}
        onDone={async (name) => {
          setImportOpen(false);
          toast.success(t('cert.imported'), name);
          await load();
        }}
      />

      <CertificateFormModal
        mode="self-signed"
        open={selfSignedOpen}
        domainOptions={domainOptions}
        onClose={() => setSelfSignedOpen(false)}
        onDone={async (name) => {
          setSelfSignedOpen(false);
          toast.success(t('cert.issued'), name);
          await load();
        }}
      />

      <Modal
        open={challenge !== null}
        onClose={() => setChallenge(null)}
        title={t('cert.challengeTitle')}
        description={t('cert.challengeHint')}
        footer={
          <Button variant="primary" onClick={() => setChallenge(null)}>
            {t('common.close')}
          </Button>
        }
      >
        {challenge ? (
          <div className="cert-challenge">
            <Field label={t('cert.challengePath')} htmlFor="challenge-path">
              <TextInput id="challenge-path" mono readOnly value={challenge.path} />
            </Field>
            <Field label={t('cert.challengeToken')} htmlFor="challenge-token">
              <TextInput id="challenge-token" mono readOnly value={challenge.token} />
            </Field>
            <Field label={t('cert.challengeKeyAuth')} htmlFor="challenge-keyauth">
              <TextInput id="challenge-keyauth" mono readOnly value={challenge.key_authorization} />
            </Field>
            <p className="cert-challenge__expiry">
              {t('cert.challengeExpires')}: <strong className="mono">{formatDate(challenge.expires_at)}</strong>
            </p>
          </div>
        ) : null}
      </Modal>

      <Modal
        open={pendingDelete !== null}
        size="sm"
        busy={deleting}
        onClose={() => setPendingDelete(null)}
        title={t('cert.delete')}
        description={t('cert.confirmDelete')}
        footer={
          <>
            <Button onClick={() => setPendingDelete(null)} disabled={deleting}>
              {t('common.cancel')}
            </Button>
            <Button variant="danger" onClick={() => void confirmDelete()} loading={deleting}>
              {t('common.delete')}
            </Button>
          </>
        }
      >
        <p style={{ fontSize: 13 }}>
          <strong className="mono">{pendingDelete?.common_name}</strong>
        </p>
      </Modal>
    </>
  );
}

interface RowsProps {
  cert: Certificate;
  domainName: string;
  expanded: boolean;
  busy: boolean;
  canMutate: boolean;
  onToggle: () => void;
  onRenew: () => void;
  onAutoRenew: () => void;
  onChallenge: () => void;
  onDelete: () => void;
}

function CertificateRows({
  cert,
  domainName,
  expanded,
  busy,
  canMutate,
  onToggle,
  onRenew,
  onAutoRenew,
  onChallenge,
  onDelete,
}: RowsProps) {
  const { t } = useI18n();
  return (
    <>
      <tr>
        <Td>
          <div className="cert-name">
            <span className="table__name mono">{cert.common_name}</span>
            {cert.sans.length > 1 ? (
              <span className="cert-sans">
                {cert.sans
                  .filter((s) => s !== cert.common_name)
                  .map((s) => (
                    <span key={s} className="cert-san">
                      {s}
                    </span>
                  ))}
              </span>
            ) : null}
          </div>
        </Td>
        <Td>
          <Badge tone={cert.source === 'acme' ? 'info' : cert.source === 'self-signed' ? 'warning' : 'neutral'}>
            {cert.source}
          </Badge>
        </Td>
        <Td>
          <Badge tone={statusToneOf(cert.status)} dot>
            {cert.status}
          </Badge>
        </Td>
        <Td>
          <span className="cell-muted">{cert.issuer || '—'}</span>
        </Td>
        <Td>
          <div className="cert-expiry">
            <span className="cell-muted">{formatDate(cert.not_after)}</span>
            <span className={`cert-days cert-days--${statusToneOf(cert.status)}`}>
              {cert.days_left < 0
                ? t('cert.daysAgo', { count: Math.abs(cert.days_left) })
                : t('cert.daysLeftValue', { count: cert.days_left })}
            </span>
          </div>
        </Td>
        <Td>
          <div className="table__actions">
            <IconButton label={expanded ? t('cert.hideDetails') : t('cert.details')} onClick={onToggle}>
              <Icon name="info" size={15} />
            </IconButton>
            {canMutate && cert.source !== 'imported' ? (
              <button
                type="button"
                className={`autorenew-toggle${cert.auto_renew ? ' is-on' : ''}`}
                onClick={onAutoRenew}
                disabled={busy}
                aria-pressed={cert.auto_renew}
                title={t('cert.autoRenew.toggle', { name: cert.common_name })}
              >
                {cert.auto_renew ? t('cert.autoRenew.on') : t('cert.autoRenew.off')}
              </button>
            ) : null}
            {canMutate && cert.source === 'self-signed' ? (
              <IconButton label={`${t('cert.renew')} — ${cert.common_name}`} onClick={onRenew} disabled={busy}>
                <Icon name="refresh" size={15} />
              </IconButton>
            ) : null}
            {canMutate && cert.source === 'acme' ? (
              <IconButton label={`${t('cert.challenge')} — ${cert.common_name}`} onClick={onChallenge} disabled={busy}>
                <Icon name="key" size={15} />
              </IconButton>
            ) : null}
            {canMutate ? (
              <IconButton label={`${t('cert.delete')} — ${cert.common_name}`} onClick={onDelete} disabled={busy}>
                <Icon name="trash" size={15} />
              </IconButton>
            ) : null}
          </div>
        </Td>
      </tr>
      {expanded ? (
        <tr className="cert-details-row">
          <Td colSpan={6}>
            <dl className="cert-details">
              <div>
                <dt>{t('cert.serial')}</dt>
                <dd className="mono">{cert.serial || '—'}</dd>
              </div>
              <div>
                <dt>{t('cert.keyType')}</dt>
                <dd>{cert.key_type || '—'}</dd>
              </div>
              <div className="cert-details__wide">
                <dt>{t('cert.fingerprint')}</dt>
                <dd className="mono cert-fingerprint">{cert.fingerprint}</dd>
              </div>
              <div>
                <dt>{t('cert.notBefore')}</dt>
                <dd className="mono">{formatDate(cert.not_before)}</dd>
              </div>
              <div>
                <dt>{t('cert.notAfter')}</dt>
                <dd className="mono">{formatDate(cert.not_after)}</dd>
              </div>
              <div>
                <dt>{t('cert.autoRenew')}</dt>
                <dd>{cert.auto_renew ? t('common.yes') : t('common.no')}</dd>
              </div>
              <div>
                <dt>{t('cert.domain')}</dt>
                <dd className="mono">{domainName || cert.domain_id || '—'}</dd>
              </div>
            </dl>
          </Td>
        </tr>
      ) : null}
    </>
  );
}

interface FormModalProps {
  mode: 'import' | 'self-signed';
  open: boolean;
  domainOptions: Array<{ value: string; label: string }>;
  onClose: () => void;
  onDone: (commonName: string) => void | Promise<void>;
}

function CertificateFormModal({ mode, open, domainOptions, onClose, onDone }: FormModalProps) {
  const { t } = useI18n();
  const [commonName, setCommonName] = useState('');
  const [domainId, setDomainId] = useState('');
  const [sans, setSans] = useState('');
  const [days, setDays] = useState('365');
  const [certPem, setCertPem] = useState('');
  const [keyPem, setKeyPem] = useState('');
  const [autoRenew, setAutoRenew] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [formError, setFormError] = useState<string | null>(null);

  // Reset the form whenever the modal opens.
  useEffect(() => {
    if (!open) return;
    setCommonName('');
    setDomainId('');
    setSans('');
    setDays('365');
    setCertPem('');
    setKeyPem('');
    setAutoRenew(false);
    setFormError(null);
    setSubmitting(false);
  }, [open, mode]);

  const isImport = mode === 'import';

  const submit = async () => {
    setFormError(null);
    const cn = commonName.trim().toLowerCase();
    if (!isImport && !cn) {
      setFormError(t('cert.commonNameRequired'));
      return;
    }
    if (isImport && !certPem.trim()) {
      setFormError(t('cert.certPemRequired'));
      return;
    }
    setSubmitting(true);
    try {
      if (isImport) {
        const res = await endpoints.importCertificate({
          common_name: cn,
          domain_id: domainId || undefined,
          sans: parseSans(sans),
          cert_pem: certPem,
          key_pem: keyPem.trim() || undefined,
          auto_renew: autoRenew,
        });
        await onDone(res.certificate.common_name);
      } else {
        const parsedDays = Number.parseInt(days, 10);
        const res = await endpoints.issueSelfSigned({
          common_name: cn,
          domain_id: domainId || undefined,
          sans: parseSans(sans),
          days: Number.isFinite(parsedDays) && parsedDays > 0 ? parsedDays : 365,
        });
        await onDone(res.certificate.common_name);
      }
    } catch (err) {
      setFormError(errorMessage(err, t('cert.saveFailed')));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Modal
      open={open}
      busy={submitting}
      onClose={onClose}
      title={isImport ? t('cert.import') : t('cert.selfSigned')}
      description={isImport ? t('cert.importHint') : t('cert.selfSignedHint')}
      footer={
        <>
          <Button onClick={onClose} disabled={submitting}>
            {t('common.cancel')}
          </Button>
          <Button variant="primary" onClick={() => void submit()} loading={submitting}>
            {isImport ? t('cert.import') : t('cert.selfSigned')}
          </Button>
        </>
      }
    >
      <form
        className="form"
        onSubmit={(event) => {
          event.preventDefault();
          void submit();
        }}
      >
        {formError ? (
          <div className="alert alert--danger" role="alert">
            <span className="alert__icon" aria-hidden="true">
              <Icon name="alert" size={15} />
            </span>
            <span>{formError}</span>
          </div>
        ) : null}

        <Field
          label={t('cert.commonName')}
          htmlFor="cert-cn"
          hint={isImport ? t('cert.commonNameImportHint') : undefined}
        >
          <TextInput
            id="cert-cn"
            mono
            placeholder="example.com"
            value={commonName}
            onChange={(event) => setCommonName(event.target.value)}
            autoComplete="off"
          />
        </Field>

        <Field label={t('cert.domain')} htmlFor="cert-domain">
          <Select
            id="cert-domain"
            options={domainOptions}
            value={domainId}
            onChange={(event) => setDomainId(event.target.value)}
          />
        </Field>

        <Field label={t('cert.sans')} htmlFor="cert-sans" hint={t('cert.sansPlaceholder')}>
          <TextInput
            id="cert-sans"
            mono
            placeholder="www.example.com, api.example.com"
            value={sans}
            onChange={(event) => setSans(event.target.value)}
            autoComplete="off"
          />
        </Field>

        {isImport ? (
          <>
            <Field label={t('cert.certPem')} htmlFor="cert-pem">
              <textarea
                id="cert-pem"
                className="input input--mono cert-textarea"
                rows={5}
                spellCheck={false}
                placeholder="-----BEGIN CERTIFICATE-----"
                value={certPem}
                onChange={(event) => setCertPem(event.target.value)}
              />
            </Field>
            <Field label={t('cert.keyPem')} htmlFor="cert-key" hint={t('cert.keyPemHint')}>
              <textarea
                id="cert-key"
                className="input input--mono cert-textarea"
                rows={4}
                spellCheck={false}
                placeholder="-----BEGIN PRIVATE KEY-----"
                value={keyPem}
                onChange={(event) => setKeyPem(event.target.value)}
              />
            </Field>
            <Switch id="cert-auto-renew" checked={autoRenew} onChange={setAutoRenew} label={t('cert.autoRenew')} />
          </>
        ) : (
          <Field label={t('cert.days')} htmlFor="cert-days" hint={t('cert.daysHint')}>
            <TextInput
              id="cert-days"
              type="number"
              min={1}
              max={3650}
              value={days}
              onChange={(event) => setDays(event.target.value)}
            />
          </Field>
        )}
      </form>
    </Modal>
  );
}
