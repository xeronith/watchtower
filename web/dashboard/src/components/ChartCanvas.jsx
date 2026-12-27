import { useEffect, useRef } from 'react';
import Chart from 'chart.js/auto';

export default function ChartCanvas({ type = 'line', data, options, plugins = [], height = 240, ariaLabel = 'Chart' }) {
  const canvasRef = useRef(null);
  const chartRef = useRef(null);

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas || !data) return;

    const reducedMotion =
      typeof window !== 'undefined' && window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
    const mergedOptions = {
      responsive: true,
      maintainAspectRatio: false,
      animation: reducedMotion ? false : { duration: 650, easing: 'easeOutQuart' },
      ...options,
    };

    // Update in place on the five-second poll so the initial sweep animates
    // once and subsequent refreshes are calm.
    if (chartRef.current && chartRef.current.config.type === type) {
      chartRef.current.data = data;
      chartRef.current.options = mergedOptions;
      chartRef.current.update('none');
      return;
    }

    chartRef.current?.destroy();
    chartRef.current = new Chart(canvas, {
      type,
      data,
      options: mergedOptions,
      plugins,
    });
  }, [type, data, options, plugins]);

  useEffect(
    () => () => {
      chartRef.current?.destroy();
      chartRef.current = null;
    },
    [],
  );

  return (
    <div className="chart-box" style={{ height }}>
      <canvas ref={canvasRef} role="img" aria-label={ariaLabel} />
    </div>
  );
}
