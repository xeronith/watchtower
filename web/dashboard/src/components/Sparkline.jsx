import { useId } from 'react';

function clamp(value, min, max) {
  return Math.min(max, Math.max(min, value));
}

function smoothPath(points) {
  if (points.length === 0) return '';
  if (points.length === 1) return `M ${points[0].x} ${points[0].y}`;

  let d = `M ${points[0].x} ${points[0].y}`;
  for (let i = 0; i < points.length - 1; i += 1) {
    const p0 = points[i - 1] || points[i];
    const p1 = points[i];
    const p2 = points[i + 1];
    const p3 = points[i + 2] || p2;
    const t = 1 / 6;
    const c1x = p1.x + (p2.x - p0.x) * t;
    const c1y = clamp(p1.y + (p2.y - p0.y) * t, 1, 39);
    const c2x = p2.x - (p3.x - p1.x) * t;
    const c2y = clamp(p2.y - (p3.y - p1.y) * t, 1, 39);
    d += ` C ${c1x} ${c1y}, ${c2x} ${c2y}, ${p2.x} ${p2.y}`;
  }
  return d;
}

export default function Sparkline({ values = [], tone = 'blue', height = 44, label }) {
  const gradId = `spark-${useId().replace(/[^a-zA-Z0-9]/g, '')}`;
  const nums = values.map((value) => Number(value) || 0);
  if (nums.length < 2) return null;

  const width = 100;
  const h = 40;
  const padY = 4;
  const min = Math.min(...nums);
  const max = Math.max(...nums);
  const span = max - min || 1;
  const points = nums.map((value, index) => ({
    x: 1 + (index / (nums.length - 1)) * (width - 2),
    y: padY + (1 - (value - min) / span) * (h - padY * 2),
  }));
  const line = smoothPath(points);
  const last = points[points.length - 1];
  const area = `${line} L ${last.x} ${h} L ${points[0].x} ${h} Z`;

  return (
    <svg
      className={`sparkline tone-${tone}`}
      viewBox={`0 0 ${width} ${h}`}
      preserveAspectRatio="none"
      style={{ height }}
      role={label ? 'img' : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : 'true'}
    >
      <defs>
        <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" className="sparkline-stop-top" />
          <stop offset="100%" className="sparkline-stop-bottom" />
        </linearGradient>
      </defs>
      <path d={area} fill={`url(#${gradId})`} className="sparkline-area" />
      <path d={line} fill="none" className="sparkline-line" vectorEffect="non-scaling-stroke" />
    </svg>
  );
}
