<?php

declare(strict_types=1);

namespace Watchtower\Laravel;

use Illuminate\Database\Events\QueryExecuted;
use Illuminate\Routing\Router;
use Illuminate\Support\ServiceProvider;
use Throwable;
use Watchtower\Laravel\Middleware\RecordRequest;
use Watchtower\Laravel\Profiling\Profiler;

final class WatchtowerServiceProvider extends ServiceProvider
{
    public const CONFIG_KEY = 'watchtower';

    public function register(): void
    {
        $this->mergeConfigFrom(__DIR__ . '/../config/watchtower.php', self::CONFIG_KEY);

        $this->app->singleton(Agent::class, function ($app): Agent {
            $config = (array) $app['config']->get(self::CONFIG_KEY, []);
            $debug = (bool) ($config['debug'] ?? false);
            $emit = null;

            if ((bool) ($config['enabled'] ?? true)) {
                $host = (string) ($config['collector_host'] ?? '127.0.0.1');
                $port = (int) ($config['collector_port'] ?? 9109);
                try {
                    $sender = new UdpSender($host, $port);
                    $emit = static fn (string $payload): bool => $sender->send($payload);
                    if ($debug) {
                        $app['log']->debug('Watchtower UDP sender ready', ['host' => $host, 'port' => $port]);
                    }
                } catch (Throwable $e) {
                    // Fail open: a bad collector address disables sending but
                    // never breaks requests. Only the reason is logged.
                    if ($debug) {
                        $app['log']->warning('Watchtower UDP sender disabled: ' . $e->getMessage());
                    }
                    $emit = static fn (string $payload): bool => false;
                }
            }

            $profiler = null;
            if ((bool) ($config['enabled'] ?? true)) {
                $profiling = is_array($config['profiling'] ?? null) ? $config['profiling'] : [];
                try {
                    $profiler = new Profiler($profiling);
                } catch (Throwable $e) {
                    if ($debug) {
                        $app['log']->warning('Watchtower profiler disabled: ' . $e->getMessage());
                    }
                }
            }

            return new Agent($config, $emit, null, null, null, $profiler);
        });
    }

    public function boot(): void
    {
        if ($this->app->runningInConsole()) {
            $this->publishes([
                __DIR__ . '/../config/watchtower.php' => $this->app->configPath('watchtower.php'),
            ], 'watchtower-config');
        }

        // Route-level opt-in: Route::get(...)->middleware('watchtower').
        $this->app->afterResolving('router', static function (Router $router): void {
            $router->aliasMiddleware('watchtower', RecordRequest::class);
        });

        if (!$this->configBool('enabled', true) || !$this->configBool('record_queries', true)) {
            return;
        }

        // Listen on the shared event dispatcher instead of DB::listen() so
        // booting the provider never opens a database connection. Resolve the
        // dispatcher directly: it is already resolved before package providers
        // boot in Laravel 13, so afterResolving() would never fire. The closure
        // is a no-op unless a request is being recorded on this agent.
        if (!$this->app->bound('events')) {
            return;
        }
        $events = $this->app->make('events');
        if (!method_exists($events, 'listen')) {
            return;
        }
        $events->listen(QueryExecuted::class, function (QueryExecuted $query): void {
            $agent = $this->app->make(Agent::class);
            if ($agent->isRecording()) {
                $agent->recordQuery($query->sql, (float) $query->time);
            }
        });
    }

    private function configBool(string $key, bool $default): bool
    {
        $config = $this->app['config']->get(self::CONFIG_KEY, []);
        if (!is_array($config) || !array_key_exists($key, $config)) {
            return $default;
        }
        return (bool) $config[$key];
    }
}
