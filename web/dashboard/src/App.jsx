import { useEffect, useMemo, useState } from 'react';
import { ApiError, RANGES, WINDOW_LABELS, clearToken, fetchOverview, loadToken, saveToken } from './api.js';
import { buildLatencyChart, buildStatusChart, buildTrafficChart } from './charts.js';
import ChartCanvas from './components/ChartCanvas.jsx';
import Login from './components/Login.jsx';
import PodsPanel from './components/PodsPanel.jsx';
import SamplesTable from './components/SamplesTable.jsx';
import SqlTable from './components/SqlTable.jsx';
import SummaryCards from './components/SummaryCards.jsx';
import { fmtTime } from './format.js';

const POLL_MS = 5000;

function mergeOption(list, current) {
  const items = Array.isArray(list) ? list : [];
  if (current && !items.includes(current)) return [current, ...items];
  return items;
}

export default function App() {
  const [token, setToken] = useState(() => loadToken());
  const [range, setRange] = useState('15m');
  const [windowKey, setWindowKey] = useState('1m');
  const [route, setRoute] = useState('');
  const [pod, setPod] = useState('');
  const [overview, setOverview] = useState(null);
  const [error, setError] = useState('');
  const [authError, setAuthError] = useState('');
  const [loading, setLoading] = useState(false);
  const [tick, setTick] = useState(0);
  const [updatedAt, setUpdatedAt] = useState(null);

  // Poll every five seconds while the tab is visible.
  useEffect(() => {
    if (!token) return undefined;
    const interval = setInterval(() => {
      if (document.visibilityState === 'visible') setTick((value) => value + 1);
    }, POLL_MS);
    const onVisible = () => {
      if (document.visibilityState === 'visible') setTick((value) => value + 1);
    };
    document.addEventListener('visibilitychange', onVisible);
    return () => {
      clearInterval(interval);
      document.removeEventListener('visibilitychange', onVisible);
    };
  }, [token]);

  useEffect(() => {
    if (!token) return undefined;
    const controller = new AbortController();
    let cancelled = false;
    setLoading(true);

    fetchOverview({ token, range, window: windowKey, route, pod, signal: controller.signal })
      .then((data) => {
        if (cancelled) return;
        setOverview(data);
        setUpdatedAt(new Date());
        setError('');
      })
      .catch((err) => {
        if (cancelled || err?.name === 'AbortError') return;
        if (err instanceof ApiError && err.status === 401) {
          clearToken();
          setToken('');
          setOverview(null);
          setAuthError(err.message);
        } else {
          setError(err?.message || 'Failed to load overview.');
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });

    return () => {
      cancelled = true;
      controller.abort();
    };
  }, [token, range, windowKey, route, pod, tick]);

  const trafficChart = useMemo(() => (overview ? buildTrafficChart(overview) : null), [overview]);
  const statusChart = useMemo(() => (overview ? buildStatusChart(overview) : null), [overview]);
  const latencyChart = useMemo(() => (overview ? buildLatencyChart(overview) : null), [overview]);

  function handleLogin(nextToken) {
    setAuthError('');
    saveToken(nextToken);
    setToken(nextToken);
    setOverview(null);
    setError('');
  }

  function handleLogout() {
    clearToken();
    setToken('');
    setOverview(null);
    setError('');
    setAuthError('');
    setRoute('');
    setPod('');
  }

  function handleRange(nextRange) {
    setRange(nextRange);
    const spec = RANGES[nextRange];
    if (!spec.windows.includes(windowKey)) setWindowKey(spec.defaultWindow);
  }

  if (!token) {
    return <Login onSubmit={handleLogin} error={authError} busy={false} />;
  }

  const filters = overview?.filters || { routes: [], pods: [] };
  const routeOptions = mergeOption(filters.routes, route);
  const podOptions = mergeOption(filters.pods, pod);
  const windowOptions = RANGES[range].windows;
  const hasFilters = route !== '' || pod !== '';

  return (
    <div className="app-shell">
      <header className="hero">
        <div className="hero-inner">
          <div className="topbar">
            <div className="brand">
              <div className="brand-mark" aria-hidden="true">
                <span />
              </div>
              <span className="brand-name">Watchtower</span>
            </div>
            <div className="topbar-right">
              <span className="live-pill" aria-live="polite">
                <span className={`live-dot ${loading ? 'pulsing' : ''}`} aria-hidden="true" />
                {updatedAt ? `Updated ${fmtTime(updatedAt.toISOString())} · every 5 s` : 'Loading first snapshot…'}
              </span>
              <button type="button" className="ghost-button" onClick={() => setTick((value) => value + 1)} disabled={loading}>
                Refresh
              </button>
              <button type="button" className="ghost-button" onClick={handleLogout}>
                Sign out
              </button>
            </div>
          </div>
          <div className="hero-copy">
            <span className="chip">Laravel + PHP-FPM observability</span>
            <h1>Request, SQL and pod telemetry</h1>
            <p>A calm, live read on traffic, database time and pod health from your instrumented PHP services.</p>
          </div>
        </div>
      </header>

      <div className="page">
        <nav className="filterbar" aria-label="Dashboard filters">
          <div className="filter-group">
            <span className="filter-label" id="range-label">Time range</span>
            <div className="segmented" role="group" aria-labelledby="range-label">
              {Object.entries(RANGES).map(([key, spec]) => (
                <button
                  key={key}
                  type="button"
                  className={`seg-button ${range === key ? 'active' : ''}`}
                  aria-pressed={range === key}
                  onClick={() => handleRange(key)}
                >
                  {spec.label}
                </button>
              ))}
            </div>
          </div>

          <div className="filter-group">
            <label htmlFor="window-select">Bucket size</label>
            <select id="window-select" value={windowKey} onChange={(event) => setWindowKey(event.target.value)}>
              {windowOptions.map((key) => (
                <option key={key} value={key}>
                  {WINDOW_LABELS[key]}
                </option>
              ))}
            </select>
          </div>

          <div className="filter-group">
            <label htmlFor="route-select">Route</label>
            <select id="route-select" value={route} onChange={(event) => setRoute(event.target.value)}>
              <option value="">All routes</option>
              {routeOptions.map((item) => (
                <option key={item} value={item}>
                  {item}
                </option>
              ))}
            </select>
          </div>

          <div className="filter-group">
            <label htmlFor="pod-select">Pod</label>
            <select id="pod-select" value={pod} onChange={(event) => setPod(event.target.value)}>
              <option value="">All pods</option>
              {podOptions.map((item) => (
                <option key={item} value={item}>
                  {item}
                </option>
              ))}
            </select>
          </div>

          {hasFilters ? (
            <button
              type="button"
              className="link-button"
              onClick={() => {
                setRoute('');
                setPod('');
              }}
            >
              Clear filters
            </button>
          ) : null}
        </nav>

        <main className="content">
          {error ? (
            <div className="banner warn" role="alert">
              {overview ? `Showing the last successful snapshot. ${error}` : error}
            </div>
          ) : null}
          {authError ? (
            <div className="banner warn" role="alert">
              {authError}
            </div>
          ) : null}

        {!overview ? (
          <div className="loading-panel" aria-live="polite">
            <div className="spinner" aria-hidden="true" />
            <p>Waiting for the first snapshot from the collector…</p>
          </div>
        ) : (
          <>
            <SummaryCards overview={overview} />

            <div className="chart-grid two">
              <section className="card chart-card">
                <div className="card-head">
                  <h2>Traffic</h2>
                  <span className="kicker">estimated req/s from weighted sampling</span>
                </div>
                {overview.series.length === 0 ? (
                  <p className="empty">No requests in this range yet.</p>
                ) : (
                  <ChartCanvas {...trafficChart} height={250} />
                )}
                <p className="card-foot">
                  Samples carry weight 1/sample_rate; errors and slow requests carry weight 1. The newest bucket is divided by its elapsed seconds.
                </p>
              </section>

              <section className="card chart-card">
                <div className="card-head">
                  <h2>Status codes</h2>
                  <span className="kicker">stacked req/s by class</span>
                </div>
                {overview.status_series.length === 0 ? (
                  <p className="empty">No requests in this range yet.</p>
                ) : (
                  <ChartCanvas {...statusChart} height={250} />
                )}
                <p className="card-foot">Derived from status rollups, scaled to the same weighted request rate as the traffic chart.</p>
              </section>
            </div>

            <section className="card chart-card">
              <div className="card-head">
                <h2>Latency &amp; database share</h2>
                <span className="kicker">p50 / p95 / p99 histogram upper bounds · DB share on right axis</span>
              </div>
              {overview.series.length === 0 ? (
                <p className="empty">No latency data in this range yet.</p>
              ) : (
                <ChartCanvas {...latencyChart} height={280} />
              )}
              <p className="card-foot">
                Latencies are the upper bounds of fixed histogram buckets (not interpolated exact percentiles). DB share is weighted query time divided by weighted request time.
              </p>
            </section>

            <section className="card">
              <div className="card-head">
                <h2>Top SQL digests</h2>
                <span className="kicker">normalized statements · literals replaced with ?</span>
              </div>
              <SqlTable rows={overview.sql} />
            </section>

            <section className="card">
              <div className="card-head">
                <h2>Pods</h2>
                <span className="kicker">cgroup CPU / memory · optional PHP-FPM status</span>
              </div>
              <PodsPanel overview={overview} />
            </section>

            <section className="card">
              <div className="card-head">
                <h2>Error &amp; slow samples</h2>
                <span className="kicker">100% sampled · newest first · max 25</span>
              </div>
              <SamplesTable rows={overview.samples} />
            </section>

            <footer className="page-foot">
              <span>
                Range {overview.from} → {overview.to} · {overview.window} buckets
              </span>
              <span>Percentiles are bucket upper bounds. Agent payloads are capped at one 1400-byte UDP datagram.</span>
            </footer>
          </>
        )}
        </main>
      </div>
    </div>
  );
}
