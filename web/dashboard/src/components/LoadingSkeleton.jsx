const SUMMARY_CLASSES = ['kpi-throughput', 'kpi-errors', 'kpi-latency', 'kpi-db-share', 'kpi-db-queries'];

export default function LoadingSkeleton() {
  return (
    <div className="loading-state" role="status" aria-live="polite">
      <div className="loading-caption">
        <span className="spinner" aria-hidden="true" />
        <span>Waiting for the first snapshot from the collector…</span>
      </div>
      <div className="summary-grid" aria-hidden="true">
        {SUMMARY_CLASSES.map((name) => (
          <div className={`card kpi-card skeleton-card ${name}`} key={name}>
            <div className="card-head">
              <span className="skeleton skeleton-tile" />
              <div className="skeleton-lines">
                <span className="skeleton skeleton-line w-40" />
                <span className="skeleton skeleton-line w-60" />
              </div>
            </div>
            <span className="skeleton skeleton-metric" />
            <span className="skeleton skeleton-line w-80" />
            <span className="skeleton skeleton-line w-50" />
          </div>
        ))}
      </div>
      <div className="chart-grid two" aria-hidden="true">
        {[0, 1].map((index) => (
          <div className="card chart-card" key={index}>
            <div className="card-head">
              <span className="skeleton skeleton-tile" />
              <div className="skeleton-lines">
                <span className="skeleton skeleton-line w-30" />
                <span className="skeleton skeleton-line w-60" />
              </div>
            </div>
            <span className="skeleton skeleton-chart" />
          </div>
        ))}
      </div>
    </div>
  );
}
