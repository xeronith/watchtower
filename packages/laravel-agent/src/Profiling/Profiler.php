<?php

declare(strict_types=1);

namespace Watchtower\Laravel\Profiling;

/**
 * On-demand xhprof profiler controlled by the collector.
 *
 * The collector owns the active profiling session. Each PHP-FPM worker checks
 * a small shared cache file for that session (refreshing it over HTTP at most
 * once per TTL), samples requests, and uploads compact call-graph edges over
 * HTTP after the response. Everything is fail-open: a missing extension,
 * unreachable collector or bad payload never affects the request.
 */
final class Profiler
{
    public const DEFAULT_TTL = 3.0;
    public const DEFAULT_TIMEOUT = 0.6;
    public const DEFAULT_MAX_EDGES = 300;

    private bool $enabled;
    private string $driver;
    private string $controlUrl;
    private string $ingestUrl;
    private string $token;
    private float $cacheTtl;
    private float $timeout;
    private int $maxEdges;
    private string $cacheFile;

    /** @var (callable(string, string, float): ?array)|null */
    private $controlFetcher;

    /** @var (callable(string, string, string, float): bool)|null */
    private $profileSender;

    /** @var callable(): float */
    private $clock;

    /** @var callable(): float */
    private $random;

    private XhprofNormalizer $normalizer;

    private bool $active = false;
    private string $sessionId = '';
    private float $sampleRate = 1.0;
    private float $weight = 1.0;
    private string $pod = '';
    private string $namespace = '';
    private string $node = '';
    private float $startedAt = 0.0;

    /**
     * @param array<string, mixed> $config
     * @param (callable(string, string, float): ?array)|null $controlFetcher
     * @param (callable(string, string, string, float): bool)|null $profileSender
     * @param (callable(): float)|null $clock
     * @param (callable(): float)|null $random
     */
    public function __construct(
        array $config = [],
        ?callable $controlFetcher = null,
        ?callable $profileSender = null,
        ?callable $clock = null,
        ?callable $random = null,
        ?string $cacheFile = null,
        ?XhprofNormalizer $normalizer = null,
    ) {
        $this->enabled = (bool) ($config['enabled'] ?? true);
        $this->driver = trim((string) ($config['driver'] ?? 'xhprof'));
        $this->controlUrl = trim((string) ($config['control_url'] ?? ''));
        $this->ingestUrl = trim((string) ($config['ingest_url'] ?? ''));
        $this->token = (string) ($config['token'] ?? '');

        $ttl = (float) ($config['cache_ttl_seconds'] ?? self::DEFAULT_TTL);
        $this->cacheTtl = is_finite($ttl) ? max(0.0, min(60.0, $ttl)) : self::DEFAULT_TTL;
        $timeout = (float) ($config['timeout_seconds'] ?? self::DEFAULT_TIMEOUT);
        $this->timeout = is_finite($timeout) ? max(0.05, min(5.0, $timeout)) : self::DEFAULT_TIMEOUT;
        $maxEdges = (int) ($config['max_edges'] ?? self::DEFAULT_MAX_EDGES);
        $this->maxEdges = max(1, min(1000, $maxEdges));

        $this->controlFetcher = $controlFetcher;
        $this->profileSender = $profileSender;
        $this->clock = $clock ?? static fn (): float => microtime(true);
        $this->random = $random ?? static fn (): float => random_int(0, 1_000_000) / 1_000_000;
        $this->normalizer = $normalizer ?? new XhprofNormalizer();
        $this->cacheFile = $cacheFile ?? self::defaultCacheFile($this->controlUrl, $this->token);
    }

    public static function defaultCacheFile(string $controlUrl = '', string $token = ''): string
    {
        return rtrim(sys_get_temp_dir(), '/\\') . '/watchtower-profiling-' . substr(hash('sha256', $controlUrl . '|' . $token), 0, 16) . '.json';
    }

    public function isEnabled(): bool
    {
        return $this->enabled
            && $this->driver === 'xhprof'
            && $this->controlUrl !== ''
            && $this->ingestUrl !== ''
            && $this->token !== ''
            && function_exists('xhprof_enable')
            && function_exists('xhprof_disable');
    }

    /** Starts profiling for this request when a session is active and sampled. */
    public function begin(string $pod = '', string $namespace = '', string $node = ''): bool
    {
        $this->abort();
        if (!$this->isEnabled()) {
            return false;
        }
        $session = $this->activeSession();
        if ($session === null) {
            return false;
        }
        $rate = $session['sample_rate'];
        $roll = ($this->random)();
        if ($rate < 1.0 && $roll >= $rate) {
            return false;
        }
        $flags = 0;
        if (defined('XHPROF_FLAGS_CPU')) {
            $flags |= constant('XHPROF_FLAGS_CPU');
        }
        if (defined('XHPROF_FLAGS_MEMORY')) {
            $flags |= constant('XHPROF_FLAGS_MEMORY');
        }
        try {
            xhprof_enable($flags);
        } catch (\Throwable) {
            return false;
        }
        $this->active = true;
        $this->sessionId = $session['session_id'];
        $this->sampleRate = $rate;
        $this->weight = 1.0 / $rate;
        $this->pod = $pod;
        $this->namespace = $namespace;
        $this->node = $node;
        $this->startedAt = ($this->clock)();
        return true;
    }

    public function isActive(): bool
    {
        return $this->active;
    }

    /**
     * Stops xhprof, normalizes and uploads the profile. Fail-open.
     */
    public function finish(
        int $status,
        float $durationMs,
        string $route,
        string $routeName = '',
        string $method = 'GET',
    ): void {
        if (!$this->active) {
            return;
        }
        try {
            $raw = xhprof_disable();
        } catch (\Throwable) {
            $this->reset();
            return;
        }
        $this->active = false;
        try {
            if (!is_array($raw)) {
                return;
            }
            $edges = $this->normalizer->normalize($raw, $this->maxEdges);
            if ($edges === []) {
                return;
            }
            $payload = json_encode([
                'session_id' => $this->sessionId,
                'pod' => self::clean($this->pod, 128),
                'namespace' => self::clean($this->namespace, 64),
                'node' => self::clean($this->node, 128),
                'route' => self::clean($route, 256),
                'route_name' => self::clean($routeName, 160),
                'method' => self::clean($method, 16),
                'status' => max(100, min(599, $status)),
                'duration_ms' => round(max(0.0, $durationMs), 3),
                'ts' => microtime(true),
                'weight' => round($this->weight, 6),
                'sample_rate' => $this->sampleRate,
                'edges' => $edges,
            ], JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
            if (!is_string($payload) || $payload === '') {
                return;
            }
            if ($this->profileSender !== null) {
                ($this->profileSender)($this->ingestUrl, $this->token, $payload, $this->timeout);
            } else {
                self::send($this->ingestUrl, $this->token, $payload, $this->timeout);
            }
        } catch (\Throwable) {
            // Fail open.
        } finally {
            $this->reset();
        }
    }

    /** Discards any in-flight profile without uploading it. */
    public function abort(): void
    {
        if (!$this->active) {
            return;
        }
        $this->active = false;
        try {
            if (function_exists('xhprof_disable')) {
                xhprof_disable();
            }
        } catch (\Throwable) {
            // Fail open.
        }
        $this->reset();
    }

    private function reset(): void
    {
        $this->sessionId = '';
        $this->sampleRate = 1.0;
        $this->weight = 1.0;
        $this->pod = '';
        $this->namespace = '';
        $this->node = '';
        $this->startedAt = 0.0;
    }

    /** @return array{session_id: string, driver: string, sample_rate: float, expires_at: int}|null */
    private function activeSession(): ?array
    {
        try {
            if ($this->controlFetcher !== null) {
                $data = ($this->controlFetcher)($this->controlUrl, $this->token, $this->timeout);
                return self::parseControl(is_array($data) ? $data : null, ($this->clock)());
            }
            return $this->activeSessionFromCache();
        } catch (\Throwable) {
            return null;
        }
    }

    private function activeSessionFromCache(): ?array
    {
        $now = ($this->clock)();
        $handle = @fopen($this->cacheFile, 'c+');
        if ($handle === false) {
            $data = self::fetch($this->controlUrl, $this->token, $this->timeout);
            return self::parseControl($data, $now);
        }
        try {
            if (!flock($handle, LOCK_EX | LOCK_NB)) {
                // Another worker is refreshing the cache; use the last value.
                $cached = self::decodeCache(stream_get_contents($handle) ?: '');
                return $cached !== null ? self::parseControl($cached['control'], $now) : null;
            }
            try {
                $contents = stream_get_contents($handle) ?: '';
                $cached = self::decodeCache($contents);
                if ($cached !== null && ($now - $cached['fetched_at']) >= 0.0 && ($now - $cached['fetched_at']) < $this->cacheTtl) {
                    return self::parseControl($cached['control'], $now);
                }
                $data = self::fetch($this->controlUrl, $this->token, $this->timeout);
                $encoded = json_encode(['fetched_at' => $now, 'control' => is_array($data) ? $data : null]);
                if (is_string($encoded)) {
                    ftruncate($handle, 0);
                    rewind($handle);
                    fwrite($handle, $encoded);
                    fflush($handle);
                }
                return self::parseControl($data, $now);
            } finally {
                flock($handle, LOCK_UN);
            }
        } finally {
            fclose($handle);
        }
    }

    /** @return array{fetched_at: float, control: mixed}|null */
    private static function decodeCache(string $contents): ?array
    {
        if ($contents === '') {
            return null;
        }
        $decoded = json_decode($contents, true);
        if (!is_array($decoded) || !isset($decoded['fetched_at']) || !is_numeric($decoded['fetched_at'])) {
            return null;
        }
        return [
            'fetched_at' => (float) $decoded['fetched_at'],
            'control' => $decoded['control'] ?? null,
        ];
    }

    /** @return array{session_id: string, driver: string, sample_rate: float, expires_at: int}|null */
    private static function parseControl(mixed $data, float $now): ?array
    {
        if (!is_array($data) || ($data['active'] ?? false) !== true) {
            return null;
        }
        $sessionId = trim((string) ($data['session_id'] ?? ''));
        if ($sessionId === '') {
            return null;
        }
        $rate = (float) ($data['sample_rate'] ?? 0.0);
        if (!is_finite($rate) || $rate <= 0.0 || $rate > 1.0) {
            return null;
        }
        $expiresRaw = $data['expires_at'] ?? null;
        $expires = is_numeric($expiresRaw) ? (int) $expiresRaw : (is_string($expiresRaw) ? (int) strtotime($expiresRaw) : 0);
        if ($expires > 0 && $expires <= (int) $now) {
            return null;
        }
        return [
            'session_id' => substr($sessionId, 0, 128),
            'driver' => trim((string) ($data['driver'] ?? 'xhprof')),
            'sample_rate' => $rate,
            'expires_at' => $expires,
        ];
    }

    /** @return array<string, mixed>|null */
    private static function fetch(string $url, string $token, float $timeout): ?array
    {
        $context = stream_context_create([
            'http' => [
                'method' => 'GET',
                'header' => "Authorization: Bearer {$token}\r\nAccept: application/json\r\n",
                'timeout' => $timeout,
                'ignore_errors' => true,
            ],
        ]);
        $body = @file_get_contents($url, false, $context);
        if (!is_string($body) || $body === '') {
            return null;
        }
        $decoded = json_decode($body, true);
        return is_array($decoded) ? $decoded : null;
    }

    private static function send(string $url, string $token, string $payload, float $timeout): bool
    {
        $context = stream_context_create([
            'http' => [
                'method' => 'POST',
                'header' => "Authorization: Bearer {$token}\r\nContent-Type: application/json\r\nAccept: application/json\r\n",
                'content' => $payload,
                'timeout' => $timeout,
                'ignore_errors' => true,
            ],
        ]);
        $result = @file_get_contents($url, false, $context);
        return $result !== false;
    }

    private static function clean(string $value, int $maxBytes): string
    {
        $value = preg_replace('/[\x00-\x1F\x7F]+/', '', $value) ?? '';
        $value = trim($value);
        return strlen($value) > $maxBytes ? substr($value, 0, $maxBytes) : $value;
    }
}
