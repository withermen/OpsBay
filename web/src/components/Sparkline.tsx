interface SparklineProps {
  /** Values in draw order (oldest → newest). */
  data: number[];
  width?: number;
  height?: number;
  /** Fixed upper bound; when omitted the series max is used. */
  max?: number;
  min?: number;
  color?: string;
  /** Accessible description for screen readers. */
  label?: string;
  showArea?: boolean;
}

/**
 * Pure-SVG sparkline. No dependencies, no layout thrash — the viewBox scales
 * to whatever width the container gives it.
 */
export function Sparkline({
  data,
  width = 220,
  height = 44,
  max,
  min,
  color = 'var(--accent)',
  label,
  showArea = true,
}: SparklineProps) {
  const points = data.filter((n) => typeof n === 'number' && Number.isFinite(n));

  if (points.length === 0) {
    return (
      <svg
        className="stat__spark"
        viewBox={`0 0 ${width} ${height}`}
        width="100%"
        height={height}
        preserveAspectRatio="none"
        role="img"
        aria-label={label ?? 'No data yet'}
      >
        <line
          x1="0"
          y1={height - 2}
          x2={width}
          y2={height - 2}
          stroke="var(--border-strong)"
          strokeWidth="1"
          strokeDasharray="3 4"
        />
      </svg>
    );
  }

  const pad = 3;
  const innerW = width - pad * 2;
  const innerH = height - pad * 2;

  const rawMax = max !== undefined ? max : Math.max(...points);
  const rawMin = min !== undefined ? min : Math.min(...points);
  const span = rawMax - rawMin || 1;
  const lo = rawMin;
  const hi = rawMax + (max !== undefined ? 0 : span * 0.12);

  const toX = (i: number) => (points.length === 1 ? pad + innerW / 2 : pad + (i / (points.length - 1)) * innerW);
  const toY = (v: number) => {
    const clamped = Math.min(hi, Math.max(lo, v));
    const ratio = (clamped - lo) / (hi - lo || 1);
    return pad + innerH - ratio * innerH;
  };

  const coords = points.map((v, i) => `${toX(i).toFixed(2)},${toY(v).toFixed(2)}`);
  const linePath = `M ${coords.join(' L ')}`;
  const areaPath = `${linePath} L ${toX(points.length - 1).toFixed(2)},${(height - pad).toFixed(2)} L ${toX(0).toFixed(
    2,
  )},${(height - pad).toFixed(2)} Z`;

  const gradientId = `spark-${Math.abs(hashCode(label ?? 'spark'))}`;
  const last = points[points.length - 1];

  return (
    <svg
      className="stat__spark"
      viewBox={`0 0 ${width} ${height}`}
      width="100%"
      height={height}
      preserveAspectRatio="none"
      role="img"
      aria-label={label ?? `Sparkline, latest value ${last}`}
    >
      <defs>
        <linearGradient id={gradientId} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor={color} stopOpacity="0.28" />
          <stop offset="100%" stopColor={color} stopOpacity="0" />
        </linearGradient>
      </defs>
      {showArea ? <path d={areaPath} fill={`url(#${gradientId})`} stroke="none" /> : null}
      <path d={linePath} fill="none" stroke={color} strokeWidth="1.6" strokeLinejoin="round" strokeLinecap="round" />
      <circle cx={toX(points.length - 1)} cy={toY(last)} r="2.2" fill={color} />
    </svg>
  );
}

function hashCode(input: string): number {
  let hash = 0;
  for (let i = 0; i < input.length; i += 1) {
    hash = (hash << 5) - hash + input.charCodeAt(i);
    hash |= 0;
  }
  return hash;
}
