import { useEffect, useId, useState } from 'react';

export default function RadialGauge({ value = 0, max = 1, size = 96, stroke = 9, tone = 'blue', label, children }) {
  const raw = Number(value) || 0;
  const ratio = Math.min(1, Math.max(0, raw / (Number(max) || 1)));
  const [shown, setShown] = useState(0);
  const gradId = `gauge-${useId().replace(/[^a-zA-Z0-9]/g, '')}`;

  useEffect(() => {
    const frame = requestAnimationFrame(() => setShown(ratio));
    return () => cancelAnimationFrame(frame);
  }, [ratio]);

  const radius = (size - stroke) / 2;
  const circumference = 2 * Math.PI * radius;
  const center = size / 2;

  return (
    <div className={`gauge tone-${tone}`} style={{ width: size, height: size }} role="img" aria-label={label}>
      <svg viewBox={`0 0 ${size} ${size}`} aria-hidden="true">
        <defs>
          <linearGradient id={gradId} x1="0%" y1="0%" x2="100%" y2="100%">
            <stop offset="0%" className="gauge-stop-start" />
            <stop offset="100%" className="gauge-stop-end" />
          </linearGradient>
        </defs>
        <circle className="gauge-track" cx={center} cy={center} r={radius} strokeWidth={stroke} fill="none" />
        <circle
          className="gauge-value"
          cx={center}
          cy={center}
          r={radius}
          strokeWidth={stroke}
          fill="none"
          stroke={`url(#${gradId})`}
          strokeLinecap={shown > 0 ? 'round' : 'butt'}
          strokeDasharray={circumference}
          strokeDashoffset={circumference * (1 - shown)}
          transform={`rotate(-90 ${center} ${center})`}
        />
      </svg>
      <div className="gauge-center">{children}</div>
    </div>
  );
}
