# Laravel 13 integration

The agent is a plain Composer library. It requires PHP 8.3+ and
`illuminate/support ^13.0`, registers itself through Laravel package
auto-discovery, and adds three things to an application:

1. a terminable global middleware (`Watchtower\Laravel\Middleware\RecordRequest`),
2. a listener on `Illuminate\Database\Events\QueryExecuted`,
3. one non-blocking UDP socket to the collector.

Nothing else is installed, no service is required in `bootstrap/providers.php`,
and no request ever waits on the collector.

## 1. Install the package

From a local path (monorepo checkout):

```json
{
  "repositories": [
    { "type": "path", "url": "packages/laravel-agent", "options": { "symlink": true } }
  ]
}
```

```bash
composer require watchtower/laravel-agent:*
```

Composer discovers `Watchtower\Laravel\WatchtowerServiceProvider` via the
`extra.laravel.providers` entry in the package's `composer.json`.

## 2. Publish the config (optional)

```bash
php artisan vendor:publish --tag=watchtower-config
```

This writes `config/watchtower.php`. Every value is read from the environment,
so you can skip publishing and configure everything with env vars only. If you
use `php artisan config:cache`, remember that env values are frozen at cache
time: re-run `config:cache` after changing any `WATCHTOWER_*` or
`NIGHTWATCH_OSS_ENABLED` variable.

## 3. Register the middleware

The middleware is terminable: `handle()` only starts an in-memory accumulator
and forwards the response untouched; `terminate()` runs after the response has
been sent to the client, encodes the packet, and hands it to the UDP socket.

Global registration in Laravel 13's `bootstrap/app.php` (recommended, so 404s
and unmatched paths are recorded too):

```php
<?php

use Illuminate\Foundation\Application;
use Illuminate\Foundation\Configuration\Exceptions;
use Illuminate\Foundation\Configuration\Middleware;
use Watchtower\Laravel\Middleware\RecordRequest;

return Application::configure(basePath: dirname(__DIR__))
    ->withRouting(
        web: __DIR__.'/../routes/web.php',
        api: __DIR__.'/../routes/api.php',
        commands: __DIR__.'/../routes/console.php',
        health: '/up',
    )
    ->withMiddleware(function (Middleware $middleware): void {
        $middleware->append(RecordRequest::class);
    })
    ->withExceptions(function (Exceptions $exceptions): void {
        //
    })->create();
```

The service provider also registers a `watchtower` alias, so you can scope it
to specific routes instead:

```php
->withMiddleware(function (Middleware $middleware): void {
    $middleware->alias(['watchtower' => \Watchtower\Laravel\Middleware\RecordRequest::class]);
})
```

```php
Route::middleware('watchtower')->group(function () {
    Route::get('/api/orders/{order}', [OrderController::class, 'show']);
});
```

The middleware is resolved with `method_exists($instance, 'terminate')` by the
HTTP kernel, which instantiates it from the container — the same singleton
`Agent` the query listener feeds. `terminate()` only emits when the current
request is still recording, so requests that threw or were aborted earlier are
not double-counted.

## 4. Configure via environment

| Variable | Default | Meaning |
| --- | --- | --- |
| `NIGHTWATCH_OSS_ENABLED` | `true` | Master opt-out switch. `false` makes the middleware a no-op and stops the sender and query listener from being wired. |
| `WATCHTOWER_COLLECTOR_HOST` | `127.0.0.1` | Collector address. **Must be an IPv4/IPv6 literal.** Hostnames are rejected with `InvalidArgumentException` so no DNS lookup can happen on the request path. On Kubernetes use `status.hostIP`; in compose use the collector's static IP. |
| `WATCHTOWER_COLLECTOR_PORT` | `9109` | Collector UDP port. |
| `WATCHTOWER_SAMPLE_RATE` | `0.05` | Fraction of ordinary 2xx/3xx requests that are sent. Errors, 4xx and slow requests are always sent. Clamped to `[1e-6, 1]`. |
| `WATCHTOWER_SLOW_REQUEST_MS` | `500` | A request at or above this duration is "slow" and always sampled. |
| `WATCHTOWER_SLOW_QUERY_MS` | `100` | A single query at or above this duration is a slow-query sample and makes the request always sampled. |
| `WATCHTOWER_MAX_PAYLOAD_BYTES` | `1400` | Datagram budget (clamped to 300..1400). Lists are trimmed to fit. |
| `WATCHTOWER_MAX_DIGESTS` | `12` | Distinct normalized SQL digests kept per request (0..20). Totals/counts still include queries beyond the cap. |
| `WATCHTOWER_MAX_SLOW_SAMPLES` | `5` | Slowest slow-query samples kept per request (0..10). With `0` no samples are attached, but slow queries still force sampling. |
| `WATCHTOWER_RECORD_QUERIES` | `true` | Attach the `QueryExecuted` listener. Disable to skip normalization entirely. |
| `POD_NAME` | hostname | Pod identity attached to packets. Use the downward API in Kubernetes. |
| `NAMESPACE` | empty | Kubernetes namespace attached to packets. |
| `NODE_NAME` | `HOST_IP` or empty | Node identity attached to packets. |
| `WATCHTOWER_DEBUG` | `false` | Log sender setup failures locally. Request data is never logged. |

If the host is not an IP literal, the port is invalid, or the UDP socket cannot
be opened, the provider disables sending (optionally logging the reason) and
the application keeps working. The same fail-open rule applies to every method
called on the request path.

## 5. What is recorded

- HTTP method (sanitized to `A-Z`, otherwise `OTHER`) and status code.
- Route template from `$request->route()->uri()` (for example
  `api/users/{id}`) and optional route name. When no route matched (404s), the
  path is normalized instead: numeric and UUID segments become `{id}`, 16+
  hex-character segments become `{hash}`, at most 12 segments, control
  characters stripped.
- Request wall time (monotonic clock from `handle()` to `terminate()`), peak
  memory (`memory_get_peak_usage(true)`).
- Per-request query totals and up to 12 SQL digests. SQL is normalized inside
  the application before it is stored: string literals, numbers, placeholders
  and dollar-quoted bodies become `?`, comments are removed, keywords are
  lowercased, identifier quoting with backticks is preserved, and
  `in (?, ?, ?)` collapses to `in (?)`. Double-quoted tokens also become `?`
  (they are string literals in MySQL's default mode), so Postgres/SQLite
  double-quoted identifiers are collapsed too. Bindings, raw literals and raw
  path parameters never leave the process.
- At most the five slowest queries (>= `WATCHTOWER_SLOW_QUERY_MS`, default 100 ms).

Not recorded, by design: distributed traces, log shipping, session replay,
headers, cookies, user identifiers, request/response bodies, SQL bindings.

## 6. Failure and reset semantics

- Every accumulator lives on one singleton `Agent`. `beginRequest()` resets all
  of it before starting, and the first line of `beginRequest()` does so even
  when the previous request never finished (fatal error, killed worker).
- `finishRequest()` is idempotent and resets state in a `finally` block.
- When an exception propagates, the middleware emits immediately (the
  terminable call is then a no-op because the request is already finished) and
  rethrows. If the exception exposes a `getStatusCode()` in 400..599 (Laravel's
  HTTP exceptions such as 404/403, `ValidationException` 422), that status is
  emitted and, being < 500, is not counted as an error; any other exception is
  marked failed and emitted as a 500.
- Emitting is try/catch-wrapped; a closed socket, full kernel buffer, or an
  exception from the emitter never reaches the application response.
- The UDP socket is non-blocking and connected once. `send()` never retries and
  never reads. There is no synchronous HTTP, no database write and no blocking
  socket operation on the request path.

## 7. Verifying locally

1. Point the app at a running collector and enable debug logging:
   `NIGHTWATCH_OSS_ENABLED=true WATCHTOWER_COLLECTOR_HOST=172.28.0.10 WATCHTOWER_DEBUG=true`.
2. Send a few requests, then open the dashboard or query the API:

   ```bash
   curl -sS -H 'Authorization: Bearer dev-dashboard-token' \
     'http://127.0.0.1:9110/api/overview?range=15m&window=1m' | jq '.summary'
   ```

3. Packets are flushed to Postgres every `WATCHTOWER_FLUSH_INTERVAL` (2 s by
   default), and bucket boundaries are aligned to the chosen window, so allow a
   few seconds before comparing counts.

## 8. Kubernetes

See `deploy/k8s/examples/app-instrumentation.yaml`. The important values are
`WATCHTOWER_COLLECTOR_HOST` from `status.hostIP`, `WATCHTOWER_COLLECTOR_PORT`
matching the DaemonSet's `hostPort` (9109), and `POD_NAME`/`NAMESPACE`/`NODE_NAME`
from the downward API so the dashboard can filter by pod.

## 9. Limits

- Built for PHP-FPM / traditional per-request lifecycles. It has no tracing
  spans, no log pipeline and no session replay.
- App-pod CPU/RSS charts come from the collector's cgroup sampler, which reads
  the cgroup the collector process lives in. A node-wide DaemonSet shows the
  collector's own footprint; accurate application-pod CPU/RSS needs the
  collector as a sidecar in the app pod or `WATCHTOWER_CGROUP_PATH` pointed at
  that pod's cgroup.
- The collector host must be an IP literal; service DNS names are refused on
  purpose. Resolve the collector address at deploy time (static IP, `hostIP`,
  or Service `clusterIP`).

## 10. Optional function profiling (XHProf)

Set up runtime-controlled profiling by installing XHProf in the PHP image (`pecl install xhprof-2.3.10 && docker-php-ext-enable xhprof`) and pointing the agent at the collector HTTP API:

```dotenv
WATCHTOWER_PROFILING_ENABLED=true
WATCHTOWER_PROFILING_DRIVER=xhprof
WATCHTOWER_PROFILING_CONTROL_URL=http://collector:9110/v1/profiling/control
WATCHTOWER_PROFILING_INGEST_URL=http://collector:9110/v1/profiles
WATCHTOWER_INGEST_TOKEN=change-me
# optional tuning
WATCHTOWER_PROFILING_CACHE_TTL=3
WATCHTOWER_PROFILING_TIMEOUT=0.6
WATCHTOWER_PROFILING_MAX_EDGES=300
```

Open the dashboard **Function profiling** panel, choose a sample rate (1%, 5%, 25% or 100%) and duration (1 hour to 7 days), then start. The panel shows active session status, sampled profiles, a flame graph and a top-functions table for CPU, wall time and memory. You can also drive it with `POST /api/profiling/start` (`{"sample_rate":0.05,"duration_hours":1}`), `POST /api/profiling/stop`, and `GET /api/profiling?range=15m`.

Profiles are weighted by `1 / sample_rate`; a 5% session is statistically representative without profiling every request. Memory values are Zend heap allocations attributed to PHP call edges, not total process RSS. Profiling is fail-open and sends profiles after the HTTP response, so missing extensions, collector errors or expired sessions never fail a user request. Profile rollups are retained with `WATCHTOWER_SAMPLE_RETENTION_DAYS`.
