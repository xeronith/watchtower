import { fmtTime, fmtMs, fmtPct, fmtShortTime } from './format';

// Doctoreto palette (see DESIGN.md): calm medical blue, slate text, sparse
// semantic accents on a light surface.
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

const FONT = "'Iran Sans', 'IRANSans', 'Vazirmatn', -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif";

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

function baseOptions(extra = {}) {
  return {
    font: { family: FONT, size: 12, weight: 300 },
    interaction: { mode: 'index', intersect: false },
    plugins: {
      legend: {
        labels: {
          color: LEGEND,
          boxWidth: 10,
          boxHeight: 10,
          usePointStyle: true,
          pointStyle: 'rectRounded',
          padding: 16,
          font: { family: FONT, size: 12, weight: 400 },
        },
      },
      tooltip: {
        backgroundColor: '#FFFFFF',
        borderColor: '#EAECF0',
        borderWidth: 1,
        cornerRadius: 8,
        padding: 12,
        titleColor: '#394959',
        bodyColor: '#667085',
        titleFont: { family: FONT, size: 12, weight: 500 },
        bodyFont: { family: FONT, size: 12, weight: 400 },
      },
    },
    scales: {
      x: {
        grid: { display: false },
        ticks: { color: TICK, maxRotation: 0, autoSkip: true, maxTicksLimit: 8, font: { family: FONT, size: 11, weight: 400 } },
      },
      y: {
        beginAtZero: true,
        grid: { color: GRID },
        border: { display: false },
        ticks: { color: TICK, maxTicksLimit: 6, font: { family: FONT, size: 11, weight: 400 } },
      },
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
            return `${context.dataset.label}: ${value == null ? '-' : Number(value).toLocaleString('en-US', { maximumFractionDigits: 2 })} ${suffix}`;
          },
        },
      },
    },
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
        backgroundColor: 'rgba(61, 123, 224, 0.12)',
        borderWidth: 2,
        pointRadius: 0,
        pointHoverRadius: 3,
        tension: 0.25,
        fill: true,
      },
      {
        label: '5xx errors / s',
        data: errorsRps,
        borderColor: palette.red,
        backgroundColor: 'rgba(230, 59, 46, 0.08)',
        borderWidth: 1.5,
        borderDash: [5, 4],
        pointRadius: 0,
        pointHoverRadius: 3,
        tension: 0.25,
        fill: false,
      },
    ],
  };

  return { type: 'line', data, options: withTooltipSuffix(baseOptions(), 'req/s'), ariaLabel: 'Traffic: estimated requests per second and error rate over time' };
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
    borderWidth: 0,
    barPercentage: 0.9,
    categoryPercentage: 0.85,
    stack: 'status',
  }));

  const options = baseOptions({
    scales: {
      x: { stacked: true, grid: { display: false }, ticks: { color: TICK, maxRotation: 0, autoSkip: true, maxTicksLimit: 8 } },
      y: { stacked: true, beginAtZero: true, grid: { color: GRID }, border: { display: false }, ticks: { color: TICK, maxTicksLimit: 6 } },
    },
  });

  return { type: 'bar', data: { labels, datasets }, options: withTooltipSuffix(options, 'req/s'), ariaLabel: 'Requests per second stacked by HTTP status class' };
}

export function buildLatencyChart(overview) {
  const series = overview.series || [];
  const labels = labelsFor(series, overview.range);
  const data = {
    labels,
    datasets: [
      {
        label: 'p50 latency',
        data: series.map((row) => Number(row.latency_ms?.p50) || 0),
        borderColor: palette.green,
        backgroundColor: palette.green,
        borderWidth: 2,
        pointRadius: 0,
        tension: 0.25,
        yAxisID: 'y',
      },
      {
        label: 'p95 latency',
        data: series.map((row) => Number(row.latency_ms?.p95) || 0),
        borderColor: palette.amber,
        backgroundColor: palette.amber,
        borderWidth: 2,
        pointRadius: 0,
        tension: 0.25,
        yAxisID: 'y',
      },
      {
        label: 'p99 latency',
        data: series.map((row) => Number(row.latency_ms?.p99) || 0),
        borderColor: palette.red,
        backgroundColor: palette.red,
        borderWidth: 2,
        pointRadius: 0,
        tension: 0.25,
        yAxisID: 'y',
      },
      {
        label: 'DB time share',
        data: series.map((row) => (Number(row.db_time_share) || 0) * 100),
        borderColor: palette.blue,
        backgroundColor: palette.blue,
        borderWidth: 1.5,
        borderDash: [5, 4],
        pointRadius: 0,
        tension: 0.25,
        yAxisID: 'y1',
      },
    ],
  };

  const options = baseOptions({
    scales: {
      x: { grid: { display: false }, ticks: { color: TICK, maxRotation: 0, autoSkip: true, maxTicksLimit: 8 } },
      y: {
        beginAtZero: true,
        position: 'left',
        grid: { color: GRID },
        border: { display: false },
        ticks: { color: TICK, maxTicksLimit: 6, callback: (value) => `${value} ms` },
        title: { display: true, text: 'Latency (histogram upper bound)', color: TICK },
      },
      y1: {
        beginAtZero: true,
        max: 100,
        position: 'right',
        grid: { display: false },
        ticks: { color: TICK, maxTicksLimit: 5, callback: (value) => `${value}%` },
        title: { display: true, text: 'DB share', color: TICK },
      },
    },
  });
  options.plugins.tooltip.callbacks = {
    label(context) {
      const value = Number(context.parsed.y) || 0;
      if (context.dataset.yAxisID === 'y1') {
        return `${context.dataset.label}: ${fmtPct(value / 100)}`;
      }
      return `${context.dataset.label}: ${fmtMs(value)}`;
    },
  };

  return { type: 'line', data, options, ariaLabel: 'Latency percentiles and database time share over time' };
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
  const datasets = pods.map((pod, index) => {
    const byT = new Map((pod.series || []).map((point) => [point.t, Number(point.cpu_millicores) || 0]));
    return {
      label: pod.pod,
      data: labels.map((t) => (byT.has(t) ? byT.get(t) : null)),
      borderColor: colors[index % colors.length],
      backgroundColor: colors[index % colors.length],
      borderWidth: 2,
      pointRadius: 0,
      tension: 0.25,
      spanGaps: true,
    };
  });

  const options = withTooltipSuffix(baseOptions(), 'mCPU');
  options.scales.y.title = { display: true, text: 'millicores', color: TICK };

  return {
    type: 'line',
    data: { labels: labels.map((t) => (overview.range === '24h' ? fmtShortTime(t) : fmtTime(t))), datasets },
    options,
    ariaLabel: 'Pod CPU usage in millicores over time',
  };
}

export function buildPodMemoryChart(overview) {
  const pods = overview.pods || [];
  const labels = podLabels(pods);
  const colors = SERIES_COLORS;
  const datasets = pods.map((pod, index) => {
    const byT = new Map((pod.series || []).map((point) => [point.t, (Number(point.memory_bytes) || 0) / (1024 * 1024)]));
    return {
      label: pod.pod,
      data: labels.map((t) => (byT.has(t) ? byT.get(t) : null)),
      borderColor: colors[index % colors.length],
      backgroundColor: `${colors[index % colors.length]}1F`,
      borderWidth: 2,
      pointRadius: 0,
      tension: 0.25,
      fill: pods.length === 1,
      spanGaps: true,
    };
  });

  const options = withTooltipSuffix(baseOptions(), 'MiB');
  options.scales.y.title = { display: true, text: 'MiB', color: TICK };

  return {
    type: 'line',
    data: { labels: labels.map((t) => (overview.range === '24h' ? fmtShortTime(t) : fmtTime(t))), datasets },
    options,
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
        pointRadius: 0,
        tension: 0.25,
        spanGaps: true,
      },
      {
        label: `${pod.pod} listen queue`,
        data: labels.map((t) => queue.get(t) ?? null),
        borderColor: color,
        backgroundColor: color,
        borderWidth: 1.5,
        borderDash: [4, 3],
        pointRadius: 0,
        tension: 0.25,
        spanGaps: true,
      },
    );
  });

  const options = withTooltipSuffix(baseOptions(), '');
  const chart = {
    type: 'line',
    data: { labels: labels.map((t) => (overview.range === '24h' ? fmtShortTime(t) : fmtTime(t))), datasets },
    options,
    ariaLabel: 'PHP-FPM active processes and listen queue over time',
  };
  return chart;
}
