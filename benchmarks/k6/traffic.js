import http from 'k6/http';

// Steady arrival-rate traffic for the Watchtower demo.
//
// TRAFFIC=mix (default) sends the README mix (~1000 RPS at RATE=1000):
//   health 50%, users 30%, orders 12%, legacy 4%, missing 2%, slow 1.2%, boom 0.8%
// TRAFFIC=health sends /health only; benchmarks/overhead.sh uses it so the
// measured tail is dominated by PHP-FPM/nginx scheduling rather than the
// deliberately random slow-report latency.

const BASE = __ENV.TARGET || 'http://app-nginx';
const TRAFFIC = __ENV.TRAFFIC || 'mix';
const RATE = Number(__ENV.RATE || 1000);
const DURATION = __ENV.DURATION || '10m';

export const options = {
  scenarios: {
    steady: {
      executor: 'constant-arrival-rate',
      rate: RATE,
      timeUnit: '1s',
      duration: DURATION,
      preAllocatedVUs: Number(__ENV.PRE_ALLOCATED_VUS || 150),
      maxVUs: Number(__ENV.MAX_VUS || 400),
      gracefulStop: '15s',
    },
  },
  thresholds: {
    // 404s (2%) and 500s (0.8%) count as failed requests in k6.
    http_req_failed: ['rate<0.05'],
    http_req_duration: ['p(99)<1500'],
  },
  summaryTrendStats: ['avg', 'min', 'med', 'max', 'p(90)', 'p(95)', 'p(99)'],
  discardResponseBodies: true,
};

function int(max) {
  return 1 + Math.floor(Math.random() * max);
}

function pickPath() {
  if (TRAFFIC === 'health') {
    return ['/health', 'health'];
  }
  const r = Math.random() * 1000;
  if (r < 500) return ['/health', 'health'];
  if (r < 800) return [`/api/users/${int(50000)}`, 'users'];
  if (r < 920) return [`/api/orders/${int(50000)}`, 'orders'];
  if (r < 960) return [`/api/legacy/report/${int(500)}`, 'legacy'];
  if (r < 980) return [`/api/missing/${int(50000)}`, 'missing'];
  if (r < 992) return ['/api/reports/daily', 'slow'];
  return ['/api/boom', 'boom'];
}

export default function () {
  const [path, route] = pickPath();
  http.get(`${BASE}${path}`, {
    tags: { route },
    timeout: '10s',
  });
}
