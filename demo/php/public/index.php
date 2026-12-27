<?php

declare(strict_types=1);

require __DIR__ . '/../agent_boot.php';

$agent = watchtower_demo_agent();

$method = strtoupper((string) ($_SERVER['REQUEST_METHOD'] ?? 'GET'));
$path = (string) parse_url((string) ($_SERVER['REQUEST_URI'] ?? '/'), PHP_URL_PATH);

$result = watchtower_demo_handle($agent, $method, $path);

http_response_code($result['status']);
header('Content-Type: application/json; charset=utf-8');
header('Cache-Control: no-store');
echo json_encode($result['body'], JSON_UNESCAPED_SLASHES);

// Release the client and nginx before encoding/sending the telemetry packet.
// This is the same "emit after the response" idea as terminable middleware.
if (function_exists('fastcgi_finish_request')) {
    fastcgi_finish_request();
}

$agent->finishRequest($result['status']);
