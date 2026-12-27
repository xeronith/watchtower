import { useMemo } from 'react';
import ChartCanvas from './ChartCanvas.jsx';
import { buildFpmChart, buildPodCpuChart, buildPodMemoryChart } from '../charts.js';
import { fmtBytes, fmtCount } from '../format.js';

export default function PodsPanel({ overview }) {
  const pods = overview.pods || [];
  const cpuChart = useMemo(() => buildPodCpuChart(overview), [overview]);
  const memoryChart = useMemo(() => buildPodMemoryChart(overview), [overview]);
  const fpmChart = useMemo(() => buildFpmChart(overview), [overview]);

  if (pods.length === 0) {
    return (
      <p className="empty">
        No pod metrics yet. The collector records cgroup CPU and memory for its own cgroup. Set <code>WATCHTOWER_CGROUP_PATH</code> or run a
        sidecar to follow an application pod exactly.
      </p>
    );
  }

  return (
    <div className="pods-layout">
      <div className="chart-grid two">
        <div className="chart-card">
          <h3>CPU usage</h3>
          <ChartCanvas {...cpuChart} height={230} />
        </div>
        <div className="chart-card">
          <h3>Memory (RSS / working set)</h3>
          <ChartCanvas {...memoryChart} height={230} />
        </div>
        {fpmChart ? (
          <div className="chart-card wide">
            <h3>PHP-FPM pool</h3>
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
