import { CircleAlert, Clock, FileWarning, TriangleAlert } from 'lucide-react';
import { fmtBytes, fmtDateTime, fmtMs, kindLabel, slowestQuery, statusClass } from '../format.js';
import EmptyState from './EmptyState.jsx';

const KIND_CLASS = {
  error: 'badge-error',
  slow: 'badge-slow',
  slow_error: 'badge-slow-error',
};

const KIND_ICON = {
  error: CircleAlert,
  slow: Clock,
  slow_error: TriangleAlert,
};

export default function SamplesTable({ rows }) {
  if (!rows || rows.length === 0) {
    return (
      <EmptyState icon={FileWarning}>
        No error or slow samples in this range. Errors and slow requests are always sampled at 100%.
      </EmptyState>
    );
  }

  return (
    <div className="table-wrap">
      <table>
        <thead>
          <tr>
            <th scope="col">Time</th>
            <th scope="col">Kind</th>
            <th scope="col">Request</th>
            <th scope="col" className="num">Status</th>
            <th scope="col" className="num">Duration</th>
            <th scope="col" className="num">Queries</th>
            <th scope="col">Slowest query</th>
            <th scope="col">Pod</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row, index) => {
            const slow = slowestQuery(row);
            const truncated = Boolean(row.details?.truncated);
            const KindIcon = KIND_ICON[row.kind] || Clock;
            return (
              <tr key={`${row.ts}-${index}`}>
                <td className="nowrap" title={row.ts}>{fmtDateTime(row.ts)}</td>
                <td>
                  <span className={`badge ${KIND_CLASS[row.kind] || 'badge-slow'}`}>
                    <KindIcon size={12} strokeWidth={2} aria-hidden="true" />
                    {kindLabel(row.kind)}
                  </span>
                </td>
                <td className="route-cell">
                  <span className="method">{row.method}</span> <code>{row.route}</code>
                  {row.route_name ? <div className="subline">{row.route_name}</div> : null}
                </td>
                <td className="num">
                  <span className={`status-pill ${statusClass(row.status)}`}>{row.status}</span>
                </td>
                <td className="num nowrap">{fmtMs(row.duration_ms)}</td>
                <td className="num nowrap">
                  {row.query_count}
                  {row.query_count > 0 ? <div className="subline">{fmtMs(row.query_total_ms)} total · {fmtMs(row.query_max_ms)} max</div> : null}
                </td>
                <td className="slow-cell" title={slow ? slow.sql : ''}>
                  {slow ? (
                    <>
                      <code>{slow.sql}</code>
                      <div className="subline">{fmtMs(slow.ms)}</div>
                    </>
                  ) : (
                    <span className="muted">none</span>
                  )}
                  {truncated ? <span className="tag" title="The packet exceeded the UDP datagram budget and lists were trimmed">truncated</span> : null}
                </td>
                <td className="nowrap">
                  {row.pod}
                  {row.namespace ? <div className="subline">{row.namespace}{row.node ? ` · ${row.node}` : ''}</div> : null}
                  <div className="subline">{fmtBytes(row.memory_bytes)} peak memory</div>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
