# watchtower/laravel-agent

Low-overhead, fail-open request, SQL and runtime telemetry for Laravel 13.
One UDP datagram (<= 1400 bytes) per sampled request, sent after the response,
with no synchronous I/O, DNS, retries or database writes on the request path.

- Opt-out switch: `NIGHTWATCH_OSS_ENABLED=false`
- Auto-discovered provider: `Watchtower\Laravel\WatchtowerServiceProvider`
- Publishable config: `php artisan vendor:publish --tag=watchtower-config`
- Terminable middleware: `Watchtower\Laravel\Middleware\RecordRequest`
  (global via `$middleware->append(...)` or the `watchtower` alias)
- SQL digests: literals, numbers, placeholders and comments are normalized
  inside the process; bindings never leave the application

```php
->withMiddleware(function (Middleware $middleware): void {
    $middleware->append(\Watchtower\Laravel\Middleware\RecordRequest::class);
})
```

Environment variables: `NIGHTWATCH_OSS_ENABLED`, `WATCHTOWER_COLLECTOR_HOST`
(IP literal only), `WATCHTOWER_COLLECTOR_PORT`, `WATCHTOWER_SAMPLE_RATE`,
`WATCHTOWER_SLOW_REQUEST_MS`, `WATCHTOWER_SLOW_QUERY_MS`,
`WATCHTOWER_MAX_PAYLOAD_BYTES`, `WATCHTOWER_MAX_DIGESTS`,
`WATCHTOWER_MAX_SLOW_SAMPLES`, `WATCHTOWER_RECORD_QUERIES`,
`WATCHTOWER_DEBUG`, `POD_NAME`, `NAMESPACE`, `NODE_NAME`.

See the repository root `README.md` and `docs/integration.md` for the full
setup, sampling math and UDP tradeoffs.

Run the tests:

```bash
composer install
vendor/bin/phpunit
```
