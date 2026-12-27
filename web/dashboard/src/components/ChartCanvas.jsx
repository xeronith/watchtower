import { useEffect, useRef } from 'react';
import Chart from 'chart.js/auto';

export default function ChartCanvas({ type = 'line', data, options, height = 240, ariaLabel = 'Chart' }) {
  const canvasRef = useRef(null);

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas || !data) return undefined;

    // A fresh Chart per data/options identity; animation is disabled so the
    // five-second poll redraws without a distracting sweep.
    const chart = new Chart(canvas, {
      type,
      data,
      options: {
        responsive: true,
        maintainAspectRatio: false,
        animation: false,
        ...options,
      },
    });
    return () => chart.destroy();
  }, [type, data, options]);

  return (
    <div className="chart-box" style={{ height }}>
      <canvas ref={canvasRef} role="img" aria-label={ariaLabel} />
    </div>
  );
}
