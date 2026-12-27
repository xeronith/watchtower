const TOKEN_KEY = 'watchtower_api_token';

export function loadToken() {
  try {
    return sessionStorage.getItem(TOKEN_KEY) || '';
  } catch {
    return '';
  }
}

export function saveToken(token) {
  try {
    sessionStorage.setItem(TOKEN_KEY, token);
  } catch {
    // Storage can be unavailable in hardened browser contexts; login still works in memory.
  }
}

export function clearToken() {
  try {
    sessionStorage.removeItem(TOKEN_KEY);
  } catch {
    // Ignore unavailable storage.
  }
}

export class ApiError extends Error {
  constructor(message, status) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
  }
}

async function apiFetch(token, path, { method = 'GET', body, signal } = {}) {
  const headers = {
    Authorization: `Bearer ${token}`,
    Accept: 'application/json',
  };
  const init = { method, headers, cache: 'no-store', signal };
  if (body !== undefined) {
    headers['Content-Type'] = 'application/json';
    init.body = JSON.stringify(body);
  }

  let response;
  try {
    response = await fetch(path, init);
  } catch (error) {
    if (error?.name === 'AbortError') throw error;
    throw new ApiError('Cannot reach the collector API.', 0);
  }

  if (response.status === 401) {
    throw new ApiError('That dashboard token was rejected by the collector.', 401);
  }
  if (!response.ok) {
    let detail = '';
    try {
      const body = await response.json();
      if (body?.error) detail = `: ${body.error}`;
    } catch {
      // Non-JSON error response; keep the status-only message.
    }
    throw new ApiError(`Collector API returned ${response.status}${detail}`, response.status);
  }
  return response.json();
}

export async function fetchOverview({ token, range, window, route, pod, signal }) {
  const params = new URLSearchParams({ range, window });
  if (route) params.set('route', route);
  if (pod) params.set('pod', pod);
  return apiFetch(token, `/api/overview?${params.toString()}`, { signal });
}

export async function fetchProfiling({ token, range, route, pod, sessionId, signal }) {
  const params = new URLSearchParams({ range });
  if (route) params.set('route', route);
  if (pod) params.set('pod', pod);
  if (sessionId) params.set('session_id', sessionId);
  return apiFetch(token, `/api/profiling?${params.toString()}`, { signal });
}

export async function startProfiling({ token, sampleRate, durationHours, label }) {
  const body = { sample_rate: sampleRate, duration_hours: durationHours };
  if (label) body.label = label;
  return apiFetch(token, '/api/profiling/start', { method: 'POST', body });
}

export async function stopProfiling({ token }) {
  return apiFetch(token, '/api/profiling/stop', { method: 'POST', body: {} });
}

export const RANGES = {
  '15m': { label: 'Last 15 min', windows: ['1m', '5m'], defaultWindow: '1m' },
  '1h': { label: 'Last 1 hour', windows: ['1m', '5m', '1h'], defaultWindow: '1m' },
  '6h': { label: 'Last 6 hours', windows: ['1m', '5m', '1h'], defaultWindow: '5m' },
  '24h': { label: 'Last 24 hours', windows: ['5m', '1h'], defaultWindow: '1h' },
};

export const WINDOW_LABELS = {
  '1m': '1 minute buckets',
  '5m': '5 minute buckets',
  '1h': '1 hour buckets',
};
