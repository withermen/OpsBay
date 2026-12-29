import type { ReactNode } from 'react';
import { Icon, type IconName } from './Icon';
import { Sparkline } from './Sparkline';

interface StatCardProps {
  label: string;
  value: ReactNode;
  /** Small unit rendered after the value, e.g. "%" or "GB". */
  unit?: string;
  meta?: ReactNode;
  icon?: IconName;
  /** Sparkline series (oldest → newest). */
  series?: number[];
  sparkMax?: number;
  sparkColor?: string;
  /** 0–100; renders a meter bar under the value. */
  meter?: number;
  loading?: boolean;
}

export function StatCard({
  label,
  value,
  unit,
  meta,
  icon,
  series,
  sparkMax,
  sparkColor,
  meter,
  loading = false,
}: StatCardProps) {
  return (
    <article className="stat" aria-busy={loading}>
      <header className="stat__head">
        <span className="stat__label">{label}</span>
        {icon ? (
          <span className="stat__icon" aria-hidden="true">
            <Icon name={icon} size={14} />
          </span>
        ) : null}
      </header>

      {loading ? (
        <div className="skeleton" style={{ height: 26, width: '60%' }} />
      ) : (
        <p className="stat__value">
          {value}
          {unit ? <small>{unit}</small> : null}
        </p>
      )}

      {typeof meter === 'number' ? (
        <div className="meter" role="presentation">
          <div
            className={`meter__fill${meter >= 90 ? ' is-crit' : meter >= 75 ? ' is-warn' : ''}`}
            style={{ width: `${Math.min(100, Math.max(0, meter))}%` }}
          />
        </div>
      ) : null}

      {meta ? <p className="stat__meta">{meta}</p> : null}

      {series ? (
        <Sparkline data={series} max={sparkMax} color={sparkColor} label={`${label} trend`} height={40} />
      ) : null}
    </article>
  );
}
