import { useCallback, useEffect, useState } from 'react';
import { endpoints, errorMessage } from '../api/client';
import type { AuditEvent } from '../api/types';
import { Badge } from '../components/Badge';
import { Button } from '../components/Button';
import { EmptyState } from '../components/EmptyState';
import { Icon } from '../components/Icon';
import { Table, TBody, Td, Th, THead, TableMessageRow } from '../components/Table';
import { formatDateTime, formatRelative } from '../lib/format';
import { useI18n } from '../lib/i18n';

const LIMITS = [25, 50, 100];

function actionTone(action: string): 'success' | 'danger' | 'info' | 'warning' | 'neutral' {
  if (action.includes('create')) return 'success';
  if (action.includes('delete')) return 'danger';
  if (action.includes('update') || action.includes('patch')) return 'info';
  if (action.includes('login') || action.includes('logout')) return 'warning';
  return 'neutral';
}

export function AuditPage() {
  const { t } = useI18n();
  const [events, setEvents] = useState<AuditEvent[]>([]);
  const [total, setTotal] = useState(0);
  const [limit, setLimit] = useState(50);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async (nextLimit: number, signal?: AbortSignal) => {
    setLoading(true);
    try {
      const res = await endpoints.audit(nextLimit, signal);
      setEvents(res.items ?? []);
      setTotal(res.total ?? res.items?.length ?? 0);
      setError(null);
    } catch (err) {
      if (err instanceof DOMException && err.name === 'AbortError') return;
      setError(errorMessage(err, 'Unable to load audit events'));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void load(limit, controller.signal);
    return () => controller.abort();
  }, [limit, load]);

  return (
    <>
      <div className="page-head">
        <div>
          <h1 className="page-head__title">{t('audit.title')}</h1>
          <p className="page-head__desc">
            Showing {events.length} of {total} recorded event{total === 1 ? '' : 's'}, newest first.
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
            onChange={(event) => setLimit(Number(event.target.value))}
          >
            {LIMITS.map((value) => (
              <option key={value} value={value}>
                Last {value}
              </option>
            ))}
          </select>
          <Button icon={<Icon name="refresh" size={14} />} onClick={() => void load(limit)} loading={loading}>
            Refresh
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
                    title={loading ? 'Loading audit events…' : 'No audit events recorded'}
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
      </section>
    </>
  );
}
