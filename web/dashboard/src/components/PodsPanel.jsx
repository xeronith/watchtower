import { useMemo } from 'react';
import { Activity, Boxes, Clock, Cpu, Gauge, MemoryStick, Server } from 'lucide-react';
import ChartCanvas from './ChartCanvas.jsx';
import EmptyState from './EmptyState.jsx';
import { buildFpmChart, buildPodCpuChart, buildPodMemoryChart } from '../charts.js';
import { fmtBytes, fmtCount, fmtInt } from '../format.js';

function StatTile({ icon: Icon, tone, label, children }) {
  return (
    <div className="stat-tile">
      <span className={`icon-tile small tone-${tone}`} aria-hidden="true">
        <Icon size={15} strokeWidth={1.9} />
      </span>
      <div className="stat-copy">
        <span className="stat-label">{label}</span>
        <strong>{children}</strong>
      </div>
    </div>
  );
}

export default function PodsPanel({ overview }) {
  const pods = overview.pods || [];
  const cpuChart = useMemo(() => buildPodCpuChart(overview), [overview]);
  const memoryChart = useMemo(() => buildPodMemoryChart(overview), [overview]);
  const fpmChart = useMemo(() => buildFpmChart(overview), [overview]);

  if (pods.length === 0) {
    return (
      <EmptyState icon={Server}>
        No pod metrics yet. The collector records cgroup CPU and memory for its own cgroup. Set <code>WATCHTOWER_CGROUP_PATH</code> or run a
        sidecar to follow an application pod exactly.
      </EmptyState>
    );
  }

  const peakCpu = pods.reduce((max, pod) => Math.max(max, Number(pod.cpu_max_millicores) || 0), 0);
  const peakMemory = pods.reduce((max, pod) => Math.max(max, Number(pod.memory_max_bytes) || 0), 0);
  const fpmPods = pods.filter((pod) => pod.fpm_active_processes != null || pod.fpm_listen_queue != null);
  const fpmActive = fpmPods.length > 0 ? fpmPods.reduce((sum, pod) => sum + (Number(pod.fpm_active_processes) || 0), 0) / fpmPods.length : null;
  const fpmQueue = fpmPods.length > 0 ? fpmPods.reduce((max, pod) => Math.max(max, Number(pod.fpm_listen_queue) || 0), 0) : null;

  return (
    <div className="pods-layout">
      <div className="pod-stats">
        <StatTile icon={Boxes} tone="blue" label="Tracked pods">
          {fmtInt(pods.length)}
        </StatTile>
        <StatTile icon={Cpu} tone="amber" label="Peak CPU">
          {fmtCount(peakCpu)} <small>mCPU</small>
        </StatTile>
        <StatTile icon={MemoryStick} tone="teal" label="Peak memory">
          {fmtBytes(peakMemory)}
        </StatTile>
        {fpmActive != null ? (
          <StatTile icon={Activity} tone="green" label="FPM active avg">
            {fmtCount(fpmActive)}
          </StatTile>
        ) : null}
        {fpmQueue != null ? (
          <StatTile icon={Clock} tone="slate" label="FPM queue peak">
            {fmtCount(fpmQueue)}
          </StatTile>
        ) : null}
      </div>

      <div className="chart-grid two">
        <div className="chart-card">
          <div className="subchart-head">
            <span className="icon-tile small tone-blue" aria-hidden="true">
              <Cpu size={15} strokeWidth={1.9} />
            </span>
            <h3>CPU usage</h3>
          </div>
          <ChartCanvas {...cpuChart} height={230} />
        </div>
        <div className="chart-card">
          <div className="subchart-head">
            <span className="icon-tile small tone-teal" aria-hidden="true">
              <MemoryStick size={15} strokeWidth={1.9} />
            </span>
            <h3>Memory (RSS / working set)</h3>
          </div>
          <ChartCanvas {...memoryChart} height={230} />
        </div>
        {fpmChart ? (
          <div className="chart-card wide">
            <div className="subchart-head">
              <span className="icon-tile small tone-green" aria-hidden="true">
                <Gauge size={15} strokeWidth={1.9} />
              </span>
              <h3>PHP-FPM pool</h3>
            </div>
            <ChartCanvas {...fpmChart} height={210} />
          </div>
        ) : null}
      </div>

      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th scope="col">Pod</th>
              <th scope="col">Namespace / node</th>
              <th scope="col" className="num">CPU avg</th>
              <th scope="col" className="num">CPU max</th>
              <th scope="col" className="num">Memory avg</th>
              <th scope="col" className="num">Memory max</th>
              <th scope="col" className="num">FPM active avg</th>
              <th scope="col" className="num">FPM queue avg</th>
            </tr>
          </thead>
          <tbody>
            {pods.map((pod) => (
              <tr key={pod.pod}>
                <td>
                  <code>{pod.pod}</code>
                </td>
                <td>
                  {pod.namespace || '-'}
                  {pod.node ? <div className="subline">{pod.node}</div> : null}
                </td>
                <td className="num">{fmtCount(pod.cpu_millicores)} mCPU</td>
                <td className="num">{fmtCount(pod.cpu_max_millicores)} mCPU</td>
                <td className="num">{fmtBytes(pod.memory_bytes)}</td>
                <td className="num">{fmtBytes(pod.memory_max_bytes)}</td>
                <td className="num">{pod.fpm_active_processes == null ? 'n/a' : fmtCount(pod.fpm_active_processes)}</td>
                <td className="num">{pod.fpm_listen_queue == null ? 'n/a' : fmtCount(pod.fpm_listen_queue)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
