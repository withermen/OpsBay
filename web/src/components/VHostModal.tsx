import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { endpoints, errorMessage } from '../api/client';
import type { Domain, VHostPreview, VHostServer, WebserverStatus } from '../api/types';
import { useI18n } from '../lib/i18n';
import { Badge } from './Badge';
import { Button } from './Button';
import { Field, TextInput } from './Field';
import { Icon } from './Icon';
import { Modal } from './Modal';
import { useToast } from './Toast';

interface VHostModalProps {
  open: boolean;
  domain: Domain | null;
  onClose: () => void;
  /** Only admin/operator may install a config; viewers get a read-only view. */
  canApply?: boolean;
}

const ENGINES: Array<{ value: VHostServer; labelKey: 'vhost.engine.nginx' | 'vhost.engine.caddy' }> = [
  { value: 'nginx', labelKey: 'vhost.engine.nginx' },
  { value: 'caddy', labelKey: 'vhost.engine.caddy' },
];

export function VHostModal({ open, domain, onClose, canApply = false }: VHostModalProps) {
  const { t } = useI18n();
  const toast = useToast();

  const [server, setServer] = useState<VHostServer>('nginx');
  const [https, setHttps] = useState(false);
  const [proxy, setProxy] = useState('');
  const [aliases, setAliases] = useState('');
  const [bodySize, setBodySize] = useState('');

  /** Debounced copies of the free-text inputs. */
  const [debounced, setDebounced] = useState({ proxy: '', aliases: '', bodySize: '' });

  const [preview, setPreview] = useState<VHostPreview | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [applying, setApplying] = useState(false);
  const [status, setStatus] = useState<WebserverStatus | null>(null);
  const copyTimer = useRef<number | null>(null);

  /* Reset the form whenever a different domain is opened. */
  useEffect(() => {
    if (!open || !domain) return;
    setServer('nginx');
    setHttps(domain.ssl_enabled);
    setProxy('');
    setAliases('');
    setBodySize('');
    setDebounced({ proxy: '', aliases: '', bodySize: '' });
    setPreview(null);
    setError(null);
    setCopied(false);
  }, [open, domain]);

  /* Debounce the text inputs so typing does not hammer the API. */
  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebounced({ proxy, aliases, bodySize });
    }, 400);
    return () => window.clearTimeout(timer);
  }, [proxy, aliases, bodySize]);

  /* Load the host's web server inventory once per open. */
  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    endpoints
      .webserverStatus(controller.signal)
      .then(setStatus)
      .catch(() => setStatus(null));
    return () => controller.abort();
  }, [open]);

  /* Fetch the rendered config whenever an option changes. */
  useEffect(() => {
    if (!open || !domain) return;
    const controller = new AbortController();
    setLoading(true);
    endpoints
      .vhost(
        domain.id,
        {
          server,
          https,
          proxy: debounced.proxy.trim(),
          aliases: debounced.aliases.trim(),
          body_size: debounced.bodySize.trim(),
        },
        controller.signal,
      )
      .then((res) => {
        setPreview(res);
        setError(null);
      })
      .catch((err) => {
        if (err instanceof DOMException && err.name === 'AbortError') return;
        setError(errorMessage(err, t('vhost.loadFailed')));
        setPreview(null);
      })
      .finally(() => setLoading(false));
    return () => controller.abort();
  }, [open, domain, server, https, debounced, t]);

  useEffect(() => {
    return () => {
      if (copyTimer.current !== null) window.clearTimeout(copyTimer.current);
    };
  }, []);

  const copy = useCallback(async () => {
    if (!preview) return;
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(preview.config);
      } else {
        const area = document.createElement('textarea');
        area.value = preview.config;
        area.setAttribute('readonly', 'true');
        area.style.position = 'fixed';
        area.style.opacity = '0';
        document.body.appendChild(area);
        area.select();
        document.execCommand('copy');
        document.body.removeChild(area);
      }
      setCopied(true);
      if (copyTimer.current !== null) window.clearTimeout(copyTimer.current);
      copyTimer.current = window.setTimeout(() => setCopied(false), 1500);
    } catch {
      toast.error(t('common.copy'), t('vhost.copyFailed'));
    }
  }, [preview, toast, t]);

  const apply = useCallback(async () => {
    if (!domain || applying) return;
    setApplying(true);
    try {
      const res = await endpoints.applyVhost(domain.id, {
        server,
        https,
        proxy: debounced.proxy.trim(),
        aliases: debounced.aliases.trim(),
        body_size: debounced.bodySize.trim(),
      });
      toast.success(t('vhost.applyDone'), res.filename);
    } catch (err) {
      toast.error(t('vhost.applyFailed'), errorMessage(err));
    } finally {
      setApplying(false);
    }
  }, [domain, applying, server, https, debounced, toast, t]);

  const reloadEnabled = status?.reload_enabled ?? false;
  const canInstall = canApply && reloadEnabled && Boolean(preview?.validation.ok);

  const issues = preview?.validation.issues ?? [];
  const warnings = preview?.warnings ?? [];

  const engineBadge = useMemo(() => {
    const entry = status?.servers.find((s) => s.name === server);
    if (!entry) return null;
    return entry.available ? (
      <Badge tone="success" dot>
        {entry.version || server}
      </Badge>
    ) : (
      <Badge tone="neutral">{server} not installed</Badge>
    );
  }, [status, server]);

  return (
    <Modal
      open={open}
      title={t('vhost.title')}
      description={domain ? t('vhost.desc', { domain: domain.name }) : undefined}
      onClose={onClose}
      busy={applying}
      size="md"
    >
      <div className="vhost">
        <div className="vhost__controls">
          <div className="vhost__row">
            <span className="field__label">{t('vhost.server')}</span>
            <div className="seg" role="group" aria-label={t('vhost.server')}>
              {ENGINES.map((engine) => (
                <button
                  key={engine.value}
                  type="button"
                  className={`seg__btn${server === engine.value ? ' is-active' : ''}`}
                  aria-pressed={server === engine.value}
                  onClick={() => setServer(engine.value)}
                >
                  {t(engine.labelKey)}
                </button>
              ))}
            </div>
            {engineBadge}
          </div>

          <div className="vhost__row">
            <label className="switch" htmlFor="vhost-https">
              <input
                id="vhost-https"
                type="checkbox"
                role="switch"
                aria-checked={https}
                checked={https}
                onChange={(event) => setHttps(event.target.checked)}
              />
              <span className="switch__track" aria-hidden="true" />
              <span>{t('vhost.https')}</span>
            </label>
          </div>

          <div className="vhost__grid">
            <Field label={t('vhost.proxy')} htmlFor="vhost-proxy">
              <TextInput
                id="vhost-proxy"
                mono
                value={proxy}
                onChange={(event) => setProxy(event.target.value)}
                placeholder={t('vhost.proxyPlaceholder')}
                spellCheck={false}
                autoCapitalize="none"
              />
            </Field>
            <Field label={t('vhost.aliases')} htmlFor="vhost-aliases">
              <TextInput
                id="vhost-aliases"
                mono
                value={aliases}
                onChange={(event) => setAliases(event.target.value)}
                placeholder={t('vhost.aliasesPlaceholder')}
                spellCheck={false}
                autoCapitalize="none"
              />
            </Field>
            <Field label={t('vhost.bodySize')} htmlFor="vhost-bodysize">
              <TextInput
                id="vhost-bodysize"
                mono
                value={bodySize}
                onChange={(event) => setBodySize(event.target.value)}
                placeholder={t('vhost.bodySizePlaceholder')}
                spellCheck={false}
              />
            </Field>
          </div>
        </div>

        {error ? (
          <div className="alert" role="alert">
            <span className="alert__icon" aria-hidden="true">
              <Icon name="alert" size={15} />
            </span>
            <span>{error}</span>
          </div>
        ) : null}

        <div className="vhost__meta">
          <span className="vhost__file mono">{preview?.filename ?? '—'}</span>
          {loading ? <span className="spinner" aria-hidden="true" /> : null}
          {preview ? (
            preview.validation.ok ? (
              <Badge tone="success" dot>
                {t('vhost.valid')}
              </Badge>
            ) : (
              <Badge tone="danger" dot>
                {t('vhost.invalid')}
              </Badge>
            )
          ) : null}
          <div className="vhost__spacer" />
          <Button size="sm" icon={<Icon name="copy" size={14} />} onClick={() => void copy()} disabled={!preview}>
            {copied ? t('common.copied') : t('common.copy')}
          </Button>
        </div>

        <pre className="vhost__code" tabIndex={0} aria-label={t('vhost.title')}>
          {preview ? preview.config : loading ? t('vhost.loading') : '—'}
        </pre>

        {issues.length > 0 ? (
          <div className="vhost__issues">
            <p className="vhost__issues-title">{t('vhost.issues')}</p>
            <ul>
              {issues.map((issue, index) => (
                <li key={`${issue.line}-${index}`} className={`vhost__issue vhost__issue--${issue.severity}`}>
                  <span className="vhost__issue-line">{issue.line > 0 ? `L${issue.line}` : '—'}</span>
                  <span>{issue.message}</span>
                </li>
              ))}
            </ul>
          </div>
        ) : null}

        {warnings.length > 0 ? (
          <div className="vhost__issues vhost__issues--notes">
            <p className="vhost__issues-title">{t('vhost.warnings')}</p>
            <ul>
              {warnings.map((warning, index) => (
                <li key={index} className="vhost__issue vhost__issue--warn">
                  <span className="vhost__issue-line">note</span>
                  <span>{warning}</span>
                </li>
              ))}
            </ul>
          </div>
        ) : null}

        <div className="vhost__foot">
          {canApply ? (
            <Button
              variant="primary"
              icon={<Icon name="check" size={15} />}
              onClick={() => void apply()}
              loading={applying}
              disabled={!canInstall}
              title={reloadEnabled ? undefined : t('vhost.applyHint')}
            >
              {t('vhost.apply')}
            </Button>
          ) : null}
          {canApply && !reloadEnabled ? <span className="vhost__hint">{t('vhost.applyDisabled')}</span> : null}
          <div className="vhost__spacer" />
          <Button onClick={onClose} disabled={applying}>
            {t('common.close')}
          </Button>
        </div>
      </div>
    </Modal>
  );
}
