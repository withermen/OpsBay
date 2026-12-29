import { useEffect, useId, useMemo, useRef, useState } from 'react';

interface LiveChartProps {
  /** Samples in draw order (oldest → newest). */
  series: number[];
  /** Fixed upper bound of the y-axis. Defaults to 100 (percent charts). */
  max?: number;
  /** Any CSS colour; defaults to the theme accent. */
  color?: string;
  /** Accessible name + visible caption. */
  label?: string;
  /** Plot height in px (the chart fills the available width). */
  height?: number;
  /** Formats the current-value readout; defaults to one decimal. */
  format?: (value: number) => string;
}

const PAD_LEFT = 34;
const PAD_RIGHT = 10;
const PAD_TOP = 10;
const PAD_BOTTOM = 12;
const GRID_STEPS = [0, 0.25, 0.5, 0.75, 1];
const FALLBACK_WIDTH = 640;

/**
 * Dependency-free SVG area/line chart for streaming telemetry. Measures its
 * container with a ResizeObserver so strokes and the last-value dot are never
 * distorted by a non-uniform viewBox scale.
 */
export function LiveChart({
  series,
  max = 100,
  color = 'var(--accent)',
  label,
  height = 150,
  format,
}: LiveChartProps) {
  /* `useId()` yields `:r0:`-style ids; strip colons so `url(#id)` stays valid. */
  const gradientId = `live-chart-${useId().replace(/:/g, '')}`;
  const wrapRef = useRef<HTMLDivElement | null>(null);
  const [measured, setMeasured] = useState(0);

  useEffect(() => {
    const node = wrapRef.current;
    if (!node) return;
    const measure = () => setMeasured(Math.round(node.getBoundingClientRect().width));
    measure();
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(measure);
    observer.observe(node);
    return () => observer.disconnect();
  }, []);

  const points = useMemo(
    () => series.filter((value) => typeof value === 'number' && Number.isFinite(value)),
    [series],
  );

  const width = Math.max(160, measured || FALLBACK_WIDTH);
  const innerW = Math.max(1, width - PAD_LEFT - PAD_RIGHT);
  const innerH = Math.max(1, height - PAD_TOP - PAD_BOTTOM);
  const ceiling = max > 0 ? max : 100;
  const baseline = PAD_TOP + innerH;

  const toX = (index: number) =>
    points.length <= 1 ? PAD_LEFT + innerW / 2 : PAD_LEFT + (index / (points.length - 1)) * innerW;
  const toY = (value: number) => {
    const clamped = Math.min(ceiling, Math.max(0, value));
    return baseline - (clamped / ceiling) * innerH;
  };

  /* Quadratic smoothing through segment midpoints — no overshoot. */
  const { linePath, areaPath } = useMemo(() => {
    if (points.length === 0) return { linePath: '', areaPath: '' };
    const coords = points.map((value, index) => ({ x: toX(index), y: toY(value) }));
    if (coords.length === 1) {
      const only = coords[0];
      const line = `M ${only.x.toFixed(2)} ${only.y.toFixed(2)}`;
      return {
        linePath: line,
        areaPath: `${line} L ${only.x.toFixed(2)} ${baseline.toFixed(2)} Z`,
      };
    }
    let line = `M ${coords[0].x.toFixed(2)} ${coords[0].y.toFixed(2)}`;
    for (let i = 1; i < coords.length; i += 1) {
      const prev = coords[i - 1];
      const curr = coords[i];
      const midX = (prev.x + curr.x) / 2;
      line += ` Q ${prev.x.toFixed(2)} ${prev.y.toFixed(2)} ${midX.toFixed(2)} ${((prev.y + curr.y) / 2).toFixed(2)}`;
      line += ` Q ${curr.x.toFixed(2)} ${curr.y.toFixed(2)} ${curr.x.toFixed(2)} ${curr.y.toFixed(2)}`;
    }
    const first = coords[0];
    const last = coords[coords.length - 1];
    const area = `${line} L ${last.x.toFixed(2)} ${baseline.toFixed(2)} L ${first.x.toFixed(2)} ${baseline.toFixed(
      2,
    )} Z`;
    return { linePath: line, areaPath: area };
  }, [points, innerW, innerH, ceiling, baseline]);

  const last = points.length > 0 ? points[points.length - 1] : null;
  const lastX = points.length > 0 ? toX(points.length - 1) : 0;
  const lastY = last !== null ? toY(last) : 0;
  const readout = last === null ? '—' : format ? format(last) : last.toFixed(1);
  const ariaLabel = label ? `${label}, current value ${readout}` : `Live chart, current value ${readout}`;

  return (
    <figure className="live-chart">
      <figcaption className="live-chart__head">
        {label ? <span className="live-chart__label">{label}</span> : <span />}
        <span className="live-chart__value" style={{ color }}>
          {readout}
        </span>
      </figcaption>

      <div className="live-chart__plot" ref={wrapRef}>
        <svg
          className="live-chart__svg"
          width={width}
          height={height}
          viewBox={`0 0 ${width} ${height}`}
          role="img"
          aria-label={ariaLabel}
        >
          <defs>
            <linearGradient id={gradientId} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor={color} stopOpacity="0.34" />
              <stop offset="100%" stopColor={color} stopOpacity="0" />
            </linearGradient>
          </defs>

          {GRID_STEPS.map((step) => {
            const y = baseline - step * innerH;
            return (
              <g key={step}>
                <line
                  className="live-chart__grid"
                  x1={PAD_LEFT}
                  y1={y}
                  x2={PAD_LEFT + innerW}
                  y2={y}
                  strokeWidth="1"
                  strokeDasharray={step === 0 ? undefined : '3 5'}
                />
                <text className="live-chart__axis" x={PAD_LEFT - 8} y={y + 3.5} textAnchor="end">
                  {Math.round(step * ceiling)}
                </text>
              </g>
            );
          })}

          {points.length === 0 ? (
            <text className="live-chart__empty" x={PAD_LEFT + innerW / 2} y={PAD_TOP + innerH / 2} textAnchor="middle">
              Waiting for samples…
            </text>
          ) : (
            <>
              <path d={areaPath} fill={`url(#${gradientId})`} stroke="none" />
              <path
                className="live-chart__line"
                d={linePath}
                fill="none"
                stroke={color}
                strokeWidth="1.8"
                strokeLinecap="round"
                strokeLinejoin="round"
              />
              {points.length === 1 ? (
                <line
                  className="live-chart__grid"
                  x1={lastX}
                  y1={lastY}
                  x2={lastX}
                  y2={baseline}
                  strokeWidth="1"
                  strokeDasharray="2 4"
                />
              ) : null}
              <circle cx={lastX} cy={lastY} r="6" fill={color} opacity="0.18" />
              <circle className="live-chart__dot" cx={lastX} cy={lastY} r="3" fill={color} />
            </>
          )}
        </svg>
      </div>
    </figure>
  );
}
