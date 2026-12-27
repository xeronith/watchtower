<?php

declare(strict_types=1);

/*
 * Offline self-check for the mock app: runs every route through the real
 * Agent and inspects the emitted packets. Usage: php demo/php/selftest.php
 */

require __DIR__ . '/agent_boot.php';

$sent = [];
$agent = watchtower_demo_agent(
    ['enabled' => true, 'sample_rate' => 1.0, 'pod_name' => 'selftest', 'namespace' => 'demo', 'node_name' => 'node-a'],
    static function (string $payload) use (&$sent): bool {
        $sent[] = $payload;
        return true;
    },
);

$assert = static function (bool $condition, string $message): void {
    if (!$condition) {
        fwrite(STDERR, "FAIL: {$message}\n");
        exit(1);
    }
};

$cases = [
    ['GET', '/health', 200, 'health', null, 0, false, false],
    ['GET', '/api/users/4242', 200, 'api/users/{id}', 'users.show', 3, false, false],
    ['GET', '/api/orders/913', 200, 'api/orders/{id}', 'orders.show', 4, false, false],
    ['GET', '/api/legacy/report/77', 200, 'api/legacy/report/{id}', 'legacy.report', 3, false, false],
    ['GET', '/api/missing/50001', 404, 'api/missing/{id}', null, 0, false, false],
    ['GET', '/api/reports/daily', 200, 'api/reports/daily', 'reports.daily', 1, false, true],
    ['GET', '/api/boom', 500, 'api/boom', 'boom', 1, true, false],
];

foreach ($cases as [$method, $path, $status, $route, $routeName, $queries, $error, $slow]) {
    $sent = [];
    $result = watchtower_demo_handle($agent, $method, $path);
    $agent->finishRequest($result['status']);

    $assert($result['status'] === $status, "{$path}: status {$result['status']} !== {$status}");
    $assert(count($sent) === 1, "{$path}: expected 1 packet, got " . count($sent));
    $assert(strlen($sent[0]) <= 1400, "{$path}: packet exceeds 1400 bytes");
    $packet = json_decode($sent[0], true, 512, JSON_THROW_ON_ERROR);
    $assert($packet['route'] === $route, "{$path}: route {$packet['route']} !== {$route}");
    $assert(($packet['route_name'] ?? null) === $routeName, "{$path}: route_name mismatch");
    $assert($packet['status'] === $status, "{$path}: packet status mismatch");
    $assert($packet['query_count'] === $queries, "{$path}: query_count {$packet['query_count']} !== {$queries}");
    $assert(($packet['error'] ?? false) === $error, "{$path}: error flag mismatch");
    $assert(($packet['slow_request'] ?? false) === $slow, "{$path}: slow_request flag mismatch");
    $assert($packet['weight'] == 1.0, "{$path}: weight should be 1, got {$packet['weight']}");

    fwrite(STDOUT, sprintf(
        "ok %-26s %d %-24s queries=%d duration_ms=%.1f bytes=%d\n",
        $path,
        $packet['status'],
        $packet['route'],
        $packet['query_count'],
        $packet['duration_ms'],
        strlen($sent[0]),
    ));
}

// An unmatched path with an unrecorded 4xx is still emitted with weight 1.
// The slow report packet carries one slow query sample.
$sent = [];
watchtower_demo_handle($agent, 'GET', '/api/reports/daily');
$agent->finishRequest(200);
$packet = json_decode($sent[0], true, 512, JSON_THROW_ON_ERROR);
$assert(($packet['slow_queries'][0]['ms'] ?? 0) >= 100.0, 'slow query sample missing');

$sent = [];
$agent->finishRequest(500);
$assert($sent === [], 'finishRequest must be idempotent');

fwrite(STDOUT, "mock app self-check passed\n");
