import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { endpoints, errorMessage } from '../api/client';
import type { AuditEvent } from '../api/types';
import { Badge } from '../components/Badge';
import { Button } from '../components/Button';
import { EmptyState } from '../components/EmptyState';
import { TextInput } from '../components/Field';
import { Icon } from '../components/Icon';
import { Table, TBody, Td, Th, THead, TableMessageRow } from '../components/Table';
import { formatDateTime, formatRelative } from '../lib/format';
import { useI18n } from '../lib/i18n';

const LIMITS = [25, 50, 100];

interface Filters {
  q: string;
  actor: string;
  action: string;
}

const EMPTY_FILTERS: Filters = { q: '', actor: '', action: '' };

function actionTone(action: string): 'success' | 'danger' | 'info' | 'warning' | 'neutral' {
  if (action.includes('create')) return 'success';
  if (action.includes('delete') || action.includes('revoke')) return 'danger';
  if (action.includes('update') || action.includes('patch') || action.includes('apply')) return 'info';
  if (action.includes('login') || action.includes('logout') || action.includes('2fa')) return 'warning';
  return 'neutral';
}

export function AuditPage() {
  const { t } = useI18n();
  const [events, setEvents] = useState<AuditEvent[]>([]);
  const [total, setTotal] = useState(0);
  const [limit, setLimit] = useState(50);
  const [offset, setOffset] = useState(0);
  const [draft, setDraft] = useState<Filters>(EMPTY_FILTERS);
  const [applied, setApplied] = useState<Filters>(EMPTY_FILTERS);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(
    async (params: { limit: number; offset: number; filters: Filters }, signal?: AbortSignal) => {
      setLoading(true);
      try {
        const res = await endpoints.audit(
          {
            limit: params.limit,
            offset: params.offset,
            q: params.filters.q,
            actor: params.filters.actor,
            action: params.filters.action,
          },
          signal,
        );
        setEvents(res.items ?? []);
        setTotal(res.total ?? res.items?.length ?? 0);
        setError(null);
      } catch (err) {
        if (err instanceof DOMException && err.name === 'AbortError') return;
        setError(errorMessage(err, 'Unable to load audit events'));
      } finally {
        setLoading(false);
      }
    },
    [],
  );

  useEffect(() => {
    const controller = new AbortController();
    void load({ limit, offset, filters: applied }, controller.signal);
    return () => controller.abort();
  }, [limit, offset, applied, load]);

  const applyFilters = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setOffset(0);
    setApplied({ q: draft.q.trim(), actor: draft.actor.trim(), action: draft.action.trim() });
  };

  const clearFilters = () => {
    setDraft(EMPTY_FILTERS);
    setApplied(EMPTY_FILTERS);
    setOffset(0);
  };

  const hasFilters = Boolean(applied.q || applied.actor || applied.action);
  const from = total === 0 ? 0 : offset + 1;
  const to = offset + events.length;
  const canPrev = offset > 0;
  const canNext = offset + events.length < total;

  return (
    <>
      <div className="page-head">
        <div>
          <h1 className="page-head__title">{t('audit.title')}</h1>
          <p className="page-head__desc">
            {t('audit.filter.showing', { from, to, total })}
          </p>
        </div>
        <div className="page-head__actions">
          <label className="sr-only" htmlFor="audit-limit">
            Events to show
          </label>
          <select
            id="audit-limit"
            className="select select--sm"
            value={limit}
            onChange={(event) => {
              setLimit(Number(event.target.value));
              setOffset(0);
            }}
          >
            {LIMITS.map((value) => (
              <option key={value} value={value}>
                Last {value}
              </option>
            ))}
          </select>
          <Button
            icon={<Icon name="refresh" size={14} />}
            onClick={() => void load({ limit, offset, filters: applied })}
            loading={loading}
          >
            Refresh
          </Button>
        </div>
      </div>

      <form className="audit-filters" onSubmit={applyFilters}>
        <div className="audit-filters__field audit-filters__field--grow">
          <label className="field__label" htmlFor="audit-q">
            {t('audit.filter.search')}
          </label>
          <TextInput
            id="audit-q"
            value={draft.q}
            onChange={(event) => setDraft({ ...draft, q: event.target.value })}
            placeholder={t('audit.filter.searchPlaceholder')}
          />
        </div>
        <div className="audit-filters__field">
          <label className="field__label" htmlFor="audit-actor">
            {t('audit.filter.actor')}
          </label>
          <TextInput
            id="audit-actor"
            value={draft.actor}
            onChange={(event) => setDraft({ ...draft, actor: event.target.value })}
            placeholder="admin"
          />
        </div>
        <div className="audit-filters__field">
          <label className="field__label" htmlFor="audit-action">
            {t('audit.filter.action')}
          </label>
          <TextInput
            id="audit-action"
            value={draft.action}
            onChange={(event) => setDraft({ ...draft, action: event.target.value })}
            placeholder="domain."
            mono
          />
        </div>
        <div className="audit-filters__actions">
          <Button type="submit" variant="primary" icon={<Icon name="search" size={14} />}>
            {t('audit.filter.apply')}
          </Button>
          <Button onClick={clearFilters} disabled={!hasFilters && !draft.q && !draft.actor && !draft.action}>
            {t('audit.filter.clear')}
          </Button>
        </div>
      </form>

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
          <Table caption="Audit events">
            <THead>
              <tr>
                <Th>{t('audit.col.action')}</Th>
                <Th>{t('audit.col.actor')}</Th>
                <Th>{t('audit.col.target')}</Th>
                <Th>{t('audit.col.ip')}</Th>
                <Th>{t('audit.col.time')}</Th>
              </tr>
            </THead>
            <TBody>
              {events.length === 0 ? (
                <TableMessageRow colSpan={5}>
                  <EmptyState
                    icon="audit"
                    title={loading ? 'Loading audit events…' : hasFilters ? t('audit.filter.none') : t('audit.empty')}
                    description="Every create, update and delete performed through the panel is logged here."
                  />
                </TableMessageRow>
              ) : (
                events.map((event) => (
                  <tr key={event.id}>
                    <Td>
                      <Badge tone={actionTone(event.action)}>{event.action}</Badge>
                    </Td>
                    <Td>
                      <span className="table__name">{event.actor}</span>
                    </Td>
                    <Td>
                      <span className="cell-mono">{event.target || '—'}</span>
                    </Td>
                    <Td>
                      <span className="cell-mono">{event.ip || '—'}</span>
                    </Td>
                    <Td>
                      <span className="cell-muted" title={formatDateTime(event.created_at)}>
                        {formatRelative(event.created_at)}
                      </span>
                    </Td>
                  </tr>
                ))
              )}
            </TBody>
          </Table>
        </div>
        <div className="pager">
          <span className="pager__info">{t('audit.filter.showing', { from, to, total })}</span>
          <div className="pager__actions">
            <Button size="sm" onClick={() => setOffset(Math.max(0, offset - limit))} disabled={!canPrev || loading}>
              {t('audit.filter.prev')}
            </Button>
            <Button size="sm" onClick={() => setOffset(offset + limit)} disabled={!canNext || loading}>
              {t('audit.filter.next')}
            </Button>
          </div>
        </div>
      </section>
    </>
  );
}
