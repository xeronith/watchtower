import { useEffect, useId, useState } from 'react';

const START_ANGLE = 135;
const SWEEP_ANGLE = 270;
const TICK_STEPS = 27;

function polar(cx, cy, radius, angleDeg) {
  const angle = (angleDeg * Math.PI) / 180;
  return { x: cx + radius * Math.cos(angle), y: cy + radius * Math.sin(angle) };
}

function arcPath(cx, cy, radius, startAngle, sweepAngle) {
  const start = polar(cx, cy, radius, startAngle);
  const end = polar(cx, cy, radius, startAngle + sweepAngle);
  const largeArc = sweepAngle > 180 ? 1 : 0;
  return `M ${start.x} ${start.y} A ${radius} ${radius} 0 ${largeArc} 1 ${end.x} ${end.y}`;
}

export default function RadialGauge({ value = 0, max = 1, size = 112, stroke = 8, tone = 'blue', label, children }) {
  const raw = Number(value) || 0;
  const ratio = Math.min(1, Math.max(0, raw / (Number(max) || 1)));
  const [shown, setShown] = useState(0);
  const gradId = `gauge-${useId().replace(/[^a-zA-Z0-9]/g, '')}`;

  useEffect(() => {
    const frame = requestAnimationFrame(() => setShown(ratio));
    return () => cancelAnimationFrame(frame);
  }, [ratio]);

  const center = size / 2;
  const outerRadius = center - 1;
  const radius = center - 13;
  const trackPath = arcPath(center, center, radius, START_ANGLE, SWEEP_ANGLE);
  const knobStart = polar(center, center, radius, START_ANGLE);

  const ticks = [];
  for (let index = 0; index <= TICK_STEPS; index += 1) {
    const angle = START_ANGLE + (index / TICK_STEPS) * SWEEP_ANGLE;
    const major = index % 3 === 0;
    const outer = polar(center, center, outerRadius, angle);
    const inner = polar(center, center, outerRadius - (major ? 5 : 2.5), angle);
    ticks.push(
      <line
        key={index}
        className={`gauge-tick ${major ? 'major' : ''}`.trim()}
        x1={outer.x}
        y1={outer.y}
        x2={inner.x}
        y2={inner.y}
      />,
    );
  }

  return (
    <div className={`gauge tone-${tone}`} style={{ width: size, height: size }} role="img" aria-label={label}>
      <svg viewBox={`0 0 ${size} ${size}`} aria-hidden="true">
        <defs>
          <linearGradient id={gradId} x1="0%" y1="0%" x2="100%" y2="100%">
            <stop offset="0%" className="gauge-stop-start" />
            <stop offset="100%" className="gauge-stop-end" />
          </linearGradient>
        </defs>
        <g className="gauge-ticks">{ticks}</g>
        <path className="gauge-track" d={trackPath} strokeWidth={stroke} fill="none" strokeLinecap="round" />
        <path
          className="gauge-value"
          d={trackPath}
          strokeWidth={stroke}
          fill="none"
          stroke={`url(#${gradId})`}
          strokeLinecap={shown > 0.0005 ? 'round' : 'butt'}
          pathLength="1"
          strokeDasharray="1"
          strokeDashoffset={1 - shown}
        />
        <g
          className="gauge-knob-rotor"
          style={{
            transform: `rotate(${shown * SWEEP_ANGLE}deg)`,
            transformOrigin: `${center}px ${center}px`,
          }}
        >
          <circle className="gauge-knob" cx={knobStart.x} cy={knobStart.y} r={stroke / 2 + 1.5} />
        </g>
      </svg>
      <div className="gauge-center">{children}</div>
    </div>
  );
}
