import type { ReactNode } from 'react';

export type BadgeTone = 'neutral' | 'success' | 'warning' | 'danger' | 'info';

interface BadgeProps {
  tone?: BadgeTone;
  dot?: boolean;
  /** Animate the dot — used by the live telemetry indicator. */
  pulse?: boolean;
  children: ReactNode;
  title?: string;
}

export function Badge({ tone = 'neutral', dot = false, pulse = false, children, title }: BadgeProps) {
  return (
    <span className={`badge badge--${tone}`} title={title}>
      {dot ? <span className={`badge__dot${pulse ? ' badge__dot--pulse' : ''}`} aria-hidden="true" /> : null}
      {children}
    </span>
  );
}

/** Maps a domain/user status string onto a badge tone. */
export function statusTone(status: string | undefined | null): BadgeTone {
  const s = (status ?? '').toLowerCase();
  if (['active', 'ok', 'enabled', 'running', 'online'].includes(s)) return 'success';
  if (['pending', 'provisioning', 'degraded', 'warning'].includes(s)) return 'warning';
  if (['disabled', 'suspended', 'error', 'failed', 'stopped'].includes(s)) return 'danger';
  return 'neutral';
}
