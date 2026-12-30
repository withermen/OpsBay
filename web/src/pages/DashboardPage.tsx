import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { endpoints, errorMessage } from '../api/client';
import type { Overview } from '../api/types';
import { Badge } from '../components/Badge';
import { Button } from '../components/Button';
import { EmptyState } from '../components/EmptyState';
import { Icon } from '../components/Icon';
import { LiveChart } from '../components/LiveChart';
import { StatCard } from '../components/StatCard';
import { formatBytes, formatPercent, formatRelative, formatUptime, ratio } from '../lib/format';
import { useMetricsSocket } from '../lib/useMetricsSocket';
import { useI18n } from '../lib/i18n';

/** The overview payload (host, counts, recent audit) refreshes slowly. */
const OVERVIEW_MS = 30_000;

export function DashboardPage() {
  const { t } = useI18n();
  const [overview, setOverview] = useState<Overview | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [lastUpdated, setLastUpdated] = useState<Date | null>(null);
  const mounted = useRef(true);

  const { connected, host: socketHost, metrics: socketMetrics, history, error: socketError } = useMetricsSocket();

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const ov = await endpoints.overview(signal);
      if (!mounted.current) return;
      setOverview(ov);
      setError(null);
      setLastUpdated(new Date());
    } catch (err) {
      if (err instanceof DOMException && err.name === 'AbortError') return;
      if (!mounted.current) return;
      setError(errorMessage(err, 'Unable to load overview'));
    } finally {
      if (mounted.current) setLoading(false);
    }
  }, []);

  /* Initial load + slow background refresh of host/counts/audit. */
  useEffect(() => {
    mounted.current = true;
    const controller = new AbortController();

    void load(controller.signal);
    const timer = window.setInterval(() => {
      void load(controller.signal);
    }, OVERVIEW_MS);

    return () => {
      mounted.current = false;
      controller.abort();
      window.clearInterval(timer);
    };
  }, [load]);

  /* Re-sync the overview whenever the live socket comes back up. */
  const wasConnected = useRef(false);
  useEffect(() => {
    if (connected && !wasConnected.current) {
      wasConnected.current = true;
      void load();
      return;
    }
    if (!connected) wasConnected.current = false;
  }, [connected, load]);

  const series = useMemo(() => {
    const cpu = history.map((m) => m.cpu_percent);
    const mem = history.map((m) => ratio(m.mem_used_bytes, m.mem_total_bytes));
    const disk = history.map((m) => ratio(m.disk_used_bytes, m.disk_total_bytes));
    return { cpu, mem, disk };
  }, [history]);

  /* Live socket wins; the REST overview is the fallback before the first frame. */
  const metrics = socketMetrics ?? overview?.metrics ?? null;
  const host = socketHost ?? overview?.host ?? null;

  const memPct = ratio(metrics?.mem_used_bytes, metrics?.mem_total_bytes);
  const diskPct = ratio(metrics?.disk_used_bytes, metrics?.disk_total_bytes);
  const banner = error ?? socketError;

  return (
    <>
      <div className="page-head">
        <div>
          <h1 className="page-head__title">{t('title.dashboard')}</h1>
          <p className="page-head__desc">
            {host ? (
              <>
                <span className="mono">{host.hostname}</span> · {host.os} · kernel{' '}
                <span className="mono">{host.kernel}</span>
              </>
            ) : (
              'Live host telemetry streamed over a WebSocket.'
            )}
          </p>
        </div>
        <div className="page-head__actions">
          {lastUpdated ? (
            <span className="card__hint">Updated {lastUpdated.toLocaleTimeString()}</span>
          ) : null}
          <Badge
            tone={connected ? 'success' : 'warning'}
            dot
            pulse={connected}
            title={
            connected ? 'Receiving live samples every ~5 seconds' : 'Attempting to reconnect to the metrics socket'
          }>
            {connected ? 'live' : 'reconnecting'}
          </Badge>
          <Button icon={<Icon name="refresh" size={14} />} onClick={() => void load()} loading={loading}>
            Refresh
          </Button>
        </div>
      </div>

      {banner ? (
        <div className="alert" role="alert" style={{ marginBottom: 14 }}>
          <span className="alert__icon" aria-hidden="true">
            <Icon name="alert" size={15} />
          </span>
          <span>{banner}</span>
        </div>
      ) : null}

      <div className="grid grid--stats" style={{ marginBottom: 14 }}>
        <StatCard
          label="CPU"
          icon="cpu"
          loading={loading && !overview && !metrics}
          value={formatPercent(metrics?.cpu_percent)}
          meta={host ? `load ${host.load_avg.map((n) => n.toFixed(2)).join(' · ')}` : '—'}
          series={series.cpu}
          sparkMax={100}
          meter={metrics?.cpu_percent}
        />
        <StatCard
          label="Memory"
          icon="memory"
          loading={loading && !overview && !metrics}
          value={formatBytes(metrics?.mem_used_bytes)}
          unit={metrics ? `/ ${formatBytes(metrics.mem_total_bytes)}` : undefined}
          meta={`${memPct.toFixed(1)}% of ${formatBytes(metrics?.mem_total_bytes)}`}
          series={series.mem}
          sparkMax={100}
          meter={memPct}
        />
        <StatCard
          label="Disk"
          icon="disk"
          loading={loading && !overview && !metrics}
          value={formatBytes(metrics?.disk_used_bytes)}
          unit={metrics ? `/ ${formatBytes(metrics.disk_total_bytes)}` : undefined}
          meta={`${diskPct.toFixed(1)}% of ${formatBytes(metrics?.disk_total_bytes)}`}
          series={series.disk}
          sparkMax={100}
          meter={diskPct}
        />
        <StatCard
          label="Domains"
          icon="globe"
          loading={loading && !overview}
          value={overview ? overview.counts.domains : '—'}
          meta={
            overview
              ? `${overview.counts.users} user${overview.counts.users === 1 ? '' : 's'} · ${overview.counts.audit_events} audit events`
              : '—'
          }
          series={series.cpu.map(() => 1)}
          sparkMax={2}
          sparkColor="var(--success)"
        />
      </div>

      <section className="card" aria-labelledby="live-telemetry-title" style={{ marginBottom: 14 }}>
        <div className="card__head">
          <h2 className="card__title" id="live-telemetry-title">
            Live telemetry
          </h2>
          <span className="card__hint">
            {history.length} sample{history.length === 1 ? '' : 's'} in the last window
          </span>
        </div>
        <div className="card__body">
          <div className="live-charts">
            <LiveChart
              label="CPU %"
              series={series.cpu}
              max={100}
              color="var(--accent)"
              format={(value) => formatPercent(value)}
            />
            <LiveChart
              label="Memory %"
              series={series.mem}
              max={100}
              color="var(--info)"
              format={(value) => formatPercent(value)}
            />
            <LiveChart
              label="Disk %"
              series={series.disk}
              max={100}
              color="var(--warning)"
              format={(value) => formatPercent(value)}
            />
          </div>
        </div>
      </section>

      <div className="grid grid--split">
        <section className="card" aria-labelledby="host-info-title">
          <div className="card__head">
            <h2 className="card__title" id="host-info-title">
              Host information
            </h2>
            <Badge tone={host ? 'success' : 'neutral'} dot>
              {host ? 'online' : 'unknown'}
            </Badge>
          </div>
          <div className="card__body">
            <div className="kv">
              <span className="kv__k">Hostname</span>
              <span className="kv__v">{host?.hostname ?? '—'}</span>
              <span className="kv__k">OS</span>
              <span className="kv__v">{host?.os ?? '—'}</span>
              <span className="kv__k">Kernel</span>
              <span className="kv__v">{host?.kernel ?? '—'}</span>
              <span className="kv__k">Uptime</span>
              <span className="kv__v">{formatUptime(host?.uptime_seconds)}</span>
              <span className="kv__k">Load avg</span>
              <span className="kv__v">
                {host && host.load_avg.length > 0
                  ? host.load_avg.map((n) => n.toFixed(2)).join('  ')
                  : '—'}
              </span>
              <span className="kv__k">Net RX / TX</span>
              <span className="kv__v">
                {metrics ? `${formatBytes(metrics.net_rx_bytes)} / ${formatBytes(metrics.net_tx_bytes)}` : '—'}
              </span>
              <span className="kv__k">Sampled</span>
              <span className="kv__v">{metrics ? formatRelative(metrics.timestamp) : '—'}</span>
            </div>
          </div>
        </section>

        <section className="card" aria-labelledby="recent-audit-title">
          <div className="card__head">
            <h2 className="card__title" id="recent-audit-title">
              Recent activity
            </h2>
            <span className="card__hint">{overview?.recent_audit.length ?? 0} events</span>
          </div>
          <div className="card__body card__body--flush">
            {overview && overview.recent_audit.length > 0 ? (
              <ul className="list" style={{ listStyle: 'none', margin: 0, padding: 0 }}>
                {overview.recent_audit.slice(0, 8).map((event) => (
                  <li className="list__row" key={event.id}>
                    <span className="avatar" aria-hidden="true">
                      {event.actor.slice(0, 2).toUpperCase()}
                    </span>
                    <span className="list__main">
                      <span className="list__title mono">{event.action}</span>
                      <span className="list__sub">
                        {event.actor} → {event.target} · {event.ip}
                      </span>
                    </span>
                    <span className="cell-muted">{formatRelative(event.created_at)}</span>
                  </li>
                ))}
              </ul>
            ) : (
              <EmptyState
                icon="audit"
                title={loading ? 'Loading activity…' : 'No audit events yet'}
                description="Actions taken in the panel will show up here."
              />
            )}
          </div>
        </section>
      </div>
    </>
  );
}
