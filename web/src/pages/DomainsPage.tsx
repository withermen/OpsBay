import { useCallback, useEffect, useMemo, useState } from 'react';
import { endpoints, errorMessage } from '../api/client';
import type { Domain } from '../api/types';
import { Badge, statusTone } from '../components/Badge';
import { Button, IconButton } from '../components/Button';
import { DomainFormModal } from '../components/DomainFormModal';
import { EmptyState } from '../components/EmptyState';
import { Icon } from '../components/Icon';
import { Modal } from '../components/Modal';
import { Table, TBody, Td, Th, THead, TableMessageRow } from '../components/Table';
import { useToast } from '../components/Toast';
import { VHostModal } from '../components/VHostModal';
import { useAuth } from '../state/auth';
import { useI18n } from '../lib/i18n';
import { formatDate } from '../lib/format';

export function DomainsPage() {
  const toast = useToast();
  const { t } = useI18n();
  const { user } = useAuth();
  const canApply = user?.role === 'admin' || user?.role === 'operator';
  const [domains, setDomains] = useState<Domain[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [query, setQuery] = useState('');

  const [formOpen, setFormOpen] = useState(false);
  const [editing, setEditing] = useState<Domain | null>(null);
  const [pendingDelete, setPendingDelete] = useState<Domain | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [togglingId, setTogglingId] = useState<string | null>(null);
  const [vhostDomain, setVhostDomain] = useState<Domain | null>(null);

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const res = await endpoints.domains(signal);
      setDomains(res.items ?? []);
      setError(null);
    } catch (err) {
      if (err instanceof DOMException && err.name === 'AbortError') return;
      setError(errorMessage(err, 'Unable to load domains'));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return domains;
    return domains.filter(
      (d) =>
        d.name.toLowerCase().includes(q) ||
        d.document_root.toLowerCase().includes(q) ||
        d.php_version.toLowerCase().includes(q) ||
        d.status.toLowerCase().includes(q),
    );
  }, [domains, query]);

  const openCreate = () => {
    setEditing(null);
    setFormOpen(true);
  };

  const openEdit = (domain: Domain) => {
    setEditing(domain);
    setFormOpen(true);
  };

  const onSaved = (domain: Domain, mode: 'create' | 'edit') => {
    setFormOpen(false);
    setEditing(null);
    setDomains((prev) => {
      if (mode === 'create') return [...prev, domain].sort((a, b) => a.name.localeCompare(b.name));
      return prev.map((d) => (d.id === domain.id ? domain : d));
    });
    toast.success(mode === 'create' ? t('domains.created') : t('domains.updated'), domain.name);
  };

  const toggleSsl = async (domain: Domain) => {
    setTogglingId(domain.id);
    const next = !domain.ssl_enabled;
    try {
      const res = await endpoints.patchDomain(domain.id, { ssl_enabled: next });
      setDomains((prev) => prev.map((d) => (d.id === domain.id ? res.domain : d)));
      toast.success(next ? t('domains.sslOn') : t('domains.sslOff'), domain.name);
    } catch (err) {
      toast.error(t('domains.sslFailed'), errorMessage(err));
    } finally {
      setTogglingId(null);
    }
  };

  const confirmDelete = async () => {
    if (!pendingDelete) return;
    setDeleting(true);
    try {
      await endpoints.deleteDomain(pendingDelete.id);
      setDomains((prev) => prev.filter((d) => d.id !== pendingDelete.id));
      toast.success(t('domains.deleted'), pendingDelete.name);
      setPendingDelete(null);
    } catch (err) {
      toast.error(t('domains.deleteFailed'), errorMessage(err));
    } finally {
      setDeleting(false);
    }
  };

  return (
    <>
      <div className="page-head">
        <div>
          <h1 className="page-head__title">{t('domains.title')}</h1>
          <p className="page-head__desc">
            {t(domains.length === 1 ? 'domains.desc' : 'domains.desc_plural', { count: domains.length })}
          </p>
        </div>
        <div className="page-head__actions">
          <div className="search">
            <span className="search__icon" aria-hidden="true">
              <Icon name="search" size={15} />
            </span>
            <label className="sr-only" htmlFor="domain-search">
              {t('domains.searchLabel')}
            </label>
            <input
              id="domain-search"
              className="input"
              type="search"
              placeholder={t('domains.search')}
              value={query}
              onChange={(event) => setQuery(event.target.value)}
            />
          </div>
          <Button icon={<Icon name="refresh" size={14} />} onClick={() => void load()} loading={loading}>
            {t('common.refresh')}
          </Button>
          <Button variant="primary" icon={<Icon name="plus" size={15} />} onClick={openCreate}>
            {t('domains.add')}
          </Button>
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

      <section className="card">
        <div className="card__body card__body--flush">
          <Table caption="Configured domains">
            <THead>
              <tr>
                <Th>{t('domains.col.domain')}</Th>
                <Th>{t('domains.col.root')}</Th>
                <Th>{t('domains.col.php')}</Th>
                <Th>{t('domains.col.ssl')}</Th>
                <Th>{t('domains.col.status')}</Th>
                <Th>{t('domains.col.created')}</Th>
                <Th className="cell-right">{t('common.actions')}</Th>
              </tr>
            </THead>
            <TBody>
              {filtered.length === 0 ? (
                <TableMessageRow colSpan={7}>
                  <EmptyState
                    icon="domains"
                    title={
                      loading
                        ? t('domains.loading')
                        : query
                          ? t('domains.emptySearch')
                          : t('domains.empty')
                    }
                    description={query ? t('domains.emptySearchDesc') : t('domains.emptyDesc')}
                    action={
                      !query && !loading ? (
                        <Button variant="primary" icon={<Icon name="plus" size={15} />} onClick={openCreate}>
                          {t('domains.add')}
                        </Button>
                      ) : undefined
                    }
                  />
                </TableMessageRow>
              ) : (
                filtered.map((domain) => (
                  <tr key={domain.id}>
                    <Td>
                      <span className="table__name mono">{domain.name}</span>
                    </Td>
                    <Td>
                      <span className="cell-mono">{domain.document_root}</span>
                    </Td>
                    <Td>
                      <Badge tone="neutral">{domain.php_version}</Badge>
                    </Td>
                    <Td>
                      <button
                        type="button"
                        className="btn btn--ghost btn--sm"
                        onClick={() => void toggleSsl(domain)}
                        disabled={togglingId === domain.id}
                        aria-label={`${domain.ssl_enabled ? 'Disable' : 'Enable'} SSL for ${domain.name}`}
                        title={`${domain.ssl_enabled ? 'Disable' : 'Enable'} SSL`}
                      >
                        {togglingId === domain.id ? (
                          <span className="spinner" aria-hidden="true" />
                        ) : (
                          <Icon name={domain.ssl_enabled ? 'lock' : 'unlock'} size={14} />
                        )}
                        <Badge tone={domain.ssl_enabled ? 'success' : 'neutral'}>
                          {domain.ssl_enabled ? 'enabled' : 'disabled'}
                        </Badge>
                      </button>
                    </Td>
                    <Td>
                      <Badge tone={statusTone(domain.status)} dot>
                        {domain.status || 'unknown'}
                      </Badge>
                    </Td>
                    <Td>
                      <span className="cell-muted">{formatDate(domain.created_at)}</span>
                    </Td>
                    <Td>
                      <div className="table__actions">
                        <IconButton
                          label={`${t('domains.vhost')} — ${domain.name}`}
                          onClick={() => setVhostDomain(domain)}
                        >
                          <Icon name="code" size={15} />
                        </IconButton>
                        <IconButton label={`${t('common.edit')} ${domain.name}`} onClick={() => openEdit(domain)}>
                          <Icon name="edit" size={15} />
                        </IconButton>
                        <IconButton label={`${t('common.delete')} ${domain.name}`} onClick={() => setPendingDelete(domain)}>
                          <Icon name="trash" size={15} />
                        </IconButton>
                      </div>
                    </Td>
                  </tr>
                ))
              )}
            </TBody>
          </Table>
        </div>
      </section>

      <DomainFormModal
        open={formOpen}
        domain={editing}
        onClose={() => {
          setFormOpen(false);
          setEditing(null);
        }}
        onSaved={onSaved}
      />

      <VHostModal
        open={vhostDomain !== null}
        domain={vhostDomain}
        canApply={canApply}
        onClose={() => setVhostDomain(null)}
      />

      <Modal
        open={pendingDelete !== null}
        size="sm"
        busy={deleting}
        onClose={() => setPendingDelete(null)}
        title="Delete domain"
        description="This removes the virtual host from OpsBay. Files on disk are left untouched."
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
          Are you sure you want to delete{' '}
          <strong className="mono">{pendingDelete?.name}</strong>? This action cannot be undone.
        </p>
      </Modal>
    </>
  );
}
