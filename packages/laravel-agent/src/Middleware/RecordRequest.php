<?php

declare(strict_types=1);

namespace Watchtower\Laravel\Middleware;

use Closure;
use Illuminate\Http\Request;
use Symfony\Component\HttpFoundation\Response;
use Throwable;
use Watchtower\Laravel\Agent;

/**
 * Terminable middleware. Accumulators are reset in beginRequest() and again in
 * terminate(); the packet is emitted in terminate() after the response has been
 * sent, so encoding and the UDP send stay off the response's critical path.
 *
 * Register it globally in bootstrap/app.php:
 *   $middleware->append(\Watchtower\Laravel\Middleware\RecordRequest::class);
 * or append the "watchtower" alias to specific routes.
 */
final class RecordRequest
{
    public function __construct(private readonly Agent $agent)
    {
    }

    public function handle(Request $request, Closure $next): Response
    {
        if (!$this->agent->isEnabled()) {
            return $next($request);
        }

        $this->agent->beginRequest($request->getMethod(), $request->path());

        try {
            /** @var Response $response */
            $response = $next($request);
        } catch (Throwable $exception) {
            // Exceptions never reach terminate(), so emit here before rethrowing.
            // HTTP exceptions (404, 403, 422, ...) carry the status Laravel will
            // render and stay client errors; anything else is a failed 500.
            $status = 500;
            if (method_exists($exception, 'getStatusCode')) {
                $code = $exception->getStatusCode();
                if (is_int($code) && $code >= 400 && $code <= 599) {
                    $status = $code;
                }
            }
            if ($status >= 500) {
                $this->agent->markFailed();
            }
            $this->captureRoute($request);
            $this->agent->finishRequest($status, $this->memory());
            throw $exception;
        }

        $this->captureRoute($request);
        return $response;
    }

    public function terminate(Request $request, Response $response): void
    {
        if (!$this->agent->isRecording()) {
            return;
        }
        $this->agent->finishRequest($response->getStatusCode(), $this->memory());
    }

    private function captureRoute(Request $request): void
    {
        $route = $request->route();
        if (!is_object($route) || !method_exists($route, 'uri')) {
            return;
        }
        $name = method_exists($route, 'getName') ? $route->getName() : null;
        $this->agent->setRoute((string) $route->uri(), is_string($name) ? $name : null);
    }

    private function memory(): int
    {
        return (int) memory_get_peak_usage(true);
    }
}
