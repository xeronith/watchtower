import { Activity, Database, ListTree, Timer, TriangleAlert } from 'lucide-react';
import { fmtCount, fmtInt, fmtMs, fmtPct, fmtRps } from '../format.js';
import CardHead from './CardHead.jsx';
import RadialGauge from './RadialGauge.jsx';
import Sparkline from './Sparkline.jsx';

function Card({ icon, tone, title, kicker, className = '', children, footer }) {
  return (
    <section className={`card kpi-card ${className}`.trim()}>
      <CardHead icon={icon} tone={tone} title={title} kicker={kicker} />
      <div className="kpi-body">{children}</div>
      {footer ? <p className="card-foot">{footer}</p> : null}
    </section>
  );
}

export default function SummaryCards({ overview }) {
  const summary = overview.summary;
  const lat = summary.latency_ms || { p50: 0, p95: 0, p99: 0 };
  const requests = Number(summary.requests) || 0;
  const dbQueriesPerRequest = requests > 0 ? (Number(summary.db_query_count) || 0) / requests : 0;
  const windowSeconds = Number(overview.window_seconds) || 60;

  const series = overview.series || [];
  const rpsSeries = series.map((row) => Number(row.rps) || 0);
  const peakRps = rpsSeries.length > 0 ? Math.max(...rpsSeries) : 0;

  const errorRate = Number(summary.error_rate) || 0;
  const errorTone = errorRate > 0.01 ? 'red' : errorRate > 0 ? 'amber' : 'green';

  const dbShare = Number(summary.db_time_share) || 0;
  const digestCount = Array.isArray(overview.sql) ? overview.sql.length : 0;

  return (
    <div className="summary-grid">
      <Card
        className="kpi-throughput"
        icon={Activity}
        tone="blue"
        title="Throughput"
        kicker={`${overview.window} buckets`}
        footer={`${fmtCount(requests)} weighted requests in range${rpsSeries.length > 0 ? ` · peak ${fmtRps(peakRps)} req/s` : ''}`}
      >
        <div className="metric-big">
          {fmtRps(summary.rps)} <span className="unit">req/s</span>
        </div>
        <div className="metric-sub">
          Latest {windowSeconds < 300 ? `${windowSeconds} s` : `${Math.round(windowSeconds / 60)} min`} window, current bucket scaled by elapsed time
        </div>
        <Sparkline
          values={rpsSeries}
          tone="blue"
          height={44}
          label={`Request rate trend with peak ${fmtRps(peakRps)} requests per second`}
        />
      </Card>

      <Card
        className="kpi-errors"
        icon={TriangleAlert}
        tone={errorTone}
        title="Error rate"
        kicker="5xx + exceptions"
        footer={`${fmtCount(summary.errors)} weighted errors. 4xx is sampled 100% but not counted as an error.`}
      >
        <div className="kpi-gauge">
          <RadialGauge
            value={Math.max(0, errorRate * 100)}
            max={100}
            size={112}
            stroke={8}
            tone={errorTone}
            label={`Error rate ${fmtPct(errorRate)} on a 0 to 100 percent scale`}
          >
            <span className="gauge-number">{fmtPct(errorRate)}</span>
          </RadialGauge>
          <span className="gauge-caption">
            of weighted requests · <span className="nowrap">0–100% scale</span>
          </span>
        </div>
      </Card>

      <Card
        className="kpi-latency"
        icon={Timer}
        tone="blue"
        title="Latency percentiles"
        kicker="histogram upper bounds"
        footer={`Avg ${fmtMs(summary.avg_latency_ms)} · Max ${fmtMs(summary.latency_max_ms)}`}
      >
        <div className="triple">
          <div>
            <span className="triple-label">
              <span className="p-dot p50" aria-hidden="true" />
              p50
            </span>
            <strong>{fmtMs(lat.p50)}</strong>
          </div>
          <div>
            <span className="triple-label">
              <span className="p-dot p95" aria-hidden="true" />
              p95
            </span>
            <strong>{fmtMs(lat.p95)}</strong>
          </div>
          <div>
            <span className="triple-label">
              <span className="p-dot p99" aria-hidden="true" />
              p99
            </span>
            <strong>{fmtMs(lat.p99)}</strong>
          </div>
        </div>
        <div className="metric-sub">Each percentile is the upper bound of its latency bucket.</div>
      </Card>

      <Card
        className="kpi-db-share"
        icon={Database}
        tone="blue"
        title="DB time share"
        kicker="DB time / request time"
        footer={`${fmtMs(summary.db_time_ms)} total DB time · ${fmtMs(summary.db_time_per_request_ms)} per request`}
      >
        <div className="kpi-gauge">
          <RadialGauge
            value={Math.min(100, Math.max(0, dbShare * 100))}
            max={100}
            size={112}
            stroke={8}
            tone="blue"
            label={`Database time share ${fmtPct(dbShare)} on a 0 to 100 percent scale`}
          >
            <span className="gauge-number">{fmtPct(dbShare)}</span>
          </RadialGauge>
          <span className="gauge-caption">of request wall time in recorded queries</span>
        </div>
      </Card>

      <Card
        className="kpi-db-queries"
        icon={ListTree}
        tone="teal"
        title="DB queries"
        kicker="weighted count"
        footer="Normalized digests only; bindings never leave the app"
      >
        <div className="metric-big">{fmtInt(summary.db_query_count)}</div>
        <div className="mini-stats">
          <div className="mini-stat">
            <span className="triple-label">Per request</span>
            <strong>{fmtCount(dbQueriesPerRequest)}</strong>
          </div>
          <div className="mini-stat">
            <span className="triple-label">Digests</span>
            <strong>{fmtInt(digestCount)}</strong>
          </div>
        </div>
      </Card>
    </div>
  );
}
