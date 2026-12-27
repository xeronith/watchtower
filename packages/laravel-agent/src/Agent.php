<?php

declare(strict_types=1);

namespace Watchtower\Laravel;

use Watchtower\Laravel\Profiling\Profiler;

/**
 * Request-scoped telemetry accumulator.
 *
 * One instance lives in the container. beginRequest() resets every accumulator
 * and starts a request; finishRequest() builds, trims, encodes and hands one
 * packet to the emitter, then resets again in a finally block. Everything is
 * fail-open: no method throws on bad input or on a failing emitter.
 */
final class Agent
{
    public const MIN_PAYLOAD_BYTES = 300;
    public const MAX_PAYLOAD_BYTES = 1400;

    private bool $enabled;
    private float $slowRequestMs;
    private float $slowQueryMs;
    private int $maxPayloadBytes;
    private int $maxDigests;
    private int $maxSlowSamples;
    private string $pod;
    private string $namespace;
    private string $node;

    /** @var (callable(string): mixed)|null */
    private $emit;
    private Sampler $sampler;
    private SqlNormalizer $normalizer;
    private ?Profiler $profiler;

    /** @var callable(): float seconds from an arbitrary monotonic origin */
    private $clock;

    private bool $active = false;
    private float $startedAt = 0.0;
    private string $method = 'GET';
    private string $path = '';
    private string $route = '';
    private string $routeName = '';
    private bool $failed = false;
    private int $queryCount = 0;
    private float $queryTotalMs = 0.0;
    private float $queryMaxMs = 0.0;
    private bool $hasSlowQuery = false;

    /** @var array<string, array{sql: string, count: int, total_ms: float, max_ms: float}> */
    private array $digests = [];

    /** @var list<array{sql: string, ms: float}> */
    private array $slowQueries = [];

    /**
     * @param array<string, mixed> $config
     * @param (callable(string): mixed)|null $emit
     * @param (callable(): float)|null $clock
     */
    public function __construct(
        array $config = [],
        ?callable $emit = null,
        ?Sampler $sampler = null,
        ?callable $clock = null,
        ?SqlNormalizer $normalizer = null,
        ?Profiler $profiler = null,
    ) {
        $config = array_merge(self::defaults(), $config);

        $this->enabled = (bool) $config['enabled'];

        $rate = (float) $config['sample_rate'];
        if (!is_finite($rate)) {
            $rate = 0.0;
        }
        $this->slowRequestMs = self::nonNegative((float) $config['slow_request_ms'], 500.0);
        $this->slowQueryMs = self::nonNegative((float) $config['slow_query_ms'], 100.0);

        $this->maxPayloadBytes = max(self::MIN_PAYLOAD_BYTES, min(self::MAX_PAYLOAD_BYTES, (int) $config['max_payload_bytes']));
        $this->maxDigests = max(0, min(20, (int) $config['max_digests']));
        $this->maxSlowSamples = max(0, min(10, (int) $config['max_slow_samples']));

        $pod = self::text((string) ($config['pod_name'] ?? ''), 128);
        if ($pod === '') {
            $hostname = gethostname();
            $pod = self::text(is_string($hostname) ? $hostname : '', 128);
        }
        $this->pod = $pod !== '' ? $pod : 'unknown';
        $this->namespace = self::text((string) ($config['namespace'] ?? ''), 64);
        $this->node = self::text((string) ($config['node_name'] ?? ''), 128);

        $this->emit = $emit;
        $this->sampler = $sampler ?? new Sampler($rate);
        $this->normalizer = $normalizer ?? new SqlNormalizer();
        $this->profiler = $profiler;
        $this->clock = $clock ?? static fn (): float => hrtime(true) / 1e9;
    }

    /** @return array<string, mixed> */
    public static function defaults(): array
    {
        return [
            'enabled' => true,
            'sample_rate' => 0.05,
            'slow_request_ms' => 500.0,
            'slow_query_ms' => 100.0,
            'max_payload_bytes' => self::MAX_PAYLOAD_BYTES,
            'max_digests' => 12,
            'max_slow_samples' => 5,
            'pod_name' => '',
            'namespace' => '',
            'node_name' => '',
        ];
    }

    public function isEnabled(): bool
    {
        return $this->enabled;
    }

    /** True between beginRequest() and finishRequest() on an enabled agent. */
    public function isRecording(): bool
    {
        return $this->enabled && $this->active;
    }

    /**
     * Starts a new request and clears every accumulator, so a request that
     * never reached finishRequest() (crash, fatal error) cannot leak state.
     */
    public function beginRequest(string $method, string $path): void
    {
        $this->reset();
        if (!$this->enabled) {
            return;
        }
        $this->active = true;
        $method = strtoupper(self::text($method, 16));
        $this->method = preg_match('/^[A-Z]{1,16}$/', $method) === 1 ? $method : 'OTHER';
        $this->path = $path;
        $this->startedAt = $this->now();
        if ($this->profiler !== null) {
            try {
                $this->profiler->begin($this->pod, $this->namespace, $this->node);
            } catch (\Throwable) {
                // Fail open: profiling must never affect the request.
            }
        }
    }

    /** Records the matched route template, e.g. "api/users/{id}". */
    public function setRoute(string $route, ?string $routeName = null): void
    {
        if (!$this->active) {
            return;
        }
        $route = ltrim(trim($route), '/');
        if ($route !== '') {
            $this->route = $route;
        }
        if ($routeName !== null && trim($routeName) !== '') {
            $this->routeName = trim($routeName);
        }
    }

    /** Feeds one executed query. SQL is normalized before it is stored. */
    public function recordQuery(string $sql, float $durationMs): void
    {
        if (!$this->active) {
            return;
        }
        if (!is_finite($durationMs) || $durationMs < 0.0) {
            $durationMs = 0.0;
        }
        $digest = $this->normalizer->normalize($sql);
        if ($digest === '') {
            return;
        }

        $this->queryCount++;
        $this->queryTotalMs += $durationMs;
        if ($durationMs > $this->queryMaxMs) {
            $this->queryMaxMs = $durationMs;
        }

        if (isset($this->digests[$digest])) {
            $this->digests[$digest]['count']++;
            $this->digests[$digest]['total_ms'] += $durationMs;
            if ($durationMs > $this->digests[$digest]['max_ms']) {
                $this->digests[$digest]['max_ms'] = $durationMs;
            }
        } elseif (count($this->digests) < $this->maxDigests) {
            $this->digests[$digest] = ['sql' => $digest, 'count' => 1, 'total_ms' => $durationMs, 'max_ms' => $durationMs];
        }

        if ($durationMs >= $this->slowQueryMs) {
            // Tracked independently of the sample budget: a slow query always
            // forces sampling, even when no slow-query samples are kept.
            $this->hasSlowQuery = true;

            if ($this->maxSlowSamples > 0) {
                $sample = ['sql' => $digest, 'ms' => $durationMs];
                if (count($this->slowQueries) < $this->maxSlowSamples) {
                    $this->slowQueries[] = $sample;
                } else {
                    // Keep the slowest samples seen so far.
                    $min = 0;
                    foreach ($this->slowQueries as $index => $row) {
                        if ($row['ms'] < $this->slowQueries[$min]['ms']) {
                            $min = $index;
                        }
                    }
                    if ($durationMs > $this->slowQueries[$min]['ms']) {
                        $this->slowQueries[$min] = $sample;
                    }
                }
            }
        }
    }

    /** Marks the request as failed (an uncaught exception is propagating). */
    public function markFailed(): void
    {
        if ($this->active) {
            $this->failed = true;
        }
    }

    /**
     * Finishes the current request. Idempotent: a second call, or a call with
     * no active request, does nothing. All state is reset in a finally block
     * even if encoding or emitting fails.
     */
    public function finishRequest(int $status, ?int $memoryBytes = null): void
    {
        if (!$this->active) {
            return;
        }

        try {
            $elapsed = max(0.0, $this->now() - $this->startedAt);
            $durationMs = is_finite($elapsed) ? $elapsed * 1000.0 : 0.0;
            if ($status < 100 || $status > 599) {
                $status = 500;
            }

            $isError = $this->failed || $status >= 500;
            $slowRequest = $durationMs >= $this->slowRequestMs;
            $hasSlowQuery = $this->hasSlowQuery;
            $route = $this->route !== '' ? $this->route : self::normalizePath($this->path);

            // Profiling is independent from ordinary request sampling: the
            // profiler has its own session rate and must close before the
            // weight gate below.
            if ($this->profiler !== null) {
                try {
                    $this->profiler->finish($status, $durationMs, $route, $this->routeName, $this->method);
                } catch (\Throwable) {
                    // Fail open: profiling must never affect the response.
                }
            }

            // Errors, slow requests, slow queries and all 4xx are always sent
            // with weight 1; everything else is sampled with weight 1/rate.
            $always = $isError || $status >= 400 || $slowRequest || $hasSlowQuery;
            $weight = $this->sampler->weight($always);
            if ($weight <= 0.0) {
                return;
            }

            $memory = $memoryBytes ?? memory_get_peak_usage(true);
            if ($memory < 0) {
                $memory = 0;
            }

            $payload = $this->buildPayload(
                status: $status,
                durationMs: $durationMs,
                memoryBytes: $memory,
                weight: $weight,
                isError: $isError,
                slowRequest: $slowRequest,
                route: $route,
            );

            if ($payload !== null && $this->emit !== null) {
                try {
                    ($this->emit)($payload);
                } catch (\Throwable) {
                    // Fail open: telemetry must never affect the response.
                }
            }
        } catch (\Throwable) {
            // Fail open silently for any unexpected error in serialization.
        } finally {
            $this->reset();
        }
    }

    private function reset(): void
    {
        if ($this->profiler !== null) {
            try {
                $this->profiler->abort();
            } catch (\Throwable) {
                // Fail open.
            }
        }
        $this->active = false;
        $this->startedAt = 0.0;
        $this->method = 'GET';
        $this->path = '';
        $this->route = '';
        $this->routeName = '';
        $this->failed = false;
        $this->queryCount = 0;
        $this->queryTotalMs = 0.0;
        $this->queryMaxMs = 0.0;
        $this->hasSlowQuery = false;
        $this->digests = [];
        $this->slowQueries = [];
    }

    private function now(): float
    {
        return (float) ($this->clock)();
    }

    private function buildPayload(
        int $status,
        float $durationMs,
        int $memoryBytes,
        float $weight,
        bool $isError,
        bool $slowRequest,
        string $route,
    ): ?string {
        $limit = $this->maxPayloadBytes;

        $packet = [
            'v' => 1,
            'pod' => $this->pod,
            'ts' => (int) floor(microtime(true) * 1000),
            'm' => $this->method,
            'route' => self::text($route, 200) ?: '/',
            'status' => $status,
            'duration_ms' => round($durationMs, 3),
            'mem_bytes' => $memoryBytes,
            'weight' => round($weight, 6),
            'query_count' => $this->queryCount,
            'query_total_ms' => round($this->queryTotalMs, 3),
            'query_max_ms' => round($this->queryMaxMs, 3),
        ];
        if ($this->namespace !== '') {
            $packet['ns'] = $this->namespace;
        }
        if ($this->node !== '') {
            $packet['node'] = $this->node;
        }
        if ($this->routeName !== '') {
            $packet['route_name'] = self::text($this->routeName, 160);
        }
        if ($isError) {
            $packet['error'] = true;
        }
        if ($slowRequest) {
            $packet['slow_request'] = true;
        }

        $digests = array_values($this->digests);
        usort($digests, static function (array $a, array $b): int {
            return ($b['total_ms'] <=> $a['total_ms']) ?: strcmp($a['sql'], $b['sql']);
        });
        $digests = array_map(static fn (array $d): array => [
            'sql' => $d['sql'],
            'count' => $d['count'],
            'total_ms' => round($d['total_ms'], 3),
            'max_ms' => round($d['max_ms'], 3),
        ], $digests);

        $slowQueries = array_map(static fn (array $s): array => [
            'sql' => $s['sql'],
            'ms' => round($s['ms'], 3),
        ], $this->slowQueries);
        usort($slowQueries, static function (array $a, array $b): int {
            return ($b['ms'] <=> $a['ms']) ?: strcmp($a['sql'], $b['sql']);
        });

        if ($digests !== []) {
            $packet['queries'] = $digests;
        }
        if ($slowQueries !== []) {
            $packet['slow_queries'] = $slowQueries;
        }

        $json = $this->encode($packet);
        if ($json === null) {
            return null;
        }

        // Adaptive trimming to fit one UDP datagram: drop the digest with the
        // lowest max duration first, then the least slow slow-query samples.
        while (strlen($json) > $limit) {
            if (!empty($packet['queries'])) {
                $drop = 0;
                foreach ($packet['queries'] as $index => $digest) {
                    $current = $packet['queries'][$drop];
                    if ($digest['max_ms'] < $current['max_ms']
                        || ($digest['max_ms'] === $current['max_ms'] && $digest['total_ms'] < $current['total_ms'])) {
                        $drop = $index;
                    }
                }
                array_splice($packet['queries'], $drop, 1);
                if ($packet['queries'] === []) {
                    unset($packet['queries']);
                }
            } elseif (!empty($packet['slow_queries'])) {
                array_pop($packet['slow_queries']);
                if ($packet['slow_queries'] === []) {
                    unset($packet['slow_queries']);
                }
            } else {
                break;
            }
            $packet['truncated'] = true;
            $json = $this->encode($packet);
            if ($json === null) {
                return null;
            }
        }

        if (strlen($json) > $limit) {
            // Only reachable with a limit far below the 1400-byte default: the
            // route name goes first, then the route shrinks, and namespace/node
            // are dropped last so sampled packets keep their attribution.
            $packet['truncated'] = true;
            unset($packet['route_name']);
            foreach ([120, 80, 40, 16, 1] as $maxRouteBytes) {
                $packet['route'] = self::text($route, $maxRouteBytes) ?: '/';
                $json = $this->encode($packet);
                if ($json === null) {
                    return null;
                }
                if (strlen($json) <= $limit) {
                    break;
                }
            }
            if (strlen($json) > $limit) {
                unset($packet['ns'], $packet['node']);
                $json = $this->encode($packet);
                if ($json === null) {
                    return null;
                }
            }
        }

        return strlen($json) <= $limit ? $json : null;
    }

    /** @param array<string, mixed> $packet */
    private function encode(array $packet): ?string
    {
        $json = json_encode(
            $packet,
            JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_INVALID_UTF8_SUBSTITUTE
        );
        return is_string($json) ? $json : null;
    }

    /**
     * Fallback for requests that never matched a route (typically 404s): keeps
     * the shape of the path but replaces numeric ids, UUIDs and long hex runs.
     */
    private static function normalizePath(string $path): string
    {
        $path = ltrim(trim($path), '/');
        if ($path === '') {
            return '/';
        }
        $segments = [];
        foreach (explode('/', $path) as $segment) {
            if ($segment === '') {
                continue;
            }
            if (count($segments) >= 12) {
                $segments[] = '{...}';
                break;
            }
            if (preg_match('/^[0-9]+$/', $segment) === 1
                || preg_match('/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i', $segment) === 1) {
                $segments[] = '{id}';
            } elseif (preg_match('/^[0-9a-f]{16,}$/i', $segment) === 1) {
                $segments[] = '{hash}';
            } else {
                $segments[] = self::text($segment, 40);
            }
        }
        $route = implode('/', $segments);
        return $route !== '' ? self::text($route, 180) : '/';
    }

    /** Removes control characters, makes the text valid UTF-8 and bounds it. */
    private static function text(string $value, int $maxBytes): string
    {
        $value = preg_replace('/[\x00-\x1F\x7F]/', ' ', $value) ?? '';
        if (function_exists('mb_check_encoding') && !mb_check_encoding($value, 'UTF-8')) {
            $value = preg_replace('/[^\x20-\x7E]/', '?', $value) ?? '';
        }
        $value = trim($value);
        if (strlen($value) > $maxBytes) {
            $value = function_exists('mb_strcut')
                ? mb_strcut($value, 0, $maxBytes, 'UTF-8')
                : substr($value, 0, $maxBytes);
            $value = trim($value);
        }
        return $value;
    }

    private static function nonNegative(float $value, float $fallback): float
    {
        if (!is_finite($value) || $value < 0.0) {
            return $fallback;
        }
        return $value;
    }
}
