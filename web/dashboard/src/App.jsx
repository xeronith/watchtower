import { useEffect, useMemo, useState } from 'react';
import {
  Activity,
  Boxes,
  CalendarClock,
  ChartColumn,
  ChevronDown,
  ChevronsDown,
  ChevronsUp,
  Clock,
  Code2,
  FileWarning,
  Flame,
  Layers,
  LogOut,
  Radar,
  RefreshCw,
  Route,
  Server,
  Timer,
  X,
} from 'lucide-react';
import {
  ApiError,
  RANGES,
  WINDOW_LABELS,
  clearToken,
  fetchOverview,
  fetchProfiling,
  loadToken,
  saveToken,
  startProfiling,
  stopProfiling,
} from './api.js';
import { buildLatencyChart, buildStatusChart, buildTrafficChart } from './charts.js';
import ChartCanvas from './components/ChartCanvas.jsx';
import CollapsiblePanel from './components/CollapsiblePanel.jsx';
import EmptyState from './components/EmptyState.jsx';
import HeroVisual from './components/HeroVisual.jsx';
import LoadingSkeleton from './components/LoadingSkeleton.jsx';
import Login from './components/Login.jsx';
import PodsPanel from './components/PodsPanel.jsx';
import ProfilingPanel from './components/ProfilingPanel.jsx';
import SamplesTable from './components/SamplesTable.jsx';
import SqlTable from './components/SqlTable.jsx';
import SummaryCards from './components/SummaryCards.jsx';
import { fmtTime } from './format.js';

const POLL_MS = 5000;
const PANEL_STORAGE_KEY = 'watchtower_collapsed_panels';
const PANEL_IDS = ['traffic', 'status', 'latency', 'sql', 'pods', 'profiling', 'samples'];

function loadCollapsedPanels() {
  if (typeof window === 'undefined') return [];
  try {
    const parsed = JSON.parse(window.localStorage.getItem(PANEL_STORAGE_KEY) || '[]');
    if (!Array.isArray(parsed)) return [];
    return PANEL_IDS.filter((id) => parsed.includes(id));
  } catch {
    return [];
  }
}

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
  const [profiling, setProfiling] = useState(null);
  const [profileError, setProfileError] = useState('');
  const [profileBusy, setProfileBusy] = useState(false);
  const [error, setError] = useState('');
  const [authError, setAuthError] = useState('');
  const [loading, setLoading] = useState(false);
  const [tick, setTick] = useState(0);
  const [updatedAt, setUpdatedAt] = useState(null);
  const [collapsedPanels, setCollapsedPanels] = useState(loadCollapsedPanels);

  useEffect(() => {
    try {
      window.localStorage.setItem(PANEL_STORAGE_KEY, JSON.stringify(collapsedPanels));
    } catch {
      // Storage can be unavailable in private browsing or when the quota is full.
    }
  }, [collapsedPanels]);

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

  useEffect(() => {
    if (!token) return undefined;
    const controller = new AbortController();
    let cancelled = false;

    fetchProfiling({ token, range, route, pod, signal: controller.signal })
      .then((data) => {
        if (cancelled) return;
        setProfiling(data);
        setProfileError('');
      })
      .catch((err) => {
        if (cancelled || err?.name === 'AbortError') return;
        if (err instanceof ApiError && err.status === 401) {
          clearToken();
          setToken('');
          setOverview(null);
          setProfiling(null);
          setAuthError(err.message);
        } else {
          setProfileError(err?.message || 'Failed to load profiling data.');
        }
      });

    return () => {
      cancelled = true;
      controller.abort();
    };
  }, [token, range, route, pod, tick]);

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
    setProfiling(null);
    setProfileError('');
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

  function isPanelCollapsed(id) {
    return collapsedPanels.includes(id);
  }

  function togglePanel(id) {
    setCollapsedPanels((current) => (current.includes(id) ? current.filter((item) => item !== id) : [...current, id]));
  }

  const allPanelsCollapsed = PANEL_IDS.every((id) => collapsedPanels.includes(id));

  function toggleAllPanels() {
    setCollapsedPanels(allPanelsCollapsed ? [] : [...PANEL_IDS]);
  }

  async function handleStartProfiling(sampleRate, durationHours) {
    setProfileBusy(true);
    setProfileError('');
    try {
      await startProfiling({ token, sampleRate, durationHours });
      setTick((value) => value + 1);
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        clearToken();
        setToken('');
        setOverview(null);
        setProfiling(null);
        setAuthError(err.message);
      } else {
        setProfileError(err?.message || 'Failed to start profiling.');
      }
    } finally {
      setProfileBusy(false);
    }
  }

  async function handleStopProfiling() {
    setProfileBusy(true);
    setProfileError('');
    try {
      await stopProfiling({ token });
      setTick((value) => value + 1);
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        clearToken();
        setToken('');
        setOverview(null);
        setProfiling(null);
        setAuthError(err.message);
      } else {
        setProfileError(err?.message || 'Failed to stop profiling.');
      }
    } finally {
      setProfileBusy(false);
    }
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
        <div className="hero-backdrop" aria-hidden="true">
          <svg className="hero-vector" viewBox="0 0 1440 360" preserveAspectRatio="xMaxYMid slice" focusable="false">
            <defs>
              <linearGradient id="hero-wave-stroke" x1="0" y1="0" x2="1" y2="0">
                <stop offset="0%" stopColor="#ffffff" stopOpacity="0" />
                <stop offset="42%" stopColor="#ffffff" stopOpacity="0.3" />
                <stop offset="100%" stopColor="#ffffff" stopOpacity="0.1" />
              </linearGradient>
              <linearGradient id="hero-wave-fill" x1="0" y1="0" x2="0" y2="1">
                <stop offset="0%" stopColor="#ffffff" stopOpacity="0.1" />
                <stop offset="100%" stopColor="#ffffff" stopOpacity="0" />
              </linearGradient>
            </defs>
            <g fill="none" stroke="rgba(255, 255, 255, 0.11)" strokeWidth="1">
              <circle cx="1120" cy="190" r="310" />
              <circle cx="1120" cy="190" r="244" strokeDasharray="2 10" />
              <circle cx="1120" cy="190" r="178" />
              <circle cx="1120" cy="190" r="112" strokeDasharray="2 8" />
            </g>
            <circle
              cx="1120"
              cy="190"
              r="276"
              fill="none"
              stroke="rgba(255, 255, 255, 0.1)"
              strokeWidth="8"
              strokeDasharray="1 13"
            />
            <path
              d="M0 270 C 120 250, 180 218, 300 224 C 430 230, 470 292, 610 282 C 740 273, 800 194, 930 200 C 1040 205, 1100 258, 1230 242 C 1330 229, 1390 198, 1440 186 L1440 360 L0 360 Z"
              fill="url(#hero-wave-fill)"
            />
            <path
              className="hero-wave"
              pathLength="1"
              d="M0 270 C 120 250, 180 218, 300 224 C 430 230, 470 292, 610 282 C 740 273, 800 194, 930 200 C 1040 205, 1100 258, 1230 242 C 1330 229, 1390 198, 1440 186"
              fill="none"
              stroke="url(#hero-wave-stroke)"
              strokeWidth="1.4"
            />
            <g fill="rgba(255, 255, 255, 0.3)">
              <circle cx="300" cy="224" r="2.5" />
              <circle cx="610" cy="282" r="2.5" />
              <circle cx="930" cy="200" r="2.5" />
              <circle cx="1230" cy="242" r="2.5" />
            </g>
          </svg>
        </div>
        <div className="hero-inner">
          <div className="topbar">
            <div className="brand">
              <div className="brand-mark" aria-hidden="true">
                <Radar size={19} strokeWidth={1.9} />
              </div>
              <span className="brand-name">Watchtower</span>
            </div>
            <div className="topbar-right">
              <span className="live-pill" aria-live="polite">
                <span className={`live-dot ${loading ? 'pulsing' : ''}`} aria-hidden="true" />
                {updatedAt ? (
                  <>
                    Updated {fmtTime(updatedAt.toISOString())}
                    <span className="live-extra"> · every 5 s</span>
                  </>
                ) : (
                  'Loading first snapshot…'
                )}
              </span>
              <button type="button" className="ghost-button" onClick={() => setTick((value) => value + 1)} disabled={loading}>
                <RefreshCw size={15} strokeWidth={2} className={loading ? 'spin-icon' : ''} aria-hidden="true" />
                Refresh
              </button>
              <button type="button" className="ghost-button" onClick={handleLogout}>
                <LogOut size={15} strokeWidth={2} aria-hidden="true" />
                Sign out
              </button>
            </div>
          </div>
          <div className="hero-main">
            <div className="hero-copy">
              <span className="chip">
                <Layers size={13} strokeWidth={2} aria-hidden="true" />
                Laravel + PHP-FPM observability
              </span>
              <h1>Request, SQL and pod telemetry</h1>
              <p>A calm, live read on traffic, database time and pod health from your instrumented PHP services.</p>
            </div>
            <HeroVisual overview={overview} rangeLabel={RANGES[range].label} />
          </div>
        </div>
      </header>

      <div className="page">
        <nav className="filterbar" aria-label="Dashboard filters">
          <div className="filter-group">
            <span className="filter-label" id="range-label">
              <Clock size={13} strokeWidth={1.9} aria-hidden="true" />
              Time range
            </span>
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
            <label htmlFor="window-select">
              <CalendarClock size={13} strokeWidth={1.9} aria-hidden="true" />
              Bucket size
            </label>
            <span className="select-wrap">
              <select id="window-select" value={windowKey} onChange={(event) => setWindowKey(event.target.value)}>
                {windowOptions.map((key) => (
                  <option key={key} value={key}>
                    {WINDOW_LABELS[key]}
                  </option>
                ))}
              </select>
              <ChevronDown size={14} strokeWidth={2} aria-hidden="true" />
            </span>
          </div>

          <div className="filter-group">
            <label htmlFor="route-select">
              <Route size={13} strokeWidth={1.9} aria-hidden="true" />
              Route
            </label>
            <span className="select-wrap">
              <select id="route-select" value={route} onChange={(event) => setRoute(event.target.value)}>
                <option value="">All routes</option>
                {routeOptions.map((item) => (
                  <option key={item} value={item}>
                    {item}
                  </option>
                ))}
              </select>
              <ChevronDown size={14} strokeWidth={2} aria-hidden="true" />
            </span>
          </div>

          <div className="filter-group">
            <label htmlFor="pod-select">
              <Boxes size={13} strokeWidth={1.9} aria-hidden="true" />
              Pod
            </label>
            <span className="select-wrap">
              <select id="pod-select" value={pod} onChange={(event) => setPod(event.target.value)}>
                <option value="">All pods</option>
                {podOptions.map((item) => (
                  <option key={item} value={item}>
                    {item}
                  </option>
                ))}
              </select>
              <ChevronDown size={14} strokeWidth={2} aria-hidden="true" />
            </span>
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
              <X size={14} strokeWidth={2} aria-hidden="true" />
              Clear filters
            </button>
          ) : null}

          {overview ? (
            <button
              type="button"
              className="link-button panel-action"
              onClick={toggleAllPanels}
              title={allPanelsCollapsed ? 'Expand all telemetry panels' : 'Collapse all telemetry panels'}
            >
              {allPanelsCollapsed ? (
                <ChevronsUp size={14} strokeWidth={2} aria-hidden="true" />
              ) : (
                <ChevronsDown size={14} strokeWidth={2} aria-hidden="true" />
              )}
              {allPanelsCollapsed ? 'Expand all' : 'Collapse all'}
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
            <LoadingSkeleton />
          ) : (
            <>
              <SummaryCards overview={overview} />

              <div
                className={`chart-grid two ${
                  isPanelCollapsed('traffic') !== isPanelCollapsed('status') ? 'stacked' : ''
                }`.trim()}
              >
                <CollapsiblePanel
                  id="traffic"
                  className="chart-card"
                  icon={Activity}
                  tone="blue"
                  title="Traffic"
                  kicker="estimated req/s from weighted sampling"
                  collapsed={isPanelCollapsed('traffic')}
                  onToggle={togglePanel}
                  footer="Samples carry weight 1/sample_rate; errors and slow requests carry weight 1. The newest bucket is divided by its elapsed seconds."
                >
                  {overview.series.length === 0 ? (
                    <EmptyState icon={Activity}>No requests in this range yet.</EmptyState>
                  ) : (
                    <ChartCanvas {...trafficChart} height={250} />
                  )}
                </CollapsiblePanel>

                <CollapsiblePanel
                  id="status"
                  className="chart-card"
                  icon={ChartColumn}
                  tone="teal"
                  title="Status codes"
                  kicker="stacked req/s by class"
                  collapsed={isPanelCollapsed('status')}
                  onToggle={togglePanel}
                  footer="Derived from status rollups, scaled to the same weighted request rate as the traffic chart."
                >
                  {overview.status_series.length === 0 ? (
                    <EmptyState icon={ChartColumn}>No requests in this range yet.</EmptyState>
                  ) : (
                    <ChartCanvas {...statusChart} height={250} />
                  )}
                </CollapsiblePanel>
              </div>

              <CollapsiblePanel
                id="latency"
                className="chart-card"
                icon={Timer}
                tone="amber"
                title="Latency & database share"
                kicker="p50 / p95 / p99 histogram upper bounds · DB share on right axis"
                collapsed={isPanelCollapsed('latency')}
                onToggle={togglePanel}
                footer="Latencies are the upper bounds of fixed histogram buckets (not interpolated exact percentiles). DB share is weighted query time divided by weighted request time."
              >
                {overview.series.length === 0 ? (
                  <EmptyState icon={Timer}>No latency data in this range yet.</EmptyState>
                ) : (
                  <ChartCanvas {...latencyChart} height={280} />
                )}
              </CollapsiblePanel>

              <CollapsiblePanel
                id="sql"
                icon={Code2}
                tone="blue"
                title="Top SQL digests"
                kicker="normalized statements · literals replaced with ?"
                collapsed={isPanelCollapsed('sql')}
                onToggle={togglePanel}
              >
                <SqlTable rows={overview.sql} />
              </CollapsiblePanel>

              <CollapsiblePanel
                id="pods"
                icon={Server}
                tone="teal"
                title="Pods"
                kicker="cgroup CPU / memory · optional PHP-FPM status"
                collapsed={isPanelCollapsed('pods')}
                onToggle={togglePanel}
              >
                <PodsPanel overview={overview} />
              </CollapsiblePanel>

              <CollapsiblePanel
                id="profiling"
                icon={Flame}
                tone="teal"
                title="Function profiling"
                kicker="On-demand XHProf sampling · CPU, wall time and Zend memory"
                collapsed={isPanelCollapsed('profiling')}
                onToggle={togglePanel}
              >
                <ProfilingPanel
                  profiling={profiling}
                  busy={profileBusy}
                  error={profileError}
                  onStart={handleStartProfiling}
                  onStop={handleStopProfiling}
                />
              </CollapsiblePanel>

              <CollapsiblePanel
                id="samples"
                icon={FileWarning}
                tone="amber"
                title="Error & slow samples"
                kicker="100% sampled · newest first · max 25"
                collapsed={isPanelCollapsed('samples')}
                onToggle={togglePanel}
              >
                <SamplesTable rows={overview.samples} />
              </CollapsiblePanel>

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
