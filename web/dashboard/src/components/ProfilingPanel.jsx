import { useMemo, useState } from 'react';
import { ChartColumn, ChevronDown, Clock, Code2, Cpu, MemoryStick, Radio, Timer, X } from 'lucide-react';
import EmptyState from './EmptyState.jsx';
import { fmtBytes, fmtCount, fmtInt, fmtMs, fmtPct } from '../format.js';

const METRICS = {
  cpu: {
    label: 'CPU',
    icon: Cpu,
    selfKey: 'self_cpu_ms',
    inclusiveKey: 'inclusive_cpu_ms',
    shareKey: 'self_cpu_share',
    totalKey: 'cpu_ms',
    edgeKey: 'cpu_ms',
    fmt: fmtMs,
  },
  wall: {
    label: 'Wall time',
    icon: Timer,
    selfKey: 'self_wall_ms',
    inclusiveKey: 'inclusive_wall_ms',
    shareKey: 'self_wall_share',
    totalKey: 'wall_ms',
    edgeKey: 'wall_ms',
    fmt: fmtMs,
  },
  mem: {
    label: 'Memory',
    icon: MemoryStick,
    selfKey: 'self_mem_bytes',
    inclusiveKey: 'inclusive_mem_bytes',
    shareKey: 'self_mem_share',
    totalKey: 'mem_bytes',
    edgeKey: 'mem_bytes',
    fmt: fmtBytes,
  },
};

const SAMPLE_RATES = [
  { value: '0.01', label: '1% of requests' },
  { value: '0.05', label: '5% of requests' },
  { value: '0.25', label: '25% of requests' },
  { value: '1', label: '100% of requests' },
];

const DURATIONS = [
  { value: '1', label: '1 hour' },
  { value: '6', label: '6 hours' },
  { value: '24', label: '24 hours' },
  { value: '72', label: '3 days' },
  { value: '168', label: '7 days' },
];

const FLAME_COLORS = ['#3d7be0', '#4d82e2', '#0d9488', '#2b7a9b', '#5b8ee6', '#3670c9'];
const MAX_FLAME_DEPTH = 12;

function fmtDuration(ms) {
  const seconds = Math.max(0, Math.round((Number(ms) || 0) / 1000));
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ${seconds % 60}s`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ${minutes % 60}m`;
  return `${Math.floor(hours / 24)}d ${hours % 24}h`;
}

function timeValue(raw) {
  if (!raw) return null;
  const parsed = Date.parse(raw);
  return Number.isFinite(parsed) ? parsed : null;
}

function hashName(value) {
  let hash = 0;
  for (let index = 0; index < value.length; index += 1) {
    hash = (hash * 31 + value.charCodeAt(index)) >>> 0;
  }
  return hash;
}

function shortName(value) {
  if (value.length <= 32) return value;
  const parts = value.split(/[\\/:]+/).filter(Boolean);
  const tail = parts.slice(-2).join('\\');
  return tail.length <= 32 ? tail : `…${value.slice(-31)}`;
}

function buildFlameLevels(edges, metricKey) {
  const children = new Map();
  const childFunctions = new Set();
  for (const edge of edges || []) {
    const value = Number(edge[metricKey]) || 0;
    if (!(value > 0)) continue;
    const parent = edge.parent || 'main()';
    if (!children.has(parent)) children.set(parent, []);
    children.get(parent).push({ ...edge, parent, value });
    childFunctions.add(edge.function);
  }
  if (children.size === 0) return [];

  let rootNames = [...children.keys()].filter((name) => !childFunctions.has(name));
  if (rootNames.length === 0) {
    const ranked = [...children.keys()].sort((a, b) => {
      const sumA = children.get(a).reduce((total, edge) => total + edge.value, 0);
      const sumB = children.get(b).reduce((total, edge) => total + edge.value, 0);
      return sumB - sumA;
    });
    rootNames = ranked.slice(0, 1);
  }
  rootNames = rootNames
    .map((name) => ({
      name,
      value: children.get(name).reduce((total, edge) => total + edge.value, 0),
      calls: children.get(name).reduce((total, edge) => total + (Number(edge.calls) || 0), 0),
    }))
    .filter((root) => root.value > 0)
    .sort((a, b) => b.value - a.value)
    .slice(0, 8);
  if (rootNames.length === 0) return [];

  function buildChildren(parent, ancestors, depth) {
    if (depth >= MAX_FLAME_DEPTH) return [];
    return (children.get(parent) || [])
      .filter((edge) => !ancestors.has(edge.function))
      .sort((a, b) => b.value - a.value)
      .map((edge) => {
        const next = new Set(ancestors);
        next.add(edge.function);
        return {
          name: edge.function,
          value: edge.value,
          calls: Number(edge.calls) || 0,
          children: buildChildren(edge.function, next, depth + 1),
        };
      });
  }

  const totalRoot = rootNames.reduce((total, root) => total + root.value, 0) || 1;
  const levels = [];
  let budget = 320;

  function layout(node, x, width, depth) {
    if (budget <= 0 || depth > MAX_FLAME_DEPTH) return;
    budget -= 1;
    if (!levels[depth]) levels[depth] = [];
    levels[depth].push({ ...node, x, width, depth });

    if (node.children.length === 0) return;
    const sum = node.children.reduce((total, child) => total + child.value, 0);
    const denom = Math.max(node.value, sum) || 1;
    let cursor = x;
    for (const child of node.children) {
      const childWidth = (width * child.value) / denom;
      if (childWidth >= 0.35) layout(child, cursor, childWidth, depth + 1);
      cursor += childWidth;
    }
  }

  let cursor = 0;
  for (const root of rootNames) {
    const width = (root.value / totalRoot) * 100;
    const node = {
      name: root.name,
      value: root.value,
      calls: root.calls,
      children: buildChildren(root.name, new Set([root.name]), 1),
    };
    layout(node, cursor, width, 0);
    cursor += width;
  }
  return levels.filter((level) => level.length > 0);
}

export default function ProfilingPanel({ profiling, busy, error, onStart, onStop }) {
  const [sampleRate, setSampleRate] = useState('0.05');
  const [durationHours, setDurationHours] = useState('1');
  const [metricKey, setMetricKey] = useState('cpu');
  const metric = METRICS[metricKey];

  const nowMs = timeValue(profiling?.now) || Date.now();
  const active = profiling?.active || null;
  const selected = profiling?.selected || null;
  const session = selected?.session || active || null;
  const isActive = Boolean(active && active.stopped_at == null && (timeValue(active.expires_at) || 0) > nowMs);
  const expiresMs = timeValue(session?.expires_at);
  const startedMs = timeValue(session?.started_at);
  const lastProfileMs = timeValue(session?.last_profile_at);
  const sessions = Array.isArray(profiling?.sessions) ? profiling.sessions : [];

  const functions = useMemo(() => {
    const list = selected?.functions || [];
    return [...list].sort((a, b) => (Number(b[metric.selfKey]) || 0) - (Number(a[metric.selfKey]) || 0));
  }, [selected, metric]);

  const levels = useMemo(
    () => buildFlameLevels(selected?.edges || [], metric.edgeKey),
    [selected, metric],
  );

  function handleSubmit(event) {
    event.preventDefault();
    onStart(Number(sampleRate), Number(durationHours));
  }

  const totalValue = selected?.totals ? metric.fmt(selected.totals[metric.totalKey]) : '—';
  const hasReport = Boolean(selected && functions.length > 0);

  return (
    <div className="profiling-panel">
      {error ? (
        <div className="banner warn profile-banner" role="alert">
          {error}
        </div>
      ) : null}

      <div className="profile-toolbar">
        <div className="profile-status">
          <span className={`profile-badge ${isActive ? 'active' : 'idle'}`}>
            <span className="profile-badge-dot" aria-hidden="true" />
            {isActive ? 'Profiling active' : 'Profiling idle'}
          </span>
          {session ? (
            <span className="profile-session code" title={session.id}>
              {session.id.slice(0, 12)}… · {(Number(session.sample_rate) * 100).toLocaleString('en-US', { maximumFractionDigits: 1 })}% sample rate
            </span>
          ) : (
            <span className="profile-session">No session recorded yet</span>
          )}
          <span className="profile-meta">
            {isActive
              ? `ends in ${fmtDuration((expiresMs || nowMs) - nowMs)}`
              : expiresMs
                ? `ended ${fmtDuration(nowMs - expiresMs)} ago`
                : 'Start a session to collect XHProf function samples'}
          </span>
        </div>

        {isActive ? (
          <div className="profile-actions">
            <button type="button" className="profile-button danger" onClick={onStop} disabled={busy}>
              <X size={14} strokeWidth={2.1} aria-hidden="true" />
              {busy ? 'Stopping…' : 'Stop profiling'}
            </button>
          </div>
        ) : (
          <form className="profile-start-form" onSubmit={handleSubmit}>
            <div className="filter-group profile-field">
              <label htmlFor="profile-sample-rate">Sample rate</label>
              <span className="select-wrap">
                <select
                  id="profile-sample-rate"
                  value={sampleRate}
                  onChange={(event) => setSampleRate(event.target.value)}
                  disabled={busy}
                >
                  {SAMPLE_RATES.map((option) => (
                    <option key={option.value} value={option.value}>
                      {option.label}
                    </option>
                  ))}
                </select>
                <ChevronDown size={14} strokeWidth={2} aria-hidden="true" />
              </span>
            </div>
            <div className="filter-group profile-field">
              <label htmlFor="profile-duration">Keep collecting for</label>
              <span className="select-wrap">
                <select
                  id="profile-duration"
                  value={durationHours}
                  onChange={(event) => setDurationHours(event.target.value)}
                  disabled={busy}
                >
                  {DURATIONS.map((option) => (
                    <option key={option.value} value={option.value}>
                      {option.label}
                    </option>
                  ))}
                </select>
                <ChevronDown size={14} strokeWidth={2} aria-hidden="true" />
              </span>
            </div>
            <button type="submit" className="profile-button primary" disabled={busy}>
              <Radio size={14} strokeWidth={2.1} aria-hidden="true" />
              {busy ? 'Starting…' : 'Start profiling'}
            </button>
          </form>
        )}
      </div>

      {session ? (
        <div className="profile-stats">
          <div className="stat-tile">
            <span className="icon-tile small tone-blue" aria-hidden="true">
              <Clock size={15} strokeWidth={1.9} />
            </span>
            <div>
              <span className="stat-label">Session age</span>
              <strong>{startedMs ? fmtDuration(nowMs - startedMs) : '—'}</strong>
            </div>
          </div>
          <div className="stat-tile">
            <span className="icon-tile small tone-teal" aria-hidden="true">
              <ChartColumn size={15} strokeWidth={1.9} />
            </span>
            <div>
              <span className="stat-label">Profiles captured</span>
              <strong>{fmtInt(session.samples)}</strong>
            </div>
          </div>
          <div className="stat-tile">
            <span className="icon-tile small tone-amber" aria-hidden="true">
              <Timer size={15} strokeWidth={1.9} />
            </span>
            <div>
              <span className="stat-label">Last profile</span>
              <strong>{lastProfileMs ? `${fmtDuration(Math.max(0, nowMs - lastProfileMs))} ago` : 'waiting for first'}</strong>
            </div>
          </div>
          <div className="stat-tile">
            <span className="icon-tile small tone-slate" aria-hidden="true">
              <Code2 size={15} strokeWidth={1.9} />
            </span>
            <div>
              <span className="stat-label">Sessions stored</span>
              <strong>{fmtInt(sessions.length)}</strong>
            </div>
          </div>
        </div>
      ) : null}

      {!hasReport ? (
        <EmptyState icon={Cpu}>
          {isActive
            ? 'Waiting for the first profiled request from a worker. Profiles appear within a few seconds under traffic.'
            : 'Start a profiling session to see CPU, wall-time and memory-allocation hotspots by PHP function. Profiles are sampled and weighted, and memory reflects Zend heap allocation rather than process RSS.'}
        </EmptyState>
      ) : (
        <>
          <div className="profile-report-head">
            <div className="profile-report-total">
              <span className="kicker">Weighted profile total{selected.session?.stopped_at ? ' · past session' : ''}</span>
              <strong>{totalValue}</strong>
            </div>
            <div className="segmented profile-metrics" role="group" aria-label="Profile metric">
              {Object.entries(METRICS).map(([key, spec]) => {
                const Icon = spec.icon;
                return (
                  <button
                    key={key}
                    type="button"
                    className={`seg-button ${metricKey === key ? 'active' : ''}`}
                    aria-pressed={metricKey === key}
                    onClick={() => setMetricKey(key)}
                  >
                    <Icon size={13} strokeWidth={2} aria-hidden="true" />
                    {spec.label}
                  </button>
                );
              })}
            </div>
          </div>

          <div className="profile-columns">
            <section className="profile-block">
              <div className="profile-section-head">
                <h3>Flame graph</h3>
                <span className="kicker">width = inclusive {metric.label.toLowerCase()} · hover for details</span>
              </div>
              <div className="flame-scroll">
                <div className="flame-canvas" role="img" aria-label={`Function flame graph by ${metric.label} share`}>
                  {levels.map((level, index) => (
                    <div className="flame-level" key={index}>
                      {level.map((node) => (
                        <div
                          key={`${node.name}-${node.x}-${node.depth}`}
                          className={`flame-node ${node.width < 2.2 ? 'tiny' : ''}`}
                          style={{
                            left: `${node.x}%`,
                            width: `calc(${node.width}% - 1px)`,
                            background: FLAME_COLORS[hashName(node.name) % FLAME_COLORS.length],
                          }}
                          title={`${node.name}\nInclusive ${metric.fmt(node.value)} · calls ${fmtCount(node.calls ?? 0)}`}
                        >
                          {node.width >= 2.2 ? shortName(node.name) : ''}
                        </div>
                      ))}
                    </div>
                  ))}
                </div>
              </div>
            </section>

            <section className="profile-block">
              <div className="profile-section-head">
                <h3>Top functions</h3>
                <span className="kicker">self {metric.label.toLowerCase()} share · top {Math.min(15, functions.length)}</span>
              </div>
              <div className="table-wrap">
                <table className="profile-table">
                  <thead>
                    <tr>
                      <th>Function</th>
                      <th className="num">Self</th>
                      <th className="num">Inclusive</th>
                      <th>Share</th>
                      <th className="num">Calls</th>
                    </tr>
                  </thead>
                  <tbody>
                    {functions.slice(0, 15).map((fn) => {
                      const share = Number(fn[metric.shareKey]) || 0;
                      return (
                        <tr key={fn.function}>
                          <td>
                            <code className="function-name" title={fn.function}>
                              {shortName(fn.function)}
                            </code>
                          </td>
                          <td className="num">{metric.fmt(fn[metric.selfKey])}</td>
                          <td className="num muted-cell">{metric.fmt(fn[metric.inclusiveKey])}</td>
                          <td>
                            <span className="share-cell">
                              <span className="share-track" aria-hidden="true">
                                <span className="share-fill" style={{ width: `${Math.min(100, Math.max(0, share * 100))}%` }} />
                              </span>
                              <span className="share-value">{fmtPct(share)}</span>
                            </span>
                          </td>
                          <td className="num">{fmtCount(fn.calls ?? 0)}</td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            </section>
          </div>
        </>
      )}
    </div>
  );
}
