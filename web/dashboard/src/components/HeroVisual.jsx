import Sparkline from './Sparkline.jsx';
import { fmtMs, fmtPct, fmtRps } from '../format.js';

export default function HeroVisual({ overview, rangeLabel }) {
  const summary = overview?.summary;
  const latency = summary?.latency_ms || {};
  const series = (overview?.series || []).map((point) => Number(point.rps) || 0);
  const podCount = Array.isArray(overview?.pods) ? overview.pods.length : 0;
  const digestCount = Array.isArray(overview?.sql) ? overview.sql.length : 0;

  const metrics = [
    { key: 'throughput', label: 'Throughput', value: summary ? fmtRps(summary.rps) : '—', unit: 'req/s' },
    { key: 'errors', label: 'Error rate', value: summary ? fmtPct(summary.error_rate) : '—' },
    { key: 'latency', label: 'p99 latency', value: summary && latency.p99 != null ? fmtMs(latency.p99) : '—' },
  ];

  const footerLeft = overview
    ? `${podCount} pod${podCount === 1 ? '' : 's'} tracked`
    : 'Connecting to collector…';
  const footerRight = overview
    ? `${digestCount} SQL digest${digestCount === 1 ? '' : 's'}`
    : '5 s refresh';

  return (
    <aside className="hero-visual" aria-hidden="true">
      <div className="hero-panel">
        <div className="hero-panel-head">
          <span className="hero-panel-title">
            <span className="hero-panel-pulse" />
            Live telemetry
          </span>
          <span className="hero-panel-range">{rangeLabel}</span>
        </div>
        <div className="hero-panel-metrics">
          {metrics.map((metric) => (
            <div className="hero-metric" key={metric.key}>
              <span className="hero-metric-label">{metric.label}</span>
              <span className="hero-metric-value">
                {metric.value}
                {metric.unit && metric.value !== '—' ? <small>{metric.unit}</small> : null}
              </span>
            </div>
          ))}
        </div>
        <div className="hero-spark">
          {series.length > 1 ? (
            <Sparkline values={series} tone="inverse" height={72} />
          ) : (
            <div className="hero-spark-placeholder" />
          )}
        </div>
        <div className="hero-panel-foot">
          <span>{footerLeft}</span>
          <span>{footerRight}</span>
        </div>
      </div>
    </aside>
  );
}
