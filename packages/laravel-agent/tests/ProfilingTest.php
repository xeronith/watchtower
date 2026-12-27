<?php

declare(strict_types=1);

namespace Watchtower\Laravel\Tests;

use PHPUnit\Framework\TestCase;
use RuntimeException;
use Watchtower\Laravel\Agent;
use Watchtower\Laravel\Profiling\Profiler;
use Watchtower\Laravel\Profiling\XhprofNormalizer;

final class ProfilingTest extends TestCase
{
    protected function setUp(): void
    {
        $GLOBALS['__watchtower_xhprof_raw'] = [];
        $GLOBALS['__watchtower_xhprof_flags'] = 0;
    }

    public function testNormalizerConvertsEdgesAndSortsByCpu(): void
    {
        $raw = [
            'main()' => ['ct' => 1, 'wt' => 12000, 'cpu' => 6000, 'mu' => 100000],
            'main()==>App\\Service::run' => ['ct' => 2, 'wt' => 4000, 'cpu' => 2000, 'mu' => 2048],
            'App\\Service::run==>usleep' => ['ct' => 2, 'wt' => 3000, 'cpu' => 500, 'mu' => 512],
            'main()==>usleep' => ['ct' => 1, 'wt' => 1000, 'cpu' => 2500, 'mu' => 0],
            'zero==>skip' => ['ct' => 0, 'wt' => 0, 'cpu' => 0, 'mu' => 0],
        ];

        $edges = (new XhprofNormalizer())->normalize($raw);

        self::assertCount(3, $edges);
        self::assertSame('main()', $edges[0]['parent']);
        self::assertSame('usleep', $edges[0]['function']);
        self::assertSame(1.0, $edges[0]['calls']);
        self::assertSame(1.0, $edges[0]['wall_ms']);
        self::assertSame(2.5, $edges[0]['cpu_ms']);
        self::assertSame(0.0, $edges[0]['mem_bytes']);

        self::assertSame('App\\Service::run', $edges[1]['function']);
        self::assertSame(2.0, $edges[1]['calls']);
        self::assertSame(4.0, $edges[1]['wall_ms']);
        self::assertSame(2.0, $edges[1]['cpu_ms']);
        self::assertSame(2048.0, $edges[1]['mem_bytes']);

        self::assertSame('App\\Service::run', $edges[2]['parent']);
        self::assertSame(3.0, $edges[2]['wall_ms']);
        self::assertSame(0.5, $edges[2]['cpu_ms']);
        self::assertSame(512.0, $edges[2]['mem_bytes']);
    }

    public function testNormalizerCapsEdgeCount(): void
    {
        $raw = [];
        for ($i = 0; $i < 10; $i++) {
            $raw['main()==>fn'.$i] = ['ct' => 1, 'wt' => 1000 * ($i + 1), 'cpu' => 1000 * ($i + 1), 'mu' => 0];
        }

        $edges = (new XhprofNormalizer())->normalize($raw, 3);

        self::assertCount(3, $edges);
        self::assertSame('fn9', $edges[0]['function']);
        self::assertSame('fn8', $edges[1]['function']);
        self::assertSame('fn7', $edges[2]['function']);
    }

    public function testSamplingEncodesProfilePayloadAndWeight(): void
    {
        $sent = [];
        $profiler = new Profiler(
            [
                'enabled' => true,
                'control_url' => 'http://collector/v1/profiling/control',
                'ingest_url' => 'http://collector/v1/profiles',
                'token' => 'ingest-secret',
                'timeout_seconds' => 0.5,
            ],
            static fn (): array => [
                'active' => true,
                'session_id' => 'prof_test',
                'driver' => 'xhprof',
                'sample_rate' => 0.25,
                'expires_at' => 2000.0,
            ],
            static function (string $url, string $token, string $payload, float $timeout) use (&$sent): bool {
                $sent[] = [$url, $token, json_decode($payload, true, 512, JSON_THROW_ON_ERROR), $timeout];

                return true;
            },
            static fn (): float => 1000.0,
            static fn (): float => 0.1,
        );

        self::assertTrue($profiler->begin('pod-a', 'demo', 'node-a'));
        self::assertTrue($profiler->isActive());
        self::assertSame(\XHPROF_FLAGS_CPU | \XHPROF_FLAGS_MEMORY, $GLOBALS['__watchtower_xhprof_flags']);
        $GLOBALS['__watchtower_xhprof_raw'] = [
            'main()==>usleep' => ['ct' => 1, 'wt' => 2000, 'cpu' => 1000, 'mu' => 4096],
        ];

        $profiler->finish(200, 25.5, '/api/users/{id}', 'api.users.show', 'GET');

        self::assertFalse($profiler->isActive());
        self::assertCount(1, $sent);
        [$url, $token, $payload, $timeout] = $sent[0];
        self::assertSame('http://collector/v1/profiles', $url);
        self::assertSame('ingest-secret', $token);
        self::assertSame(0.5, $timeout);
        self::assertSame('prof_test', $payload['session_id']);
        self::assertSame('pod-a', $payload['pod']);
        self::assertSame('demo', $payload['namespace']);
        self::assertSame('node-a', $payload['node']);
        self::assertSame('/api/users/{id}', $payload['route']);
        self::assertSame('api.users.show', $payload['route_name']);
        self::assertSame('GET', $payload['method']);
        self::assertSame(200, $payload['status']);
        self::assertSame(25.5, $payload['duration_ms']);
        self::assertEquals(4.0, $payload['weight']);
        self::assertSame(0.25, $payload['sample_rate']);
        self::assertCount(1, $payload['edges']);
        self::assertSame('usleep', $payload['edges'][0]['function']);
        self::assertEquals(2.0, $payload['edges'][0]['wall_ms']);
        self::assertEquals(1.0, $payload['edges'][0]['cpu_ms']);
        self::assertEquals(4096.0, $payload['edges'][0]['mem_bytes']);

        // Finishing twice must not upload a second profile.
        $profiler->finish(200, 25.5, '/api/users/{id}');
        self::assertCount(1, $sent);
    }

    public function testSamplingSkipsRequestsBelowRate(): void
    {
        $profiler = new Profiler(
            [
                'enabled' => true,
                'control_url' => 'http://collector/control',
                'ingest_url' => 'http://collector/profiles',
                'token' => 't',
            ],
            static fn (): array => [
                'active' => true,
                'session_id' => 'prof_test',
                'driver' => 'xhprof',
                'sample_rate' => 0.25,
                'expires_at' => 2000.0,
            ],
            static function (): bool {
                self::fail('profile should not be uploaded for skipped samples');
            },
            static fn (): float => 1000.0,
            static fn (): float => 0.5,
        );

        self::assertFalse($profiler->begin());
        self::assertFalse($profiler->isActive());
    }

    public function testFullSampleRateAlwaysSamples(): void
    {
        $profiler = new Profiler(
            [
                'enabled' => true,
                'control_url' => 'http://collector/control',
                'ingest_url' => 'http://collector/profiles',
                'token' => 't',
            ],
            static fn (): array => [
                'active' => true,
                'session_id' => 'prof_test',
                'driver' => 'xhprof',
                'sample_rate' => 1.0,
                'expires_at' => 2000.0,
            ],
            static fn (): bool => true,
            static fn (): float => 1000.0,
            static fn (): float => 0.999999,
        );

        self::assertTrue($profiler->begin());
        $profiler->abort();
        self::assertFalse($profiler->isActive());
    }

    public function testDisabledOrMisconfiguredProfilerFailsOpen(): void
    {
        $calls = 0;
        $fetcher = static function () use (&$calls): array {
            $calls++;

            return [];
        };

        self::assertFalse((new Profiler(['enabled' => false], $fetcher))->isEnabled());
        self::assertFalse((new Profiler([], $fetcher))->isEnabled());
        self::assertFalse((new Profiler([
            'enabled' => true,
            'driver' => 'xhprof',
            'control_url' => 'http://collector/control',
            'ingest_url' => 'http://collector/profiles',
            'token' => 't',
        ], static function (): array {
            throw new RuntimeException('collector unavailable');
        }))->begin());
        self::assertFalse((new Profiler([], $fetcher))->begin());
        self::assertSame(0, $calls);
    }

    public function testExpiredControlSessionIsRejected(): void
    {
        $profiler = new Profiler(
            [
                'enabled' => true,
                'control_url' => 'http://collector/control',
                'ingest_url' => 'http://collector/profiles',
                'token' => 't',
            ],
            static fn (): array => [
                'active' => true,
                'session_id' => 'prof_old',
                'driver' => 'xhprof',
                'sample_rate' => 1.0,
                'expires_at' => 999.0,
            ],
            static fn (): bool => true,
            static fn (): float => 1000.0,
        );

        self::assertFalse($profiler->begin());
    }

    public function testSenderFailuresAreSwallowed(): void
    {
        $profiler = new Profiler(
            [
                'enabled' => true,
                'control_url' => 'http://collector/control',
                'ingest_url' => 'http://collector/profiles',
                'token' => 't',
            ],
            static fn (): array => [
                'active' => true,
                'session_id' => 'prof_test',
                'driver' => 'xhprof',
                'sample_rate' => 1.0,
                'expires_at' => 2000.0,
            ],
            static function (): bool {
                throw new RuntimeException('network down');
            },
            static fn (): float => 1000.0,
        );

        self::assertTrue($profiler->begin());
        $GLOBALS['__watchtower_xhprof_raw'] = [
            'main()==>usleep' => ['ct' => 1, 'wt' => 2000, 'cpu' => 1000, 'mu' => 0],
        ];
        $profiler->finish(200, 10.0, '/api/test');
        self::assertFalse($profiler->isActive());
    }

    public function testAgentFinishesProfileEvenWhenPacketIsNotSampled(): void
    {
        $packets = [];
        $profiles = [];
        $profiler = new Profiler(
            [
                'enabled' => true,
                'control_url' => 'http://collector/control',
                'ingest_url' => 'http://collector/profiles',
                'token' => 't',
            ],
            static fn (): array => [
                'active' => true,
                'session_id' => 'prof_test',
                'driver' => 'xhprof',
                'sample_rate' => 1.0,
                'expires_at' => 2000.0,
            ],
            static function (string $url, string $token, string $payload) use (&$profiles): bool {
                $profiles[] = json_decode($payload, true, 512, JSON_THROW_ON_ERROR);

                return true;
            },
            static fn (): float => 1000.0,
        );
        $now = 100.0;
        $agent = new Agent(
            [
                'enabled' => true,
                'sample_rate' => 0.0,
                'pod_name' => 'pod-x',
                'namespace' => 'demo',
                'node_name' => 'node-a',
            ],
            static function (string $payload) use (&$packets): void {
                $packets[] = $payload;
            },
            null,
            static function () use (&$now): float {
                return $now;
            },
            null,
            $profiler,
        );
        $GLOBALS['__watchtower_xhprof_raw'] = [
            'main()==>usleep' => ['ct' => 1, 'wt' => 2000, 'cpu' => 1000, 'mu' => 0],
        ];

        $agent->beginRequest('GET', '/api/test');
        $now = 100.05;
        $agent->finishRequest(200, 2048);

        self::assertCount(0, $packets);
        self::assertCount(1, $profiles);
        self::assertSame('pod-x', $profiles[0]['pod']);
        self::assertSame('api/test', $profiles[0]['route']);
        self::assertSame(200, $profiles[0]['status']);
        self::assertEquals(50.0, $profiles[0]['duration_ms']);
    }
}
