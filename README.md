# Watchtower

Open-source, low-overhead observability for Laravel + PHP-FPM on Kubernetes.

A Laravel Composer agent accumulates request, SQL and runtime facts in memory
and, after the response has been sent, emits **one UDP datagram (<= 1400 bytes)**
per sampled request. A Go collector DaemonSet receives datagrams on each node,
aggregates them in memory, writes 1/5-minute/hour rollups and samples to
Postgres, and serves a small read-only API for a React dashboard.

Designed for roughly 1,000 requests per second per cluster with negligible
request-path cost, fail-open by construction, and a tiny operational surface.

## Scope

In scope:

- Inbound HTTP traffic: RPS, status codes, normalized route, latency percentiles
- Database work: normalized SQL digests, call counts, total/max duration, slow
  query samples
- Runtime: pod/FPM CPU and RSS, PHP-FPM active processes and listen queue
- Sampling: 100% of errors and slow requests, configurable rate for 2xx/3xx

Explicitly out of scope: distributed tracing, log shipping, session replay,
request/response bodies, headers, cookies, user identifiers, SQL bindings.

## Architecture

```text
 Laravel app (PHP-FPM)                         node-local collector (Go DaemonSet)
 +---------------------------+                 +------------------------------------------+
 | RecordRequest middleware  |   UDP/9109      | ingest.UDP  --parse/validate--> ring     |
 | QueryExecuted listener    | --------------->|   (non-blocking, 4 MiB read buffer)      |
 | Agent accumulators        | <=1400 B JSON   |        | every 2 s                      |
 | UdpSender (non-blocking)  |                 |        v                                 |
 +---------------------------+                 | rollup.Batch (1m buckets, histograms)    |
                                               |        |                                 |
 /sys/fs/cgroup + FPM /status --every 5 s----->| store.Postgres  --> Postgres 16          |
                                               |        |                                 |
                                               | api (GET /api/overview, Bearer auth)     |
                                               +--------|---------------------------------+
                                                        v
                                        React dashboard (nginx, static + API proxy)
```

### Packet format (version 1)

Compact JSON, keys chosen to fit one datagram:

```json
{"v":1,"pod":"demo-app-0","ts":1798356440754,"m":"GET","route":"api/users/{id}",
 "status":200,"duration_ms":3.812,"mem_bytes":2097152,"weight":1,
 "query_count":3,"query_total_ms":2.4,"query_max_ms":1.1,
 "ns":"demo","node":"demo-node","route_name":"users.show",
 "queries":[{"sql":"select * from users where id = ? limit ?","count":1,"total_ms":0.8,"max_ms":0.8}],
 "slow_queries":[{"sql":"...","ms":120.5}],"error":true,"slow_request":true,"truncated":true}
```

The collector validates every field, clamps values, rejects trailing JSON and
datagrams over 1400 bytes, and ignores packets whose timestamp is more than
5 minutes off the collector clock.

## Quick start (docker compose demo)

Requirements: Docker with Compose v2, about 2 GB free RAM, ports 8080, 8081
and 127.0.0.1:9110 free. Everything runs locally with synthetic traffic; no
cloud account, registry or cluster is touched.

```bash
docker compose up -d --build
```

| Service | Address | Notes |
| --- | --- | --- |
| Dashboard | http://localhost:8080 | Sign in with `dev-dashboard-token` |
| Collector API | http://127.0.0.1:9110 | `Authorization: Bearer dev-dashboard-token` |
| Mock app (nginx) | http://localhost:8081 | PHP-FPM + agent, no Laravel needed |
| Postgres | internal only (`172.28.0.14:5432`) | dev credentials `watchtower`/`watchtower` |

The `loadgen` service (k6, 1000 RPS constant arrival rate) starts immediately
and sends this mix:

| Route | Share | RPS | Behaviour |
| --- | --- | --- | --- |
| `GET /health` | 50% | 500 | 200, no queries |
| `GET /api/users/{id}` | 30% | 300 | 200, 3 queries (~3 ms) |
| `GET /api/orders/{id}` | 12% | 120 | 200, 4 queries (~6 ms) |
| `GET /api/legacy/report/{id}` | 4% | 40 | 200, 3 slow-ish queries (~70 ms total, below slow thresholds) |
| `GET /api/missing/{id}` | 2% | 20 | 404 (always sampled, weight 1, not an error) |
| `GET /api/reports/daily` | 1.2% | 12 | 200, one 560-700 ms query (slow request, slow query, weight 1) |
| `GET /api/boom` | 0.8% | 8 | 500 from a simulated exception (error, weight 1) |

Synthetic SQL literals vary per request on purpose; the agent normalizes them
so each route produces one small set of digests. Wait 10-15 seconds after
startup for the first flushes and cgroup samples, then open the dashboard.

```bash
# Raw API check
curl -sS -H 'Authorization: Bearer dev-dashboard-token' \
  'http://127.0.0.1:9110/api/overview?range=15m&window=1m' | jq '.summary'

# Offline self-check of the mock app (no collector needed)
docker compose run --rm --no-deps --entrypoint php app selftest.php

# Stop everything (add -v to drop the Postgres volume)
docker compose down
```

The demo tokens (`dev-dashboard-token`, `dev-ingest-token`) and Postgres
password are local placeholders. The compose file binds all host ports to
127.0.0.1 and gives the collector a static IP (`172.28.0.10`) because the agent
refuses hostnames.

### What the demo dashboard shows

- **Summary cards**: weighted RPS, 5xx + exception error rate, p50/p95/p99
  latency (histogram upper bounds), DB time share, DB query count.
- **Traffic** and **Status codes**: per-bucket request rate and a stacked
  status-class breakdown scaled to the same weighted rate.
- **Latency & database share**: p50/p95/p99 plus DB time as a share of request
  wall time on a right-hand axis.
- **Top SQL digests**: calls, average, total, max, slow count and share of DB
  time for normalized statements.
- **Pods**: CPU millicores, memory, and PHP-FPM active processes / listen
  queue. In the compose demo the collector samples its own cgroup, so these
  charts show the collector's footprint (its overhead), not the mock app's.
- **Error & slow samples**: 100%-sampled requests, newest first (max 25), with
  slowest query, peak memory and a `truncated` tag when the datagram budget
  forced trimming.

Range (`15m`, `1h`, `6h`, `24h`), bucket size (`1m`, `5m`, `1h`), route and pod
filters are in the filter bar. The dashboard polls every 5 seconds and keeps
the bearer token only in `sessionStorage`.

## Repository layout

```text
packages/laravel-agent/   Composer package: Agent, Sampler, SqlNormalizer, UdpSender,
                          terminable middleware, service provider, config, PHPUnit tests
cmd/collector/            Collector entrypoint + multi-stage Dockerfile
internal/                 model, ring, rollup, cgroup, fpm, ingest, store, api, httpx
migrations/               Embedded SQL migrations and partition helpers
web/dashboard/            React 19 + Vite + Chart.js dashboard, nginx config, Dockerfile
deploy/k8s/               Namespace, ConfigMap, DaemonSet + Service, example secret/app wiring
demo/                     Mock PHP-FPM app + nginx config for the compose demo
benchmarks/               k6 traffic script, overhead script, summary compare tool
docs/integration.md       Laravel 13 setup, env reference, failure semantics
docker-compose.yml        Full local demo
```

## Laravel 13 agent

Full setup and failure semantics: [`docs/integration.md`](docs/integration.md).
Short version:

```bash
composer require watchtower/laravel-agent:*
php artisan vendor:publish --tag=watchtower-config   # optional
```

```php
// bootstrap/app.php
->withMiddleware(function (Middleware $middleware): void {
    $middleware->append(\Watchtower\Laravel\Middleware\RecordRequest::class);
})
```

Environment variables:

| Variable | Default | Notes |
| --- | --- | --- |
| `NIGHTWATCH_OSS_ENABLED` | `true` | Set `false` to turn the agent off completely. |
| `WATCHTOWER_COLLECTOR_HOST` | `127.0.0.1` | IPv4/IPv6 literal only; hostnames are rejected (no DNS on the request path). |
| `WATCHTOWER_COLLECTOR_PORT` | `9109` | UDP port. |
| `WATCHTOWER_SAMPLE_RATE` | `0.05` | Ordinary 2xx/3xx sampling rate. |
| `WATCHTOWER_SLOW_REQUEST_MS` | `500` | Slow request threshold (inclusive). |
| `WATCHTOWER_SLOW_QUERY_MS` | `100` | Slow query threshold (inclusive). |
| `WATCHTOWER_MAX_PAYLOAD_BYTES` | `1400` | Clamped to 300..1400. |
| `WATCHTOWER_MAX_DIGESTS` | `12` | 0..20 distinct digests per request. |
| `WATCHTOWER_MAX_SLOW_SAMPLES` | `5` | 0..10 slowest query samples per request; `0` keeps none, but slow queries still force sampling. |
| `WATCHTOWER_RECORD_QUERIES` | `true` | Attach `QueryExecuted` listener. |
| `WATCHTOWER_DEBUG` | `false` | Log socket setup problems only. |
| `POD_NAME`, `NAMESPACE`, `NODE_NAME` | hostname / empty / `HOST_IP` | Packet attribution. |

Request-path guarantees:

- `handle()` calls `beginRequest()` (which resets every accumulator) and
  returns `$next($request)` untouched.
- `terminate()` encodes and sends the packet after the response. When an
  exception propagates, the middleware emits the packet immediately (with its
  weight-1 sampling) and rethrows: HTTP exceptions such as 404, 403 or 422 keep
  the status code Laravel renders and stay client errors, while any other
  exception becomes a failed 500.
- SQL is normalized in-process (`SqlNormalizer`): string literals, numbers,
  placeholders, comments and dollar-quoted bodies collapse to `?`; keywords
  are lowercased; `in (?, ?)` becomes `in (?)`; digests are capped at 240 bytes.
- There are no synchronous HTTP calls, database writes, socket reads, retries
  or DNS lookups on the request path. Every failure path is swallowed.
- The singleton accumulator cannot leak state across requests: `beginRequest()`
  resets first, `finishRequest()` is idempotent and resets in `finally`, and
  state from a request that died before finishing is discarded on the next one.

### Sampling

- 2xx/3xx requests without slow queries: emitted with probability `r`
  (`WATCHTOWER_SAMPLE_RATE`), each with `weight = 1/r`.
- 4xx, 5xx, exceptions, requests >= `slow_request_ms`, and requests with any
  query >= `slow_query_ms`: always emitted with `weight = 1`.
- 4xx is always sampled for visibility but is **not** counted as an error.
  Error rate = weight of 5xx/exceptions divided by weight of all requests.

## Collector

One static Go binary (`cmd/collector/Dockerfile`, distroless nonroot). It
serves three things: UDP ingest on `:9109`, HTTP API on `:9110`, and a 5-second
cgroup/FPM sampler.

| Variable | Default | Notes |
| --- | --- | --- |
| `WATCHTOWER_DATABASE_URL` | required | Postgres URL. Migrations and partitions run at startup. |
| `WATCHTOWER_API_TOKEN` | required | Bearer token for `/api/overview`. Empty token refuses to start. |
| `WATCHTOWER_INGEST_TOKEN` | empty | Optional bearer token for `POST /v1/ingest`; empty returns 404 there. |
| `WATCHTOWER_UDP_ADDR` | `:9109` | UDP listen address. |
| `WATCHTOWER_HTTP_ADDR` | `:9110` | HTTP listen address. |
| `WATCHTOWER_RING_CAPACITY` | `65536` | Bounded ring between receiver and flusher. |
| `WATCHTOWER_FLUSH_INTERVAL` | `2s` | Rollup flush cadence (>= 100ms). |
| `WATCHTOWER_SAMPLE_INTERVAL` | `5s` | cgroup/FPM sample cadence (>= 100ms). |
| `WATCHTOWER_CGROUP_PATH` | `/sys/fs/cgroup` | cgroup directory to sample. |
| `WATCHTOWER_FPM_STATUS_URL` | empty | FPM `?json` status URL scraped with each sample. |
| `POD_NAME`, `NAMESPACE`, `NODE_NAME` | hostname / `default` / `HOST_IP` | Labels written to `pod_metrics`. |
| `WATCHTOWER_ROLLUP_RETENTION_DAYS` | `30` | Rollup partitions kept. |
| `WATCHTOWER_SAMPLE_RETENTION_DAYS` | `7` | Sample/pod-metric partitions kept. |
| `WATCHTOWER_DB_MAX_CONNS` | `4` | Pool size, 1..64. |
| `WATCHTOWER_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error`. |

HTTP endpoints:

- `GET /healthz` — liveness, no auth.
- `GET /readyz` — pings Postgres, no auth.
- `GET /api/overview` — dashboard JSON, `Authorization: Bearer <token>`.
  Query params: `range=15m|1h|6h|24h` (default `15m`),
  `window=1m|5m|1h` (default `1m` for 15m/1h, `5m` for 6h, `1h` for 24h;
  must not exceed `range`, at most 400 buckets), optional `route` (<= 200
  chars) and `pod` (<= 128 chars); control characters are rejected.
  Response sections: `summary`, `series`, `statuses`, `status_series`, `sql`,
  `samples`, `pods`, `filters`, `latency_bucket_bounds_ms`.
- `POST /v1/ingest` — optional batch ingest for non-FPM producers, same token
  scheme as `/api/overview` but with `WATCHTOWER_INGEST_TOKEN`: body
  `{"packets":[...]}` up to 1 MiB and 1000 packets, returns
  `202 {"accepted":n,"dropped":m}`. The Laravel agent never calls it.

Storage and rollups:

- Tables are daily `RANGE`-partitioned on UTC day:
  `request_rollups`, `sql_rollups`, `request_samples`, `pod_metrics`.
  `EnsurePartitions` keeps offsets -1..+3 days at startup and hourly; older
  partitions are dropped according to retention (1-hourly maintenance loop).
- Rollup windows: `1m`, `5m`, `1h`. The API reads `1m` for short ranges and
  fans out to wider windows for long ones.
- Latency buckets are upper bounds in ms:
  `1, 2, 3, 5, 7.5, 10, 15, 20, 30, 40, 50, 75, 100, 150, 200, 300, 500, 750,
  1000, 1500, 2000, 3000, 5000, 10000, 30000` plus overflow. Percentiles are
  the **upper bound** of the bucket containing the rank (p99 of 80 ms means
  "p99 <= 80 ms"); overflow falls back to the observed max. For example an
  800 ms request reports p99 = 1000 ms.
- Current-bucket RPS divides by elapsed seconds in the partial bucket. Summary
  RPS divides weighted requests by time from the first bucket with data to
  `min(now, lookback end)`, minimum 1 s.

Storage is best-effort by design: the flusher pops the ring, builds a batch and
upserts it. If Postgres is unavailable the popped batch is logged and dropped
so memory stays bounded; incoming UDP keeps flowing.

## On-demand function profiling

CPU and memory can be broken down by PHP function with the optional [XHProf](https://pecl.php.net/package/xhprof) extension. Profiling is off by default and is controlled at runtime from the dashboard **Function profiling** panel or the collector API, so you can start a session when latency or CPU is high and leave it running for hours or days without redeploying.

- XHProf samples weighted CPU time, wall time and Zend heap allocations per call edge (`parent -> function`). Memory is Zend heap usage, not process RSS; shared memory, OPcache and extensions are not attributed to PHP functions.
- The Laravel agent polls `GET /v1/profiling/control` (cached for a few seconds in a shared temp file so FPM workers do not add a request to every call). When a session is active it profiles each request with probability `sample_rate`, weights the profile by `1 / sample_rate`, and posts compact profile edges to `POST /v1/profiles` after the response is sent.
- Profiling is fail-open: without the extension, without ingest configuration, or on network errors, requests continue normally.
- Sessions have a driver, sample rate and expiry (1 hour to 7 days). Starting a new session stops the previous active one. Raw profiles are stored in the daily partitioned `profile_rollups` table and retained with `WATCHTOWER_SAMPLE_RETENTION_DAYS`.

Agent environment variables for the example image:

| Variable | Default | Notes |
| --- | --- | --- |
| `WATCHTOWER_PROFILING_ENABLED` | `true` | Set to `false` to disable polling entirely |
| `WATCHTOWER_PROFILING_DRIVER` | `xhprof` | Only `xhprof` is supported |
| `WATCHTOWER_PROFILING_CONTROL_URL` | empty | e.g. `http://collector:9110/v1/profiling/control`; empty disables profiling |
| `WATCHTOWER_PROFILING_INGEST_URL` | empty | e.g. `http://collector:9110/v1/profiles` |
| `WATCHTOWER_INGEST_TOKEN` | empty | Must match collector `WATCHTOWER_INGEST_TOKEN` |
| `WATCHTOWER_PROFILING_CACHE_TTL` | `3` | Seconds between control polls per worker (0-60) |
| `WATCHTOWER_PROFILING_TIMEOUT` | `0.6` | Control/profile HTTP timeout in seconds (0.05-5) |
| `WATCHTOWER_PROFILING_MAX_EDGES` | `300` | Maximum edges kept per profile |

Dashboard API for managing sessions (Bearer `WATCHTOWER_API_TOKEN`):

- `POST /api/profiling/start` with `{"sample_rate": 0.05, "duration_hours": 1}` (rate `0 < r <= 1`, duration up to 168 hours)
- `POST /api/profiling/stop`
- `GET /api/profiling?range=15m&route=&pod=&session_id=` returns sessions plus inclusive/self CPU, wall time and memory by function and call edge.

Install XHProf in your PHP image, for example `pecl install xhprof-2.3.10 && docker-php-ext-enable xhprof`. The demo image already does this. The dashboard panel groups sampled edges into a flame graph and a top-functions table with CPU, wall time and memory switches.

## Kubernetes

```bash
kubectl apply -f deploy/k8s/namespace.yaml -f deploy/k8s/configmap.yaml -f deploy/k8s/collector.yaml
kubectl -n watchtower create secret generic watchtower-collector \
  --from-literal=WATCHTOWER_DATABASE_URL='postgres://...' \
  --from-literal=WATCHTOWER_API_TOKEN="$(openssl rand -hex 32)" \
  --from-literal=WATCHTOWER_INGEST_TOKEN="$(openssl rand -hex 32)"
# build/push the collector image, then set image: in collector.yaml (REPLACE_COLLECTOR_IMAGE)
```

- `collector.yaml`: ServiceAccount (no token automounted), DaemonSet on every
  node with `hostPort 9109/udp`, nonroot, read-only root FS, dropped
  capabilities, HTTP readiness/liveness probes, 50m CPU / 64Mi requests, and a
  ClusterIP Service for the API.
- In-cluster apps set `WATCHTOWER_COLLECTOR_HOST` from `status.hostIP`
  (`deploy/k8s/examples/app-instrumentation.yaml`) so each pod talks to its
  own node's collector without DNS.
- Credentials: copy `deploy/k8s/examples/secret.example.yaml`, replace every
  `REPLACE_*`, and apply it from outside the repository. The `examples/`
  subdirectory is intentionally not covered by `kubectl apply -f deploy/k8s/`.
- Expose the API through your own ingress (TLS + auth in front) or reach the
  ClusterIP Service from the dashboard pod/nginx.
- The collector needs no RBAC and no host mounts. Its cgroup sampler reads the
  collector pod's own cgroup, so pod charts show the collector. For accurate
  app-pod CPU/RSS use a sidecar collector in the app pod or set
  `WATCHTOWER_CGROUP_PATH` to that pod's cgroup directory (see ConfigMap).

## Performance benchmark

`benchmarks/overhead.sh` compares request latency with the agent disabled and
enabled using the compose demo:

```bash
./benchmarks/overhead.sh            # 60 s per phase, /health traffic at 1000 RPS
DURATION=120s RATE=1500 ./benchmarks/overhead.sh
```

It stops the background load generator, recreates `app` + `app-nginx` with
`NIGHTWATCH_OSS_ENABLED=false` and `=true`, runs k6 via one-shot containers
writing `benchmarks/results/overhead-off.json` and `overhead-on.json`, then
calls `go run ./benchmarks/compare` to compare `http_req_duration` p(99). The
script exits non-zero when the p99 increase exceeds `MAX_DELTA_MS` (default
0.5 ms). Use `METRIC=med` or `TRAFFIC=mix` to compare another statistic or the
full traffic mix. The default `health` profile keeps the tail free of the
demo's deliberately random slow-report sleeps.

The benchmark mirrors Laravel on PHP-FPM: each request resolves a fresh agent
(and its non-blocking UDP socket), and the packet is encoded and sent only
after `fastcgi_finish_request()` has released the response. k6's
`http_req_duration` therefore covers the instrumentation work before the
response is flushed (agent setup, request/query bookkeeping), not packet
encoding or the UDP send, which are off the client's critical path.

No benchmark numbers are checked in; run the script on the hardware you care
about (results are written to `benchmarks/results/` and git-ignored).

## Sampling accuracy, UDP loss and truncation

**Estimator.** Each emitted packet represents `weight` requests: `1/r` for
ordinary sampled 2xx/3xx traffic, `1` for always-sampled requests (4xx, 5xx,
exceptions, slow requests/queries). The collector sums weights for requests,
histograms, SQL totals and DB time. This Horvitz-Thompson estimator is unbiased
for request counts, latency distributions and SQL volumes. Error rate and slow
rates are unaffected by sampling because those requests are never dropped (the
only sampling-related error would be request loss in transit, which affects the
numerator and denominator alike).

**Variance.** Sampling error shrinks as more ordinary requests arrive. With
rate `r` and `N` ordinary requests in a bucket, the estimated count has
relative standard deviation `sqrt((1-r)/(r*N))`. At `r = 0.05` and 1000 RPS
(950 ordinary requests/s, ~48 samples/s), a 1-minute bucket has a relative
standard deviation of about 1.9% for request counts; a single 5-second current
bucket is much noisier. Set `WATCHTOWER_SAMPLE_RATE=1` when exact counts matter
more than savings. Rates are clamped to `[1e-6, 1]` and weights to `1e6`.

**Latency precision is bucket precision.** Histogram bounds are coarse at the
top (500, 750, 1000, 1500, 2000, 3000, 5000, 10000, 30000 ms), so p99 is
reported as a bucket upper bound and cannot distinguish 800 ms from 1000 ms.
The observed max is kept separately.

**UDP is fire-and-forget.** Datagrams can be lost when (a) the kernel send or
receive buffer is full, (b) the collector is restarting, or (c) the collector's
ring is full during a storage stall. The agent never retries, never blocks and
never reads; `UdpSender::send()` returning `false` is simply dropped. In the
collector, the socket read buffer is requested at 4 MiB (best effort) and the
ring evicts the **oldest** packet when full, so bursts and short Postgres
outages do not stall ingest; a batch that fails to flush is dropped, not
retried. Loss is silent to the application and lowers all weighted totals
together: ratios (error rate, latency distribution, DB time share) stay
approximately valid while absolute RPS is underestimated. The collector logs
`udp_received`, `udp_dropped` (malformed/oversized), and `ring_dropped` in its
final log line and debug flushes; there is no per-second drop metric in the
dashboard.

**Truncation.** Every sample is one datagram, capped at 1400 bytes so it stays
under a typical 1500-byte MTU and avoids IP fragmentation. When JSON exceeds
the limit the agent trims, in order: the digest with the lowest `max_ms`
(tie: lowest `total_ms`), then the least-slow slow-query sample; if still too
large it drops `route_name`, shrinks the route, and finally drops
`ns`/`node`. Any trimming sets `truncated: true`, shown as a tag on sample
rows. Counts (`query_count`, `query_total_ms`, `query_max_ms`) always describe
the whole request even when lists were trimmed; digests beyond
`WATCHTOWER_MAX_DIGESTS` (default 12) are omitted from the list but still
counted in totals. With defaults a typical packet is 500-750 bytes and fits
without truncation. Datagrams larger than 1400 bytes and malformed JSON are
rejected by the collector.

**UDP has no authentication.** Anyone who can send UDP to port 9109 can inject
packets. Run the collector on a trusted network segment or restrict UDP 9109
with a NetworkPolicy / host firewall to application pods. The HTTP API and
optional batch ingest use bearer tokens compared in constant time; the
dashboard never receives the ingest token.

## Security notes

- Never commit `.env`, tokens, kubeconfigs or production dumps; `.gitignore`
  excludes them, and all checked-in credentials are explicit local placeholders
  (`dev-dashboard-token`, `dev-ingest-token`) or `REPLACE_*` templates.
- The dashboard stores the API token in `sessionStorage` (not `localStorage`),
  sends it only to its own origin `/api/`, and ships a strict CSP, `nosniff`,
  `X-Frame-Options: DENY` and `Referrer-Policy: no-referrer`.
- The API is read-only, parameterized, and returns only aggregated rollups plus
  bounded sample payloads. Normalized SQL never contains literal values or
  bindings; raw request paths are only used when no route matched and are
  normalized (`{id}`, `{hash}`).
- Compose publishes the dashboard (8080), mock app (8081) and collector API
  (9110) on `127.0.0.1` only; Postgres is not published.

## Development and tests

Go (1.23+):

```bash
go vet ./...
go test -race ./...
go build -o bin/watchtower-collector ./cmd/collector

# Optional real-Postgres integration test (creates and drops its own data):
WATCHTOWER_TEST_DATABASE_URL='postgres://user@127.0.0.1:5432/db?sslmode=disable' \
  go test ./internal/store -run Integration -v
```

PHP package (PHP 8.3+, Composer):

```bash
cd packages/laravel-agent
composer install
vendor/bin/phpunit
```

Covered by tests: SQL normalization rules and truncation, sampler weighting
and statistical bounds, UDP ring-buffer overflow/eviction, per-request state
reset and idempotent finish, trimming order and datagram limits, fallback
route normalization, fail-open emitter behaviour, UDP sender host validation
(IP literals only), cgroup v1/v2 parsing, FPM status parsing, rollup math and
histogram percentiles, partition naming and maintenance, API auth/validation/
math, and Postgres integration (migrations idempotency, additive upserts,
overview queries, partition create/drop).

Dashboard:

```bash
cd web/dashboard
npm ci
npm run build
```

Mock app self-check without Docker or a collector:

```bash
php demo/php/selftest.php
```

## Limitations

- Latency percentiles are histogram upper bounds, not interpolated estimates.
- cgroup sampling follows the collector's own cgroup unless
  `WATCHTOWER_CGROUP_PATH` is overridden or the collector runs as a sidecar;
  PHP-FPM status is a single URL, so one collector covers one FPM pool's
  process metrics.
- UDP ingest is unauthenticated and lossy by design (see tradeoffs above).
- SQL normalization is conservative about quoting: backtick identifiers are
  kept, while double-quoted tokens collapse to `?` (they are literals in MySQL's
  default mode). Laravel's Postgres/SQLite grammars quote identifiers with
  double quotes, so `select * from "users" where "id" = ?` groups as
  `select * from ? where ? = ?`; use MySQL or unquoted SQL if table names must
  stay distinguishable.
- Single-node SQL aggregation in Go means a collector instance handles the
  whole node's stream in one goroutine plus one flusher; this is sized for
  ~1,000 RPS per cluster, not millions.
- Only PHP-FPM / per-request execution is supported; no tracing, logs, session
  replay or frontend telemetry.

## License

MIT — see [`LICENSE`](LICENSE).
