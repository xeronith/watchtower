import { fmtTime, fmtMs, fmtPct, fmtShortTime } from './format';

// Calm blue palette: slate text, sparse semantic accents on a light surface.
export const palette = {
  blue: '#3D7BE0',
  blueSoft: '#5B8EE6',
  blueDeep: '#4D82E2',
  green: '#16A34A',
  amber: '#F59E0B',
  red: '#E63B2E',
  slate: '#394959',
  muted: '#667085',
};

const FONT = "'Iran Sans', 'IRANSans', 'Vazirmatn', 'Inter Variable', -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif";

const STATUS_KEYS = ['2xx', '3xx', '4xx', '5xx', 'other'];
const STATUS_COLORS = {
  '2xx': palette.green,
  '3xx': palette.blue,
  '4xx': palette.amber,
  '5xx': palette.red,
  other: '#98A2B3',
};
const STATUS_LABELS = {
  '2xx': '2xx success',
  '3xx': '3xx redirect',
  '4xx': '4xx client error',
  '5xx': '5xx server error',
  other: 'other',
};

const SERIES_COLORS = [palette.blue, '#0D9488', palette.amber, palette.slate, palette.blueSoft, palette.green];

const GRID = '#F2F4F7';
const TICK = '#667085';
const LEGEND = '#394959';

function hexToRgb(hex) {
  const value = String(hex).replace('#', '');
  const full = value.length === 3 ? value.split('').map((char) => char + char).join('') : value;
  const n = parseInt(full, 16);
  return `${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255}`;
}

function verticalGradient(hex, alphaTop = 0.22, alphaBottom = 0) {
  const rgb = hexToRgb(hex);
  return (context) => {
    const { ctx, chartArea } = context.chart;
    if (!chartArea) return `rgba(${rgb}, ${alphaTop})`;
    const gradient = ctx.createLinearGradient(0, chartArea.top, 0, chartArea.bottom);
    gradient.addColorStop(0, `rgba(${rgb}, ${alphaTop})`);
    gradient.addColorStop(0.85, `rgba(${rgb}, ${alphaBottom})`);
    gradient.addColorStop(1, `rgba(${rgb}, ${alphaBottom})`);
    return gradient;
  };
}

const crosshairPlugin = {
  id: 'watchtowerCrosshair',
  afterDatasetsDraw(chart) {
    const active = chart.tooltip?.getActiveElements?.() || [];
    if (active.length === 0) return;
    const { ctx, chartArea } = chart;
    if (!chartArea) return;
    const x = active[0].element.x;
    ctx.save();
    ctx.beginPath();
    ctx.setLineDash([4, 4]);
    ctx.lineWidth = 1;
    ctx.strokeStyle = 'rgba(57, 73, 89, 0.2)';
    ctx.moveTo(x, chartArea.top);
    ctx.lineTo(x, chartArea.bottom);
    ctx.stroke();
    ctx.restore();
  },
};

const tickFont = { family: FONT, size: 11, weight: 400 };

function xAxis(extra = {}) {
  return {
    grid: { display: false },
    border: { display: false },
    ticks: {
      color: TICK,
      maxRotation: 0,
      autoSkip: true,
      maxTicksLimit: 8,
      padding: 6,
      font: tickFont,
    },
    ...extra,
  };
}

function yAxis(extra = {}) {
  return {
    beginAtZero: true,
    grid: { color: GRID, drawTicks: false },
    border: { display: false },
    ticks: {
      color: TICK,
      maxTicksLimit: 6,
      padding: 8,
      font: tickFont,
    },
    ...extra,
  };
}

function axisTitle(text) {
  return { display: true, text, color: TICK, padding: 8, font: { family: FONT, size: 11, weight: 500 } };
}

function baseOptions(extra = {}) {
  return {
    font: { family: FONT, size: 12, weight: 400 },
    interaction: { mode: 'index', intersect: false },
    layout: { padding: { top: 4, right: 4 } },
    plugins: {
      legend: {
        labels: {
          color: LEGEND,
          boxWidth: 8,
          boxHeight: 8,
          usePointStyle: true,
          pointStyle: 'circle',
          padding: 16,
          font: { family: FONT, size: 12, weight: 400 },
        },
      },
      tooltip: {
        backgroundColor: 'rgba(255, 255, 255, 0.98)',
        borderColor: '#E4E7EC',
        borderWidth: 1,
        cornerRadius: 10,
        padding: 12,
        caretSize: 5,
        boxPadding: 4,
        usePointStyle: true,
        titleColor: '#394959',
        bodyColor: '#667085',
        bodySpacing: 6,
        titleFont: { family: FONT, size: 12, weight: 600 },
        bodyFont: { family: FONT, size: 12, weight: 400 },
      },
    },
    scales: {
      x: xAxis(),
      y: yAxis(),
    },
    ...extra,
  };
}

function labelsFor(series, rangeLabel) {
  const useDate = rangeLabel === '24h';
  return series.map((row) => (useDate ? fmtShortTime(row.t) : fmtTime(row.t)));
}

function withTooltipSuffix(options, suffix) {
  return {
    ...options,
    plugins: {
      ...options.plugins,
      tooltip: {
        ...options.plugins.tooltip,
        callbacks: {
          label(context) {
            const value = context.parsed.y;
            const formatted = value == null ? '-' : Number(value).toLocaleString('en-US', { maximumFractionDigits: 2 });
            return `${context.dataset.label}: ${formatted}${suffix ? ` ${suffix}` : ''}`;
          },
        },
      },
    },
  };
}

function hoverPoint(color) {
  return {
    pointRadius: 0,
    pointHoverRadius: 4,
    pointHoverBackgroundColor: '#ffffff',
    pointHoverBorderColor: color,
    pointHoverBorderWidth: 2,
  };
}

export function buildTrafficChart(overview) {
  const series = overview.series || [];
  const labels = labelsFor(series, overview.range);
  const rps = series.map((row) => Number(row.rps) || 0);
  const errorsRps = series.map((row) => (Number(row.rps) || 0) * (Number(row.error_rate) || 0));

  const data = {
    labels,
    datasets: [
      {
        label: 'Requests / s',
        data: rps,
        borderColor: palette.blue,
        backgroundColor: verticalGradient(palette.blue, 0.24, 0),
        borderWidth: 2.25,
        ...hoverPoint(palette.blue),
        tension: 0.35,
        cubicInterpolationMode: 'monotone',
        fill: true,
      },
      {
        label: '5xx errors / s',
        data: errorsRps,
        borderColor: palette.red,
        backgroundColor: 'transparent',
        borderWidth: 1.5,
        borderDash: [5, 4],
        ...hoverPoint(palette.red),
        tension: 0.35,
        cubicInterpolationMode: 'monotone',
        fill: false,
      },
    ],
  };

  return {
    type: 'line',
    data,
    options: withTooltipSuffix(baseOptions(), 'req/s'),
    plugins: [crosshairPlugin],
    ariaLabel: 'Traffic: estimated requests per second and error rate over time',
  };
}

export function buildStatusChart(overview) {
  const rpsByT = new Map((overview.series || []).map((row) => [row.t, Number(row.rps) || 0]));
  const buckets = (overview.status_series || []).map((row) => {
    const counts = {};
    let total = 0;
    for (const key of STATUS_KEYS) {
      const value = Number(row[key]) || 0;
      counts[key] = value;
      total += value;
    }
    const rps = rpsByT.get(row.t) ?? 0;
    const factor = total > 0 ? rps / total : 0;
    const scaled = {};
    for (const key of STATUS_KEYS) scaled[key] = counts[key] * factor;
    return { t: row.t, scaled };
  });

  const labels = buckets.map((bucket) => (overview.range === '24h' ? fmtShortTime(bucket.t) : fmtTime(bucket.t)));
  const datasets = STATUS_KEYS.map((key) => ({
    label: STATUS_LABELS[key],
    data: buckets.map((bucket) => bucket.scaled[key]),
    backgroundColor: STATUS_COLORS[key],
    hoverBackgroundColor: STATUS_COLORS[key],
    borderWidth: 0,
    borderRadius: 3,
    borderSkipped: false,
    maxBarThickness: 28,
    barPercentage: 0.78,
    categoryPercentage: 0.82,
    stack: 'status',
  }));

  const options = baseOptions({
    scales: {
      x: xAxis({ stacked: true }),
      y: yAxis({ stacked: true }),
    },
  });

  return {
    type: 'bar',
    data: { labels, datasets },
    options: withTooltipSuffix(options, 'req/s'),
    ariaLabel: 'Requests per second stacked by HTTP status class',
  };
}

export function buildLatencyChart(overview) {
  const series = overview.series || [];
  const labels = labelsFor(series, overview.range);

  const y = yAxis();
  y.position = 'left';
  y.ticks.callback = (value) => `${value} ms`;
  y.title = axisTitle('Latency (ms)');

  const y1 = {
    beginAtZero: true,
    max: 100,
    position: 'right',
    grid: { display: false },
    border: { display: false },
    ticks: { color: TICK, maxTicksLimit: 5, padding: 8, callback: (value) => `${value}%`, font: tickFont },
    title: axisTitle('DB share'),
  };

  const data = {
    labels,
    datasets: [
      {
        label: 'p50 latency',
        data: series.map((row) => Number(row.latency_ms?.p50) || 0),
        borderColor: palette.green,
        backgroundColor: verticalGradient(palette.green, 0.14, 0),
        borderWidth: 2,
        ...hoverPoint(palette.green),
        tension: 0.35,
        cubicInterpolationMode: 'monotone',
        fill: true,
        yAxisID: 'y',
      },
      {
        label: 'p95 latency',
        data: series.map((row) => Number(row.latency_ms?.p95) || 0),
        borderColor: palette.amber,
        backgroundColor: palette.amber,
        borderWidth: 2,
        ...hoverPoint(palette.amber),
        tension: 0.35,
        cubicInterpolationMode: 'monotone',
        yAxisID: 'y',
      },
      {
        label: 'p99 latency',
        data: series.map((row) => Number(row.latency_ms?.p99) || 0),
        borderColor: palette.red,
        backgroundColor: palette.red,
        borderWidth: 2,
        ...hoverPoint(palette.red),
        tension: 0.35,
        cubicInterpolationMode: 'monotone',
        yAxisID: 'y',
      },
      {
        label: 'DB time share',
        data: series.map((row) => (Number(row.db_time_share) || 0) * 100),
        borderColor: palette.blue,
        backgroundColor: palette.blue,
        borderWidth: 1.5,
        borderDash: [5, 4],
        ...hoverPoint(palette.blue),
        tension: 0.35,
        cubicInterpolationMode: 'monotone',
        yAxisID: 'y1',
      },
    ],
  };

  const options = withTooltipSuffix(baseOptions({ scales: { x: xAxis(), y, y1 } }), '');
  options.plugins.tooltip.callbacks = {
    label(context) {
      const value = Number(context.parsed.y) || 0;
      if (context.dataset.yAxisID === 'y1') {
        return `${context.dataset.label}: ${fmtPct(value / 100)}`;
      }
      return `${context.dataset.label}: ${fmtMs(value)}`;
    },
  };

  return {
    type: 'line',
    data,
    options,
    plugins: [crosshairPlugin],
    ariaLabel: 'Latency percentiles and database time share over time',
  };
}

function podLabels(pods) {
  const stamps = new Set();
  for (const pod of pods) {
    for (const point of pod.series || []) stamps.add(point.t);
  }
  return [...stamps].sort();
}

export function buildPodCpuChart(overview) {
  const pods = overview.pods || [];
  const labels = podLabels(pods);
  const colors = SERIES_COLORS;
  const single = pods.length === 1;
  const datasets = pods.map((pod, index) => {
    const color = colors[index % colors.length];
    const byT = new Map((pod.series || []).map((point) => [point.t, Number(point.cpu_millicores) || 0]));
    return {
      label: pod.pod,
      data: labels.map((t) => (byT.has(t) ? byT.get(t) : null)),
      borderColor: color,
      backgroundColor: single ? verticalGradient(color, 0.18, 0) : color,
      borderWidth: 2,
      ...hoverPoint(color),
      tension: 0.35,
      cubicInterpolationMode: 'monotone',
      fill: single,
      spanGaps: true,
    };
  });

  const y = yAxis();
  y.title = axisTitle('millicores');
  const options = withTooltipSuffix(baseOptions({ scales: { x: xAxis(), y } }), 'mCPU');

  return {
    type: 'line',
    data: { labels: labels.map((t) => (overview.range === '24h' ? fmtShortTime(t) : fmtTime(t))), datasets },
    options,
    plugins: [crosshairPlugin],
    ariaLabel: 'Pod CPU usage in millicores over time',
  };
}

export function buildPodMemoryChart(overview) {
  const pods = overview.pods || [];
  const labels = podLabels(pods);
  const colors = SERIES_COLORS;
  const single = pods.length === 1;
  const datasets = pods.map((pod, index) => {
    const color = colors[index % colors.length];
    const byT = new Map((pod.series || []).map((point) => [point.t, (Number(point.memory_bytes) || 0) / (1024 * 1024)]));
    return {
      label: pod.pod,
      data: labels.map((t) => (byT.has(t) ? byT.get(t) : null)),
      borderColor: color,
      backgroundColor: single ? verticalGradient(color, 0.2, 0) : color,
      borderWidth: 2,
      ...hoverPoint(color),
      tension: 0.35,
      cubicInterpolationMode: 'monotone',
      fill: single,
      spanGaps: true,
    };
  });

  const y = yAxis();
  y.title = axisTitle('MiB');
  const options = withTooltipSuffix(baseOptions({ scales: { x: xAxis(), y } }), 'MiB');

  return {
    type: 'line',
    data: { labels: labels.map((t) => (overview.range === '24h' ? fmtShortTime(t) : fmtTime(t))), datasets },
    options,
    plugins: [crosshairPlugin],
    ariaLabel: 'Pod memory usage in MiB over time',
  };
}

export function buildFpmChart(overview) {
  const pods = overview.pods || [];
  const hasFpm = pods.some((pod) => (pod.series || []).some((point) => point.fpm_active_processes != null || point.fpm_listen_queue != null));
  if (!hasFpm) return null;

  const labels = podLabels(pods);
  const colors = SERIES_COLORS;
  const datasets = [];
  pods.forEach((pod, index) => {
    const color = colors[index % colors.length];
    const active = new Map((pod.series || []).map((point) => [point.t, point.fpm_active_processes ?? null]));
    const queue = new Map((pod.series || []).map((point) => [point.t, point.fpm_listen_queue ?? null]));
    datasets.push(
      {
        label: `${pod.pod} active processes`,
        data: labels.map((t) => active.get(t) ?? null),
        borderColor: color,
        backgroundColor: color,
        borderWidth: 2,
        ...hoverPoint(color),
        tension: 0.35,
        cubicInterpolationMode: 'monotone',
        spanGaps: true,
      },
      {
        label: `${pod.pod} listen queue`,
        data: labels.map((t) => queue.get(t) ?? null),
        borderColor: color,
        backgroundColor: color,
        borderWidth: 1.5,
        borderDash: [4, 3],
        ...hoverPoint(color),
        tension: 0.35,
        cubicInterpolationMode: 'monotone',
        spanGaps: true,
      },
    );
  });

  const options = withTooltipSuffix(baseOptions(), '');
  const chart = {
    type: 'line',
    data: { labels: labels.map((t) => (overview.range === '24h' ? fmtShortTime(t) : fmtTime(t))), datasets },
    options,
    plugins: [crosshairPlugin],
    ariaLabel: 'PHP-FPM active processes and listen queue over time',
  };
  return chart;
}
