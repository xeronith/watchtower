const numberFormat = new Intl.NumberFormat('en-US', { maximumFractionDigits: 0 });
const oneDecimal = new Intl.NumberFormat('en-US', { minimumFractionDigits: 1, maximumFractionDigits: 1 });
const twoDecimals = new Intl.NumberFormat('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 });

export function fmtInt(value) {
  return numberFormat.format(Math.round(Number(value) || 0));
}

export function fmtCount(value) {
  const n = Number(value) || 0;
  if (Math.abs(n) >= 10000) return fmtInt(n);
  if (Number.isInteger(n)) return n.toLocaleString('en-US');
  return n.toLocaleString('en-US', { maximumFractionDigits: 1 });
}

export function fmtRps(value) {
  const n = Number(value) || 0;
  if (n >= 1000) return numberFormat.format(Math.round(n));
  if (n >= 100) return oneDecimal.format(n);
  return twoDecimals.format(n);
}

export function fmtMs(value) {
  const n = Number(value) || 0;
  if (n >= 1000) return `${twoDecimals.format(n / 1000)} s`;
  if (n >= 100) return `${numberFormat.format(Math.round(n))} ms`;
  if (n >= 10) return `${oneDecimal.format(n)} ms`;
  return `${Math.round(n * 1000) / 1000} ms`;
}

export function fmtPct(fraction) {
  const n = Math.max(0, Number(fraction) || 0);
  if (n === 0) return '0%';
  const pct = n * 100;
  if (pct < 0.01) return `${pct.toFixed(3)}%`;
  if (pct < 1) return `${pct.toFixed(2)}%`;
  return `${pct.toFixed(1)}%`;
}

export function fmtBytes(bytes) {
  const n = Math.max(0, Number(bytes) || 0);
  if (n >= 1024 ** 3) return `${twoDecimals.format(n / 1024 ** 3)} GiB`;
  if (n >= 1024 ** 2) return `${oneDecimal.format(n / 1024 ** 2)} MiB`;
  if (n >= 1024) return `${oneDecimal.format(n / 1024)} KiB`;
  return `${numberFormat.format(n)} B`;
}

export function fmtTime(iso) {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return '-';
  return date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false });
}

export function fmtDateTime(iso) {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return '-';
  return `${date.toLocaleDateString()} ${fmtTime(iso)}`;
}

export function fmtShortTime(iso) {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return '-';
  const sameDay = new Date().toDateString() === date.toDateString();
  if (sameDay) return fmtTime(iso);
  return `${date.toLocaleDateString([], { month: 'short', day: 'numeric' })} ${date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })}`;
}

export function statusClass(code) {
  const n = Number(code) || 0;
  if (n >= 500) return 's5xx';
  if (n >= 400) return 's4xx';
  if (n >= 300) return 's3xx';
  if (n >= 200) return 's2xx';
  return 's0xx';
}

export function kindLabel(kind) {
  switch (kind) {
    case 'slow_error':
      return 'slow + error';
    case 'error':
      return 'error';
    case 'slow':
      return 'slow';
    default:
      return kind || '-';
  }
}

export function slowestQuery(sample) {
  const slow = Array.isArray(sample?.details?.slow_queries) ? sample.details.slow_queries : [];
  if (slow.length > 0) {
    const first = slow[0];
    return { sql: first.sql, ms: Number(first.ms) || 0 };
  }
  const queries = Array.isArray(sample?.details?.queries) ? sample.details.queries : [];
  if (queries.length === 0) return null;
  const first = [...queries].sort((a, b) => (Number(b.max_ms) || 0) - (Number(a.max_ms) || 0))[0];
  return { sql: first.sql, ms: Number(first.max_ms) || 0 };
}
