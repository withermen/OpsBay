import { useCallback, useEffect, useState } from 'react';
import { endpoints, errorMessage } from '../api/client';
import type { ApiKey } from '../api/types';
import { Badge } from '../components/Badge';
import { Button } from '../components/Button';
import { EmptyState } from '../components/EmptyState';
import { Field, Select, TextInput } from '../components/Field';
import { Icon } from '../components/Icon';
import { Modal } from '../components/Modal';
import { Table, TBody, Td, Th, THead, TableMessageRow } from '../components/Table';
import { useToast } from '../components/Toast';
import { formatDateTime, formatRelative } from '../lib/format';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../state/auth';

interface KeyStatus {
  labelKey: 'apikeys.active' | 'apikeys.revoked' | 'apikeys.expired';
  tone: 'success' | 'danger' | 'warning';
}

function keyStatus(key: ApiKey): KeyStatus {
  if (key.revoked_at) return { labelKey: 'apikeys.revoked', tone: 'danger' };
  if (!key.active) return { labelKey: 'apikeys.expired', tone: 'warning' };
  return { labelKey: 'apikeys.active', tone: 'success' };
}

export function ApiKeysPage() {
  const { t } = useI18n();
  const { user } = useAuth();
  const toast = useToast();

  const [keys, setKeys] = useState<ApiKey[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState('');
  const [role, setRole] = useState('');
  const [days, setDays] = useState('');
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState<string | null>(null);

  const [secret, setSecret] = useState<string | null>(null);
  const [pendingRevoke, setPendingRevoke] = useState<ApiKey | null>(null);
  const [revoking, setRevoking] = useState(false);

  const canMutate = user?.role === 'admin' || user?.role === 'operator';

  const load = useCallback(async (signal?: AbortSignal) => {
    setLoading(true);
    try {
      const res = await endpoints.apiKeys(signal);
      setKeys(res.items ?? []);
      setError(null);
    } catch (err) {
      if (err instanceof DOMException && err.name === 'AbortError') return;
      setError(errorMessage(err, t('apikeys.loadFailed')));
    } finally {
      setLoading(false);
    }
  }, [t]);

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  const openCreate = () => {
    setName('');
    setRole('');
    setDays('');
    setCreateError(null);
    setCreateOpen(true);
  };

  const submitCreate = async () => {
    if (creating) return;
    if (!name.trim()) {
      setCreateError(t('apikeys.name'));
      return;
    }
    setCreating(true);
    setCreateError(null);
    try {
      const parsedDays = Number.parseInt(days, 10);
      const res = await endpoints.createApiKey({
        name: name.trim(),
        role: role || undefined,
        expires_in_days: Number.isFinite(parsedDays) && parsedDays > 0 ? parsedDays : 0,
      });
      setCreateOpen(false);
      setSecret(res.secret);
      toast.success(t('apikeys.createdToast'), res.api_key.name);
      await load();
    } catch (err) {
      setCreateError(errorMessage(err, t('apikeys.createFailed')));
    } finally {
      setCreating(false);
    }
  };

  const confirmRevoke = async () => {
    if (!pendingRevoke || revoking) return;
    setRevoking(true);
    try {
      await endpoints.revokeApiKey(pendingRevoke.id);
      toast.success(t('apikeys.revokedToast'), pendingRevoke.name);
      setPendingRevoke(null);
      await load();
    } catch (err) {
      toast.error(t('apikeys.revokeFailed'), errorMessage(err, t('apikeys.revokeFailed')));
    } finally {
      setRevoking(false);
    }
  };

  const copy = async (value: string) => {
    try {
      await navigator.clipboard.writeText(value);
      toast.info(t('apikeys.copied'));
    } catch {
      toast.error(t('apikeys.copied'));
    }
  };

  return (
    <>
      <div className="page-head">
        <div>
          <h1 className="page-head__title">{t('apikeys.title')}</h1>
          <p className="page-head__desc">{t('apikeys.desc')}</p>
        </div>
        <div className="page-head__actions">
          <Button icon={<Icon name="refresh" size={14} />} onClick={() => void load()} loading={loading}>
            {t('files.refresh')}
          </Button>
          {canMutate ? (
            <Button variant="primary" icon={<Icon name="plus" size={14} />} onClick={openCreate}>
              {t('apikeys.create')}
            </Button>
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

      {!canMutate ? (
        <div className="alert alert--info" style={{ marginBottom: 14 }}>
          <span className="alert__icon" aria-hidden="true">
            <Icon name="info" size={15} />
          </span>
          <span>{t('apikeys.readOnly')}</span>
        </div>
      ) : null}

      <section className="card">
        <div className="card__body card__body--flush">
          <Table caption={t('apikeys.title')}>
            <THead>
              <tr>
                <Th>{t('apikeys.col.name')}</Th>
                <Th>{t('apikeys.col.prefix')}</Th>
                <Th>{t('apikeys.col.role')}</Th>
                <Th>{t('apikeys.col.owner')}</Th>
                <Th>{t('apikeys.col.created')}</Th>
                <Th>{t('apikeys.col.lastUsed')}</Th>
                <Th>{t('apikeys.col.expires')}</Th>
                <Th>{t('apikeys.col.status')}</Th>
                <Th>{t('apikeys.col.actions')}</Th>
              </tr>
            </THead>
            <TBody>
              {keys.length === 0 ? (
                <TableMessageRow colSpan={9}>
                  <EmptyState
                    icon="key"
                    title={loading ? '…' : t('apikeys.empty')}
                    description={t('apikeys.emptyHint')}
                  />
                </TableMessageRow>
              ) : (
                keys.map((key) => {
                  const status = keyStatus(key);
                  return (
                    <tr key={key.id}>
                      <Td>
                        <span className="table__name">{key.name}</span>
                      </Td>
                      <Td>
                        <span className="cell-mono">{key.prefix}…</span>
                      </Td>
                      <Td>
                        <Badge tone={key.role === 'admin' ? 'danger' : key.role === 'operator' ? 'info' : 'neutral'}>
                          {key.role}
                        </Badge>
                      </Td>
                      <Td>
                        <span className="cell-muted">{key.username}</span>
                      </Td>
                      <Td>
                        <span className="cell-muted" title={formatDateTime(key.created_at)}>
                          {formatRelative(key.created_at)}
                        </span>
                      </Td>
                      <Td>
                        <span className="cell-muted" title={key.last_used_at ? formatDateTime(key.last_used_at) : ''}>
                          {key.last_used_at ? formatRelative(key.last_used_at) : '—'}
                        </span>
                      </Td>
                      <Td>
                        <span className="cell-muted" title={key.expires_at ? formatDateTime(key.expires_at) : ''}>
                          {key.expires_at ? formatRelative(key.expires_at) : t('apikeys.never')}
                        </span>
                      </Td>
                      <Td>
                        <Badge tone={status.tone}>{t(status.labelKey)}</Badge>
                      </Td>
                      <Td>
                        {canMutate && key.active ? (
                          <Button
                            size="sm"
                            variant="danger"
                            icon={<Icon name="trash" size={13} />}
                            onClick={() => setPendingRevoke(key)}
                          >
                            {t('apikeys.revoke')}
                          </Button>
                        ) : (
                          <span className="cell-muted">—</span>
                        )}
                      </Td>
                    </tr>
                  );
                })
              )}
            </TBody>
          </Table>
        </div>
      </section>

      <Modal
        open={createOpen}
        title={t('apikeys.createTitle')}
        onClose={() => setCreateOpen(false)}
        busy={creating}
        size="sm"
        footer={
          <>
            <Button onClick={() => setCreateOpen(false)} disabled={creating}>
              {t('settings.twofa.cancel')}
            </Button>
            <Button variant="primary" onClick={() => void submitCreate()} loading={creating}>
              {t('apikeys.create')}
            </Button>
          </>
        }
      >
        {createError ? (
          <div className="alert" role="alert" style={{ marginBottom: 12 }}>
            <span className="alert__icon" aria-hidden="true">
              <Icon name="alert" size={15} />
            </span>
            <span>{createError}</span>
          </div>
        ) : null}
        <div className="stack">
          <Field label={t('apikeys.name')} htmlFor="apikey-name">
            <TextInput
              id="apikey-name"
              value={name}
              onChange={(event) => setName(event.target.value)}
              placeholder={t('apikeys.namePlaceholder')}
              maxLength={64}
              disabled={creating}
              autoFocus
            />
          </Field>
          <Field label={t('apikeys.role')} htmlFor="apikey-role">
            <Select
              id="apikey-role"
              value={role}
              onChange={(event) => setRole(event.target.value)}
              disabled={creating}
              options={[
                { value: '', label: t('apikeys.roleInherit') },
                { value: 'viewer', label: 'viewer' },
                { value: 'operator', label: 'operator' },
                ...(user?.role === 'admin' ? [{ value: 'admin', label: 'admin' }] : []),
              ]}
            />
          </Field>
          <Field label={t('apikeys.expires')} htmlFor="apikey-days" hint={t('apikeys.expiresHint')}>
            <TextInput
              id="apikey-days"
              type="number"
              min={0}
              max={3650}
              value={days}
              onChange={(event) => setDays(event.target.value)}
              placeholder="90"
              disabled={creating}
            />
          </Field>
        </div>
      </Modal>

      <Modal
        open={secret !== null}
        title={t('apikeys.secretTitle')}
        description={t('apikeys.secretWarning')}
        onClose={() => setSecret(null)}
        size="sm"
        footer={
          <Button variant="primary" onClick={() => setSecret(null)}>
            {t('apikeys.close')}
          </Button>
        }
      >
        <div className="secret-box">
          <code className="secret-box__value">{secret}</code>
          <Button
            size="sm"
            icon={<Icon name="copy" size={13} />}
            onClick={() => void copy(secret ?? '')}
          >
            {t('apikeys.copy')}
          </Button>
        </div>
      </Modal>

      <Modal
        open={pendingRevoke !== null}
        title={t('apikeys.revokeTitle')}
        description={t('apikeys.revokeConfirmDesc')}
        onClose={() => setPendingRevoke(null)}
        busy={revoking}
        size="sm"
        footer={
          <>
            <Button onClick={() => setPendingRevoke(null)} disabled={revoking}>
              {t('settings.twofa.cancel')}
            </Button>
            <Button variant="danger" onClick={() => void confirmRevoke()} loading={revoking}>
              {t('apikeys.revoke')}
            </Button>
          </>
        }
      >
        <p>{t('apikeys.revokeConfirm', { name: pendingRevoke?.name ?? '' })}</p>
      </Modal>
    </>
  );
}
