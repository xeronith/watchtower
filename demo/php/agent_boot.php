<?php

declare(strict_types=1);

/*
 * Bootstrap for the dependency-free demo app.
 *
 * The docker-compose demo deliberately does NOT install Laravel: it wires the
 * same Watchtower\Laravel\Agent and UdpSender classes that the Laravel service
 * provider uses, so the collector can be exercised without a full framework.
 * Real Laravel 13 integration is shown in docs/integration.md.
 */

use Watchtower\Laravel\Agent;
use Watchtower\Laravel\UdpSender;

function watchtower_demo_autoload(): void
{
    static $registered = false;
    if ($registered) {
        return;
    }
    $registered = true;

    spl_autoload_register(static function (string $class): void {
        $prefix = 'Watchtower\\Laravel\\';
        if (!str_starts_with($class, $prefix)) {
            return;
        }
        $relative = str_replace('\\', '/', substr($class, strlen($prefix))) . '.php';
        foreach ([
            __DIR__ . '/agent/src/' . $relative,
            __DIR__ . '/../../packages/laravel-agent/src/' . $relative,
        ] as $file) {
            if (is_file($file)) {
                require $file;
                return;
            }
        }
    });
}

function watchtower_demo_env(string $key, string $default = ''): string
{
    $value = getenv($key);
    return is_string($value) && $value !== '' ? $value : $default;
}

function watchtower_demo_bool(string $key, bool $default): bool
{
    $value = getenv($key);
    if (!is_string($value) || trim($value) === '') {
        return $default;
    }
    $parsed = filter_var($value, FILTER_VALIDATE_BOOLEAN, FILTER_NULL_ON_FAILURE);
    return $parsed ?? $default;
}

function watchtower_demo_float(string $key, float $default): float
{
    $value = getenv($key);
    return is_string($value) && is_numeric(trim($value)) ? (float) $value : $default;
}

/**
 * Builds the Agent exactly the way the service provider does: env -> config
 * array, one UDP socket, emit closure. Fail-open: if the socket cannot be
 * opened the agent still runs with a null emitter and nothing is sent.
 *
 * Like Laravel on PHP-FPM, the agent is resolved per request: the container is
 * request-scoped, so the non-blocking socket lives for exactly one request.
 *
 * @param array<string, mixed> $overrides
 * @param (callable(string): mixed)|null $emit
 */
function watchtower_demo_agent(array $overrides = [], ?callable $emit = null): Agent
{
    watchtower_demo_autoload();

    $enabled = watchtower_demo_bool('NIGHTWATCH_OSS_ENABLED', true);
    $debug = watchtower_demo_bool('WATCHTOWER_DEBUG', false);

    $config = array_merge([
        'enabled' => $enabled,
        'sample_rate' => watchtower_demo_float('WATCHTOWER_SAMPLE_RATE', 0.05),
        'slow_request_ms' => watchtower_demo_float('WATCHTOWER_SLOW_REQUEST_MS', 500.0),
        'slow_query_ms' => watchtower_demo_float('WATCHTOWER_SLOW_QUERY_MS', 100.0),
        'max_payload_bytes' => (int) watchtower_demo_float('WATCHTOWER_MAX_PAYLOAD_BYTES', 1400.0),
        'max_digests' => (int) watchtower_demo_float('WATCHTOWER_MAX_DIGESTS', 12.0),
        'max_slow_samples' => (int) watchtower_demo_float('WATCHTOWER_MAX_SLOW_SAMPLES', 5.0),
        'pod_name' => watchtower_demo_env('POD_NAME'),
        'namespace' => watchtower_demo_env('NAMESPACE'),
        'node_name' => watchtower_demo_env('NODE_NAME', watchtower_demo_env('HOST_IP')),
    ], $overrides);

    $sender = null;
    if ($emit === null && $enabled) {
        try {
            $sender = new UdpSender(
                watchtower_demo_env('WATCHTOWER_COLLECTOR_HOST', '127.0.0.1'),
                (int) watchtower_demo_float('WATCHTOWER_COLLECTOR_PORT', 9109.0),
            );
            $emit = static fn (string $payload): mixed => $sender->send($payload);
        } catch (Throwable $error) {
            if ($debug) {
                error_log('watchtower demo: agent disabled, ' . $error->getMessage());
            }
            $config['enabled'] = false;
        }
    }

    $profiler = null;
    try {
        $profiler = new Watchtower\Laravel\Profiling\Profiler([
            'enabled' => watchtower_demo_bool('WATCHTOWER_PROFILING_ENABLED', true),
            'driver' => watchtower_demo_env('WATCHTOWER_PROFILING_DRIVER', 'xhprof'),
            'control_url' => watchtower_demo_env('WATCHTOWER_PROFILING_CONTROL_URL'),
            'ingest_url' => watchtower_demo_env('WATCHTOWER_PROFILING_INGEST_URL'),
            'token' => watchtower_demo_env('WATCHTOWER_INGEST_TOKEN'),
            'cache_ttl_seconds' => watchtower_demo_float('WATCHTOWER_PROFILING_CACHE_TTL', 3.0),
            'timeout_seconds' => watchtower_demo_float('WATCHTOWER_PROFILING_TIMEOUT', 0.6),
            'max_edges' => (int) watchtower_demo_float('WATCHTOWER_PROFILING_MAX_EDGES', 300.0),
        ]);
    } catch (Throwable $error) {
        if ($debug) {
            error_log('watchtower demo profiler unavailable: ' . $error->getMessage());
        }
    }

    return new Agent($config, $emit, null, null, null, $profiler);
}

/**
 * Sleeps for a synthetic query, then records the real elapsed milliseconds on
 * the agent. This is how the demo produces plausible DB timings without a DB.
 */
function watchtower_demo_query(Agent $agent, string $sql, float $minMs, float $maxMs): void
{
    $targetMs = $minMs + (mt_rand() / mt_getrandmax()) * ($maxMs - $minMs);
    $started = hrtime(true);
    usleep((int) round($targetMs * 1000));
    $elapsedMs = (hrtime(true) - $started) / 1e6;
    $agent->recordQuery($sql, $elapsedMs);
}

/**
 * Handles one simulated request. Returns [status, body]. Status 500 from
 * /api/boom is a caught application exception: markFailed() is called and
 * finishRequest(500) is left to the caller, mirroring RecordRequest.
 *
 * @return array{status: int, body: array<string, mixed>}
 */
function watchtower_demo_handle(Agent $agent, string $method, string $path): array
{
    $path = '/' . ltrim($path, '/');
    $agent->beginRequest($method, $path);

    try {
        // The demo traffic mix from the README:
        // health 50%, users 30%, orders 12%, legacy 4%, missing 2%, slow 1.2%, boom 0.8%.
        if ($path === '/health') {
            $agent->setRoute('health');
            return ['status' => 200, 'body' => ['ok' => true]];
        }

        if ($method === 'GET' && preg_match('#^/api/users/(\d+)$#', $path, $m) === 1) {
            $id = (int) $m[1];
            $agent->setRoute('api/users/{id}', 'users.show');
            watchtower_demo_query($agent, "select * from users where id = {$id} limit 1", 0.3, 0.8);
            watchtower_demo_query($agent, "select * from profiles where user_id = {$id} limit 1", 0.3, 0.7);
            watchtower_demo_query(
                $agent,
                "select * from orders where user_id = {$id} and status = 'paid' order by created_at desc limit 10",
                0.8,
                1.8,
            );
            return ['status' => 200, 'body' => ['id' => $id, 'name' => 'Demo User']];
        }

        if ($method === 'GET' && preg_match('#^/api/orders/(\d+)$#', $path, $m) === 1) {
            $id = (int) $m[1];
            $agent->setRoute('api/orders/{id}', 'orders.show');
            watchtower_demo_query($agent, "select * from orders where id = {$id} limit 1", 0.4, 0.9);
            watchtower_demo_query($agent, "select * from order_items where order_id = {$id}", 0.5, 1.2);
            watchtower_demo_query($agent, "select * from payments where order_id = {$id} and status = 'settled'", 0.4, 1.0);
            watchtower_demo_query($agent, "select * from shipments where order_id = {$id} order by id desc limit 5", 0.4, 1.1);
            return ['status' => 200, 'body' => ['id' => $id, 'status' => 'paid']];
        }

        if ($method === 'GET' && preg_match('#^/api/legacy/report/(\d+)$#', $path, $m) === 1) {
            $id = (int) $m[1];
            $agent->setRoute('api/legacy/report/{id}', 'legacy.report');
            watchtower_demo_query(
                $agent,
                "select date_trunc('day', created_at) as day, count(*) from legacy_events where tenant_id = {$id} and created_at >= '2026-01-01' group by 1 order by 1",
                22.0,
                40.0,
            );
            watchtower_demo_query(
                $agent,
                "select * from legacy_accounts where tenant_id = {$id} and deleted_at is null",
                18.0,
                32.0,
            );
            watchtower_demo_query(
                $agent,
                "select count(*) from legacy_invoices where tenant_id = {$id} and status in ('open', 'overdue')",
                12.0,
                25.0,
            );
            return ['status' => 200, 'body' => ['tenant' => $id, 'report' => 'legacy']];
        }

        if ($method === 'GET' && preg_match('#^/api/missing/(\d+)$#', $path, $m) === 1) {
            // No matching route: leave the route unset so the agent falls back
            // to path normalization (numbers become {id}).
            return ['status' => 404, 'body' => ['error' => 'not found']];
        }

        if ($method === 'GET' && $path === '/api/reports/daily') {
            $tenant = mt_rand(1, 500);
            $agent->setRoute('api/reports/daily', 'reports.daily');
            watchtower_demo_query(
                $agent,
                "select tenant_id, sum(amount_cents) from ledger_entries where tenant_id = {$tenant} and created_at >= '2026-12-01' and created_at < '2026-12-02' group by tenant_id order by 2 desc limit 20",
                560.0,
                700.0,
            );
            return ['status' => 200, 'body' => ['report' => 'daily', 'tenant' => $tenant]];
        }

        if ($method === 'GET' && $path === '/api/boom') {
            $agent->setRoute('api/boom', 'boom');
            watchtower_demo_query($agent, "select * from feature_flags where name = 'checkout_v2' limit 1", 0.3, 0.6);
            throw new RuntimeException('simulated downstream failure');
        }

        // Any other path behaves like an unmatched route.
        return ['status' => 404, 'body' => ['error' => 'not found']];
    } catch (Throwable $error) {
        // Equivalent of RecordRequest::handle()'s catch block: mark the request
        // failed and let the caller emit it with status 500 and weight 1.
        $agent->markFailed();
        return ['status' => 500, 'body' => ['error' => 'internal']];
    }
}
