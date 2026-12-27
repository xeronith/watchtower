import { fmtCount, fmtInt, fmtMs, fmtPct, fmtRps } from '../format.js';

function Card({ title, kicker, children, footer }) {
  return (
    <section className="card">
      <div className="card-head">
        <h2>{title}</h2>
        {kicker ? <span className="kicker">{kicker}</span> : null}
      </div>
      {children}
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

  return (
    <div className="summary-grid">
      <Card
        title="Throughput"
        kicker={`${overview.window} buckets`}
        footer={`${fmtCount(requests)} weighted requests in range`}
      >
        <div className="metric-big">
          {fmtRps(summary.rps)} <span className="unit">req/s</span>
        </div>
        <div className="metric-sub">Latest {windowSeconds < 300 ? `${windowSeconds} s` : `${Math.round(windowSeconds / 60)} min`} window, current bucket scaled by elapsed time</div>
      </Card>

      <Card
        title="Error rate"
        kicker="5xx + exceptions"
        footer={`${fmtCount(summary.errors)} weighted errors. 4xx is sampled 100% but not counted as an error.`}
      >
        <div className={`metric-big ${summary.error_rate > 0.01 ? 'danger' : summary.error_rate > 0 ? 'warn' : ''}`}>
          {(summary.error_rate * 100).toFixed(2)}
          <span className="unit">%</span>
        </div>
        <div className="metric-sub">out of all weighted requests</div>
      </Card>

      <Card
        title="Latency percentiles"
        kicker="histogram upper bounds"
        footer={`Avg ${fmtMs(summary.avg_latency_ms)} · Max ${fmtMs(summary.latency_max_ms)}`}
      >
        <div className="triple">
          <div>
            <span className="triple-label">p50</span>
            <strong>{fmtMs(lat.p50)}</strong>
          </div>
          <div>
            <span className="triple-label">p95</span>
            <strong>{fmtMs(lat.p95)}</strong>
          </div>
          <div>
            <span className="triple-label">p99</span>
            <strong>{fmtMs(lat.p99)}</strong>
          </div>
        </div>
        <div className="metric-sub">Each percentile is the upper bound of its latency bucket.</div>
      </Card>

      <Card
        title="Database time share"
        kicker="DB time / request time"
        footer={`${fmtMs(summary.db_time_ms)} total DB time · ${fmtMs(summary.db_time_per_request_ms)} per request`}
      >
        <div className="metric-big">{fmtPct(summary.db_time_share)}</div>
        <div className="meter" aria-hidden="true">
          <span style={{ width: `${Math.min(100, Math.max(0, (Number(summary.db_time_share) || 0) * 100))}%` }} />
        </div>
        <div className="metric-sub">Share of request wall time spent inside recorded queries</div>
      </Card>

      <Card
        title="Database queries"
        kicker="weighted count"
        footer={`${fmtCount(dbQueriesPerRequest)} queries per request on average`}
      >
        <div className="metric-big">{fmtInt(summary.db_query_count)}</div>
        <div className="metric-sub">Normalized digests only; bindings never leave the app</div>
      </Card>
    </div>
  );
}
