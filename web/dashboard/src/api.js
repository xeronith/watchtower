const TOKEN_KEY = 'watchtower_api_token';

export function loadToken() {
  try {
    return sessionStorage.getItem(TOKEN_KEY) || '';
  } catch {
    return '';
  }
}

export function saveToken(token) {
  sessionStorage.setItem(TOKEN_KEY, token);
}

export function clearToken() {
  try {
    sessionStorage.removeItem(TOKEN_KEY);
  } catch {
    // sessionStorage can be unavailable in hardened browser modes.
  }
}

export class ApiError extends Error {
  constructor(message, status) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
  }
}

export async function fetchOverview({ token, range, window, route, pod, signal }) {
  const params = new URLSearchParams({ range, window });
  if (route) params.set('route', route);
  if (pod) params.set('pod', pod);

  let response;
  try {
    response = await fetch(`/api/overview?${params.toString()}`, {
      method: 'GET',
      headers: {
        Authorization: `Bearer ${token}`,
        Accept: 'application/json',
      },
      cache: 'no-store',
      signal,
    });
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
      if (body && typeof body.error === 'string') detail = `: ${body.error}`;
    } catch {
      // ignore non-JSON error bodies
    }
    throw new ApiError(`Collector API returned ${response.status}${detail}`, response.status);
  }

  return response.json();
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
