import { Database } from 'lucide-react';
import { fmtCount, fmtMs, fmtPct } from '../format.js';
import EmptyState from './EmptyState.jsx';

export default function SqlTable({ rows }) {
  if (!rows || rows.length === 0) {
    return (
      <EmptyState icon={Database}>
        No SQL digests in this range yet. Digests appear once requests with recorded queries are flushed.
      </EmptyState>
    );
  }

  return (
    <div className="table-wrap">
      <table>
        <thead>
          <tr>
            <th scope="col">Normalized SQL digest</th>
            <th scope="col" className="num">Calls</th>
            <th scope="col" className="num">Avg</th>
            <th scope="col" className="num">Total</th>
            <th scope="col" className="num">Max</th>
            <th scope="col" className="num">Slow &gt;= threshold</th>
            <th scope="col" className="share-col">Share of DB time</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => (
            <tr key={row.digest}>
              <td className="sql-digest" title={row.digest}>
                <code>{row.digest}</code>
              </td>
              <td className="num">{fmtCount(row.calls)}</td>
              <td className="num">{fmtMs(row.avg_ms)}</td>
              <td className="num">{fmtMs(row.total_ms)}</td>
              <td className="num">{fmtMs(row.max_ms)}</td>
              <td className="num">{fmtCount(row.slow_count)}</td>
              <td className="share-col">
                <div className="share-cell">
                  <div className="meter small" aria-hidden="true">
                    <span style={{ width: `${Math.min(100, Math.max(0, (Number(row.share) || 0) * 100))}%` }} />
                  </div>
                  <span className="share-value">{fmtPct(row.share)}</span>
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
