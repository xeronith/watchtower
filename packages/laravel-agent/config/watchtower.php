<?php

declare(strict_types=1);

return [
    /*
     * Opt-out switch. When false the middleware, DB query listener and UDP
     * sender are never wired up.
     */
    'enabled' => (bool) env('NIGHTWATCH_OSS_ENABLED', true),

    /*
     * Collector address. Must be an IP literal: the agent refuses hostnames so
     * the request path never triggers a DNS lookup. In Docker Compose that is
     * the collector's static network IP; in Kubernetes it is HOST_IP.
     */
    'collector_host' => (string) env('WATCHTOWER_COLLECTOR_HOST', '127.0.0.1'),
    'collector_port' => (int) env('WATCHTOWER_COLLECTOR_PORT', 9109),

    /*
     * Fraction of ordinary (2xx/3xx) requests that are sent. Errors (4xx/5xx,
     * exceptions) and slow requests are always sent with weight 1; sampled
     * ordinary requests carry weight 1/rate so rollups stay unbiased.
     */
    'sample_rate' => (float) env('WATCHTOWER_SAMPLE_RATE', 0.05),

    // A request is "slow" when its duration OR any single query reaches these.
    'slow_request_ms' => (float) env('WATCHTOWER_SLOW_REQUEST_MS', 500),
    'slow_query_ms' => (float) env('WATCHTOWER_SLOW_QUERY_MS', 100),

    // A packet is one UDP datagram. Lists are trimmed adaptively to fit.
    'max_payload_bytes' => (int) env('WATCHTOWER_MAX_PAYLOAD_BYTES', 1400),
    'max_digests' => (int) env('WATCHTOWER_MAX_DIGESTS', 12),
    // 0 keeps no slow-query samples, but slow queries still force sampling.
    'max_slow_samples' => (int) env('WATCHTOWER_MAX_SLOW_SAMPLES', 5),

    // Automatic QueryExecuted listener for PDO queries.
    'record_queries' => (bool) env('WATCHTOWER_RECORD_QUERIES', true),

    // Pod identity attached to every packet.
    'pod_name' => env('POD_NAME'),
    'namespace' => (string) env('NAMESPACE', ''),
    'node_name' => (string) env('NODE_NAME', env('HOST_IP', '')),

    // Log sender setup problems locally. Never logs request data.
    'debug' => (bool) env('WATCHTOWER_DEBUG', false),

    /*
     * On-demand function-level profiling. Disabled unless a collector control
     * URL, ingest URL and token are configured plus the xhprof extension is
     * loaded. The collector decides when a session is active; the agent only
     * polls a small cached control document and uploads sampled call graphs.
     */
    'profiling' => [
        'enabled' => (bool) env('WATCHTOWER_PROFILING_ENABLED', true),
        'driver' => (string) env('WATCHTOWER_PROFILING_DRIVER', 'xhprof'),
        'control_url' => (string) env('WATCHTOWER_PROFILING_CONTROL_URL', ''),
        'ingest_url' => (string) env('WATCHTOWER_PROFILING_INGEST_URL', ''),
        'token' => (string) env('WATCHTOWER_INGEST_TOKEN', ''),
        'cache_ttl_seconds' => (float) env('WATCHTOWER_PROFILING_CACHE_TTL', 3),
        'timeout_seconds' => (float) env('WATCHTOWER_PROFILING_TIMEOUT', 0.6),
        'max_edges' => (int) env('WATCHTOWER_PROFILING_MAX_EDGES', 300),
    ],
];
