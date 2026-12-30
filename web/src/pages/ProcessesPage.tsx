import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { endpoints, errorMessage } from '../api/client';
import type { HostInfo, Process } from '../api/types';
import { Badge, type BadgeTone } from '../components/Badge';
import { Button } from '../components/Button';
import { EmptyState } from '../components/EmptyState';
import { Icon } from '../components/Icon';
import { Table, TableMessageRow, TBody, Td, Th, THead } from '../components/Table';
import { formatBytes, formatPercent } from '../lib/format';
import { useI18n } from '../lib/i18n';

const REFRESH_MS = 5_000;
const SEARCH_DEBOUNCE_MS = 300;
const LIMIT = 100;

const SORTS: { value: SortKey; label: string }[] = [
  { value: 'cpu', label: 'Sort: CPU' },
  { value: 'mem', label: 'Sort: Memory' },
  { value: 'pid', label: 'Sort: PID' },
  { value: 'name', label: 'Sort: Name' },
];

const STATES: { value: string; label: string }[] = [
  { value: '', label: 'All states' },
  { value: 'R', label: 'R — running' },
  { value: 'S', label: 'S — sleeping' },
  { value: 'D', label: 'D — uninterruptible' },
  { value: 'Z', label: 'Z — zombie' },
  { value: 'T', label: 'T — stopped' },
];

type SortKey = 'cpu' | 'mem' | 'pid' | 'name';

function stateTone(state: string): BadgeTone {
  switch ((state ?? '').toUpperCase().charAt(0)) {
    case 'R':
      return 'success';
    case 'D':
      return 'warning';
    case 'Z':
      return 'danger';
    default:
      return 'neutral';
  }
}

function stateLabel(state: string): string {
  const code = (state ?? '').toUpperCase().charAt(0);
  switch (code) {
    case 'R':
      return 'running';
    case 'S':
      return 'sleeping';
    case 'D':
      return 'uninterruptible';
    case 'Z':
      return 'zombie';
    case 'T':
      return 'stopped';
    default:
      return state || 'unknown';
  }
}

export function ProcessesPage() {
  const { t } = useI18n();
  const [processes, setProcesses] = useState<Process[]>([]);
  const [total, setTotal] = useState(0);
  const [host, setHost] = useState<HostInfo | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [search, setSearch] = useState('');
  const [query, setQuery] = useState('');
  const [sort, setSort] = useState<SortKey>('cpu');
  const [state, setState] = useState('');

  const mounted = useRef(true);

  /* Debounce the search box down to the `q` query parameter. */
  useEffect(() => {
    const timer = window.setTimeout(() => setQuery(search.trim()), SEARCH_DEBOUNCE_MS);
    return () => window.clearTimeout(timer);
  }, [search]);

  const load = useCallback(
    async (signal?: AbortSignal, showSpinner = false) => {
      if (showSpinner) setLoading(true);
      try {
        const res = await endpoints.processes(
          { limit: LIMIT, sort, q: query || undefined, state: state || undefined },
          signal,
        );
        if (!mounted.current) return;
        setProcesses(res.items ?? []);
        setTotal(res.total ?? res.items?.length ?? 0);
        setHost(res.host ?? null);
        setError(null);
      } catch (err) {
        if (err instanceof DOMException && err.name === 'AbortError') return;
        if (!mounted.current) return;
        setError(errorMessage(err, 'Unable to load processes'));
      } finally {
        if (mounted.current) setLoading(false);
      }
    },
    [sort, query, state],
  );

  /* Refetch on filter changes, then poll every 5s while the tab is visible. */
  useEffect(() => {
    mounted.current = true;
    const controller = new AbortController();
    void load(controller.signal, true);

    const timer = window.setInterval(() => {
      if (document.visibilityState !== 'visible') return;
      void load(controller.signal);
    }, REFRESH_MS);

    const onVisible = () => {
      if (document.visibilityState === 'visible') void load(controller.signal);
    };
    document.addEventListener('visibilitychange', onVisible);

    return () => {
      mounted.current = false;
      controller.abort();
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', onVisible);
    };
  }, [load]);

  const summary = useMemo(() => {
    if (host) return `Showing ${processes.length} of ${total} process${total === 1 ? '' : 'es'} on ${host.hostname}.`;
    return `Showing ${processes.length} of ${total} process${total === 1 ? '' : 'es'}.`;
  }, [host, processes.length, total]);

  const filtering = query.length > 0 || state.length > 0;

  return (
    <>
      <div className="page-head">
        <div>
          <h1 className="page-head__title">{t('proc.title')}</h1>
          <p className="page-head__desc">{summary}</p>
        </div>
        <div className="page-head__actions">
          <div className="search">
            <span className="search__icon" aria-hidden="true">
              <Icon name="search" size={15} />
            </span>
            <label className="sr-only" htmlFor="process-search">
              Search processes
            </label>
            <input
              id="process-search"
              className="input"
              type="search"
              placeholder={t('proc.search')}
              value={search}
              onChange={(event) => setSearch(event.target.value)}
            />
          </div>
          <label className="sr-only" htmlFor="process-sort">
            Sort processes
          </label>
          <select
            id="process-sort"
            className="select select--sm"
            value={sort}
            onChange={(event) => setSort(event.target.value as SortKey)}
          >
            {SORTS.map((option) => (
              <option key={option.value} value={option.value}>
                {option.label}
              </option>
            ))}
          </select>
          <label className="sr-only" htmlFor="process-state">
            Filter by state
          </label>
          <select
            id="process-state"
            className="select select--sm"
            value={state}
            onChange={(event) => setState(event.target.value)}
          >
            {STATES.map((option) => (
              <option key={option.value || 'all'} value={option.value}>
                {option.label}
              </option>
            ))}
          </select>
          <Button icon={<Icon name="refresh" size={14} />} onClick={() => void load(undefined, true)} loading={loading}>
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
          <Table caption="Running processes">
            <THead>
              <tr>
                <Th className="cell-right">PID</Th>
                <Th>{t('proc.col.name')}</Th>
                <Th>{t('proc.col.user')}</Th>
                <Th>{t('proc.col.state')}</Th>
                <Th className="cell-right">Threads</Th>
                <Th>{t('proc.col.cpu')}</Th>
                <Th>{t('proc.col.mem')}</Th>
                <Th>{t('proc.col.cmd')}</Th>
              </tr>
            </THead>
            <TBody>
              {processes.length === 0 ? (
                <TableMessageRow colSpan={8}>
                  <EmptyState
                    icon="server"
                    title={loading ? 'Loading processes…' : filtering ? 'No matching processes' : 'No processes reported'}
                    description={
                      filtering
                        ? 'Try clearing the search box or widening the state filter.'
                        : 'The agent has not reported any processes from this host yet.'
                    }
                  />
                </TableMessageRow>
              ) : (
                processes.map((proc) => (
                  <tr key={proc.pid}>
                    <Td className="cell-right">
                      <span className="cell-mono">{proc.pid}</span>
                    </Td>
                    <Td>
                      <span className="table__name">{proc.name}</span>
                    </Td>
                    <Td>
                      <span className="cell-muted">{proc.user || '—'}</span>
                    </Td>
                    <Td>
                      <Badge tone={stateTone(proc.state)} title={stateLabel(proc.state)}>
                        {proc.state || '?'}
                      </Badge>
                    </Td>
                    <Td className="cell-right">
                      <span className="cell-mono">{proc.threads}</span>
                    </Td>
                    <Td>
                      <div className="proc-cpu">
                        <span className="proc-cpu__value">{formatPercent(proc.cpu_percent)}</span>
                        <span className="meter proc-cpu__meter" role="presentation">
                          <span
                            className={`meter__fill${proc.cpu_percent >= 90 ? ' is-crit' : proc.cpu_percent >= 75 ? ' is-warn' : ''}`}
                            style={{ width: `${Math.min(100, Math.max(0, proc.cpu_percent))}%` }}
                          />
                        </span>
                      </div>
                    </Td>
                    <Td>
                      <div className="proc-mem">
                        <span className="proc-mem__pct">{formatPercent(proc.mem_percent)}</span>
                        <span className="proc-mem__rss">{formatBytes(proc.rss_bytes)}</span>
                      </div>
                    </Td>
                    <Td>
                      <span className="cell-mono proc-cmd" title={proc.cmdline || proc.name}>
                        {proc.cmdline || proc.name}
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
