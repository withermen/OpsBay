import { useEffect, useRef, useState } from 'react';
import { API_PREFIX, getToken, websocketUrl } from '../api/client';
import type { HostInfo, Metrics, MetricsSocketMessage } from '../api/types';

/** How many samples of history we keep in memory. */
const MAX_HISTORY = 60;
/** Keep-alive ping cadence — the server answers with `{"type":"pong"}`. */
const PING_MS = 25_000;
const BACKOFF_START_MS = 1_000;
const BACKOFF_MAX_MS = 15_000;

export interface MetricsSocketState {
  connected: boolean;
  host: HostInfo | null;
  metrics: Metrics | null;
  history: Metrics[];
  error: string | null;
}

/** Narrow an arbitrary parsed JSON payload onto the agreed wire contract. */
function parseMessage(raw: string): MetricsSocketMessage | null {
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return null;
  }
  if (!parsed || typeof parsed !== 'object') return null;
  const message = parsed as { type?: unknown; data?: unknown };
  if (typeof message.type !== 'string') return null;
  if (message.type === 'pong') return { type: 'pong' };
  if (message.type === 'metrics' && message.data && typeof message.data === 'object') {
    return { type: 'metrics', data: message.data as Metrics };
  }
  if (message.type === 'snapshot' && message.data && typeof message.data === 'object') {
    const data = message.data as { host?: HostInfo; metrics?: Metrics; history?: Metrics[] };
    return {
      type: 'snapshot',
      data: {
        host: data.host as HostInfo,
        metrics: data.metrics as Metrics,
        history: Array.isArray(data.history) ? data.history : [],
      },
    };
  }
  return null;
}

/**
 * Live host telemetry over `/api/v1/ws/metrics`.
 *
 * Safe under React 18 StrictMode double-mount: every timer, socket and
 * reconnect attempt is tracked in refs and torn down by the effect cleanup, and
 * a torn-down socket's late events are ignored via the `disposed` flag.
 */
export function useMetricsSocket(): MetricsSocketState {
  const [connected, setConnected] = useState(false);
  const [host, setHost] = useState<HostInfo | null>(null);
  const [metrics, setMetrics] = useState<Metrics | null>(null);
  const [history, setHistory] = useState<Metrics[]>([]);
  const [error, setError] = useState<string | null>(null);

  const socketRef = useRef<WebSocket | null>(null);
  const pingRef = useRef<number | null>(null);
  const retryRef = useRef<number | null>(null);
  const attemptRef = useRef(0);

  useEffect(() => {
    let disposed = false;

    const clearTimers = () => {
      if (pingRef.current !== null) {
        window.clearInterval(pingRef.current);
        pingRef.current = null;
      }
      if (retryRef.current !== null) {
        window.clearTimeout(retryRef.current);
        retryRef.current = null;
      }
    };

    const scheduleReconnect = () => {
      if (disposed || retryRef.current !== null) return;
      const delay = Math.min(BACKOFF_MAX_MS, BACKOFF_START_MS * 2 ** attemptRef.current);
      attemptRef.current += 1;
      retryRef.current = window.setTimeout(() => {
        retryRef.current = null;
        connect();
      }, delay);
    };

    const connect = () => {
      if (disposed) return;
      const token = getToken();
      if (!token) {
        setConnected(false);
        setError('Not signed in — live telemetry is unavailable.');
        return;
      }

      let socket: WebSocket;
      try {
        socket = new WebSocket(websocketUrl(`${API_PREFIX}/ws/metrics`, { token }));
      } catch {
        setConnected(false);
        setError('Unable to open the live telemetry socket.');
        scheduleReconnect();
        return;
      }
      socketRef.current = socket;

      socket.onopen = () => {
        if (disposed || socketRef.current !== socket) return;
        attemptRef.current = 0;
        setConnected(true);
        setError(null);
        if (pingRef.current !== null) window.clearInterval(pingRef.current);
        pingRef.current = window.setInterval(() => {
          if (socket.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: 'ping' }));
        }, PING_MS);
      };

      socket.onmessage = (event: MessageEvent<string>) => {
        if (disposed || socketRef.current !== socket) return;
        if (typeof event.data !== 'string') return;
        const message = parseMessage(event.data);
        if (!message) return;

        if (message.type === 'snapshot') {
          const { host: snapshotHost, metrics: snapshotMetrics, history: snapshotHistory } = message.data;
          if (snapshotHost) setHost(snapshotHost);
          if (snapshotMetrics) setMetrics(snapshotMetrics);
          setHistory(snapshotHistory.slice(-MAX_HISTORY));
          return;
        }
        if (message.type === 'metrics') {
          const sample = message.data;
          setMetrics(sample);
          setHistory((prev) => [...prev, sample].slice(-MAX_HISTORY));
        }
      };

      socket.onerror = () => {
        if (disposed || socketRef.current !== socket) return;
        setError('Live telemetry connection error.');
      };

      socket.onclose = () => {
        if (socketRef.current === socket) socketRef.current = null;
        if (disposed) return;
        setConnected(false);
        if (pingRef.current !== null) {
          window.clearInterval(pingRef.current);
          pingRef.current = null;
        }
        scheduleReconnect();
      };
    };

    connect();

    return () => {
      disposed = true;
      clearTimers();
      const socket = socketRef.current;
      socketRef.current = null;
      if (socket) {
        socket.onopen = null;
        socket.onmessage = null;
        socket.onerror = null;
        socket.onclose = null;
        try {
          socket.close();
        } catch {
          /* already closing */
        }
      }
    };
  }, []);

  return { connected, host, metrics, history, error };
}
