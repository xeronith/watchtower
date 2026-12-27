<?php

declare(strict_types=1);

namespace Watchtower\Laravel\Tests;

use PHPUnit\Framework\TestCase;
use RuntimeException;
use Watchtower\Laravel\Agent;
use Watchtower\Laravel\Sampler;

final class AgentTest extends TestCase
{
    private float $now = 100.0;

    /** @var list<string> */
    private array $sent = [];

    /** @param array<string, mixed> $config */
    private function agent(array $config = [], ?callable $emit = null, ?Sampler $sampler = null): Agent
    {
        $this->now = 100.0;
        $this->sent = [];
        $emit ??= function (string $payload): bool {
            $this->sent[] = $payload;
            return true;
        };
        $clock = function (): float {
            return $this->now;
        };

        return new Agent(array_merge([
            'enabled' => true,
            'sample_rate' => 1.0,
            'slow_request_ms' => 500.0,
            'slow_query_ms' => 100.0,
            'max_payload_bytes' => 1400,
            'max_digests' => 12,
            'max_slow_samples' => 5,
            'pod_name' => 'app-7f9c',
            'namespace' => 'demo',
            'node_name' => 'node-a',
        ], $config), $emit, $sampler, $clock);
    }

    /** @return array<string, mixed> */
    private function decode(string $payload): array
    {
        $decoded = json_decode($payload, true, 512, JSON_THROW_ON_ERROR);
        self::assertIsArray($decoded);
        return $decoded;
    }

    /** @return array<string, mixed> */
    private function onlySent(): array
    {
        self::assertCount(1, $this->sent, 'expected exactly one emitted packet');
        return $this->decode($this->sent[0]);
    }

    private function assertNum(float $expected, mixed $actual, float $delta = 0.0005): void
    {
        self::assertIsNumeric($actual);
        self::assertEqualsWithDelta($expected, (float) $actual, $delta);
    }

    public function testEmitsSampledRequestPacketWithDigests(): void
    {
        $agent = $this->agent();
        self::assertTrue($agent->isEnabled());
        self::assertFalse($agent->isRecording());

        $agent->beginRequest('get', 'api/users/42');
        self::assertTrue($agent->isRecording());
        $agent->setRoute('/api/users/{id}', 'users.show');
        $agent->recordQuery('SELECT * FROM users WHERE id = 42', 3.0);
        $agent->recordQuery('select * from users where id = 99', 5.0);
        $agent->recordQuery('SELECT * FROM orders WHERE user_id = 42 LIMIT 10', 20.0);

        $this->now = 100.012;
        $agent->finishRequest(200, 2_097_152);

        self::assertFalse($agent->isRecording());
        self::assertCount(1, $this->sent);
        self::assertLessThanOrEqual(1400, strlen($this->sent[0]));

        $packet = $this->decode($this->sent[0]);
        self::assertSame(1, $packet['v']);
        self::assertSame('app-7f9c', $packet['pod']);
        self::assertSame('demo', $packet['ns']);
        self::assertSame('node-a', $packet['node']);
        self::assertSame('GET', $packet['m']);
        self::assertSame('api/users/{id}', $packet['route']);
        self::assertSame('users.show', $packet['route_name']);
        self::assertSame(200, $packet['status']);
        self::assertIsInt($packet['ts']);
        self::assertGreaterThan(0, $packet['ts']);
        $this->assertNum(12.0, $packet['duration_ms']);
        self::assertSame(2_097_152, $packet['mem_bytes']);
        $this->assertNum(1.0, $packet['weight'], 0.000001);
        self::assertSame(3, $packet['query_count']);
        $this->assertNum(28.0, $packet['query_total_ms']);
        $this->assertNum(20.0, $packet['query_max_ms']);
        self::assertArrayNotHasKey('error', $packet);
        self::assertArrayNotHasKey('slow_request', $packet);
        self::assertArrayNotHasKey('slow_queries', $packet);
        self::assertArrayNotHasKey('truncated', $packet);

        self::assertCount(2, $packet['queries']);
        // Digests are ordered by total time descending (heaviest first).
        self::assertSame('select * from orders where user_id = ? limit ?', $packet['queries'][0]['sql']);
        self::assertSame(1, $packet['queries'][0]['count']);
        $this->assertNum(20.0, $packet['queries'][0]['total_ms']);
        self::assertSame('select * from users where id = ?', $packet['queries'][1]['sql']);
        self::assertSame(2, $packet['queries'][1]['count']);
        $this->assertNum(8.0, $packet['queries'][1]['total_ms']);
        $this->assertNum(5.0, $packet['queries'][1]['max_ms']);
    }

    public function testErrorsAndClientErrorsAreAlwaysSampledWithWeightOne(): void
    {
        // rate 0 would drop ordinary requests.
        $agent = $this->agent(['sample_rate' => 0.0], null, new Sampler(0.0));

        $agent->beginRequest('GET', 'api/boom');
        $this->now += 0.004;
        $agent->finishRequest(500);
        $packet = $this->onlySent();
        self::assertTrue($packet['error']);
        self::assertSame(500, $packet['status']);
        $this->assertNum(1.0, $packet['weight'], 0.000001);

        $this->sent = [];
        $agent->beginRequest('GET', 'api/throw');
        $agent->markFailed();
        $this->now += 0.004;
        $agent->finishRequest(200, 1000);
        $packet = $this->onlySent();
        self::assertTrue($packet['error']);
        self::assertSame(200, $packet['status']);
        $this->assertNum(1.0, $packet['weight'], 0.000001);

        // 4xx is sent at 100% for visibility, but is not an "error" in rollups.
        $this->sent = [];
        $agent->beginRequest('GET', 'api/missing');
        $this->now += 0.002;
        $agent->finishRequest(404, 1000);
        $packet = $this->onlySent();
        self::assertArrayNotHasKey('error', $packet);
        self::assertSame(404, $packet['status']);
        $this->assertNum(1.0, $packet['weight'], 0.000001);

        // 3xx and 2xx ordinary requests are dropped at rate 0.
        foreach ([301, 204, 200] as $status) {
            $this->sent = [];
            $agent->beginRequest('GET', 'api/ok');
            $this->now += 0.002;
            $agent->finishRequest($status, 1000);
            self::assertSame([], $this->sent, "status {$status} should be sampled out at rate 0");
        }
    }

    public function testSlowRequestsAndSlowQueriesAreAlwaysSampledWithWeightOne(): void
    {
        $agent = $this->agent(['sample_rate' => 0.0], null, new Sampler(0.0));

        // Request at exactly the slow threshold counts as slow.
        $agent->beginRequest('GET', 'api/slow');
        $agent->recordQuery('select * from t where id = 1', 10.0);
        $this->now += 0.5;
        $agent->finishRequest(200, 1000);
        $packet = $this->onlySent();
        self::assertTrue($packet['slow_request']);
        self::assertArrayNotHasKey('error', $packet);
        self::assertArrayNotHasKey('slow_queries', $packet);
        $this->assertNum(1.0, $packet['weight'], 0.000001);

        // Slow query makes the request slow even when total duration is tiny.
        $this->sent = [];
        $agent->beginRequest('GET', 'api/report');
        $agent->recordQuery('select * from runs where id = 9', 100.0);
        $agent->recordQuery('select 1', 1.0);
        $this->now += 0.001;
        $agent->finishRequest(200, 1000);
        $packet = $this->onlySent();
        self::assertArrayNotHasKey('slow_request', $packet);
        self::assertCount(1, $packet['slow_queries']);
        self::assertSame('select * from runs where id = ?', $packet['slow_queries'][0]['sql']);
        $this->assertNum(100.0, $packet['slow_queries'][0]['ms']);
        $this->assertNum(1.0, $packet['weight'], 0.000001);

        // Just below the thresholds is an ordinary request and is dropped at rate 0.
        $this->sent = [];
        $agent->beginRequest('GET', 'api/fast');
        $agent->recordQuery('select * from runs where id = 9', 99.999);
        $this->now += 0.499;
        $agent->finishRequest(200, 1000);
        self::assertSame([], $this->sent);
    }

    public function testSlowQueryForcesSamplingEvenWhenSlowSamplesAreDisabled(): void
    {
        // With max_slow_samples=0 no slow-query sample is attached, but the
        // request must still be emitted with weight 1.
        $agent = $this->agent(['sample_rate' => 0.0, 'max_slow_samples' => 0], null, new Sampler(0.0));

        $agent->beginRequest('GET', 'api/report');
        $agent->recordQuery('select * from runs where id = 9', 100.0);
        $this->now += 0.001;
        $agent->finishRequest(200, 1000);
        $packet = $this->onlySent();
        self::assertArrayNotHasKey('slow_request', $packet);
        self::assertArrayNotHasKey('slow_queries', $packet);
        $this->assertNum(1.0, $packet['weight'], 0.000001);

        // The slow-query flag is reset with the rest of the request state.
        $this->sent = [];
        $agent->beginRequest('GET', 'api/ok');
        $agent->recordQuery('select 1', 1.0);
        $this->now += 0.001;
        $agent->finishRequest(200, 1000);
        self::assertSame([], $this->sent);
    }

    public function testWeightedSamplingForOrdinaryRequests(): void
    {
        $draw = 0.10;
        $random = static function () use (&$draw): float {
            return $draw;
        };
        $sampled = $this->agent([], null, new Sampler(0.25, $random));
        $sampled->beginRequest('GET', 'api/feed');
        $this->now += 0.010;
        $sampled->finishRequest(200, 2048);
        $packet = $this->onlySent();
        $this->assertNum(4.0, $packet['weight'], 0.000001);
        self::assertSame(200, $packet['status']);

        // The same sampler drops an ordinary request when the draw is above the rate.
        $this->sent = [];
        $draw = 0.30;
        $sampled->beginRequest('GET', 'api/feed');
        $this->now += 0.010;
        $sampled->finishRequest(302, 2048);
        self::assertSame([], $this->sent);

        // Errors ignore the random draw and keep weight 1.
        $dropping = $this->agent([], null, new Sampler(0.25, static fn (): float => 0.99));
        $dropping->beginRequest('GET', 'api/boom');
        $this->now += 0.010;
        $dropping->finishRequest(503, 2048);
        $packet = $this->onlySent();
        $this->assertNum(1.0, $packet['weight'], 0.000001);
        self::assertTrue($packet['error']);
    }

    public function testAllAccumulatorsResetBetweenRequests(): void
    {
        $agent = $this->agent();

        // Request A: failed, with a slow query, slow request, route name and digests.
        $agent->beginRequest('POST', 'api/orders/123');
        $agent->setRoute('api/orders/{order}', 'orders.store');
        $agent->recordQuery(str_repeat('select ', 1) . 'x from orders where id = 123', 150.0);
        $agent->recordQuery("update orders set status = 'paid' where id = 123", 4.0);
        $agent->markFailed();
        $this->now += 0.600;
        $agent->finishRequest(200, 5000);
        $packetA = $this->onlySent();
        self::assertTrue($packetA['error']);
        self::assertTrue($packetA['slow_request']);
        self::assertSame('api/orders/{order}', $packetA['route']);
        self::assertSame('orders.store', $packetA['route_name']);
        self::assertSame(2, $packetA['query_count']);
        self::assertCount(2, $packetA['queries']);
        self::assertCount(1, $packetA['slow_queries']);

        // Request B: same Agent instance, nothing recorded. No trace of A may remain.
        $this->sent = [];
        $agent->beginRequest('DELETE', 'api/orders/456');
        $agent->setRoute('api/orders/{order}');
        $this->now += 0.003;
        $agent->finishRequest(204, 4096);
        $packetB = $this->onlySent();

        self::assertSame('DELETE', $packetB['m']);
        self::assertSame('api/orders/{order}', $packetB['route']);
        self::assertArrayNotHasKey('route_name', $packetB);
        self::assertArrayNotHasKey('queries', $packetB);
        self::assertArrayNotHasKey('slow_queries', $packetB);
        self::assertArrayNotHasKey('error', $packetB);
        self::assertArrayNotHasKey('slow_request', $packetB);
        self::assertSame(0, $packetB['query_count']);
        $this->assertNum(0.0, $packetB['query_total_ms'], 0.0);
        $this->assertNum(0.0, $packetB['query_max_ms'], 0.0);
        self::assertSame(204, $packetB['status']);
        $this->assertNum(3.0, $packetB['duration_ms']);
        self::assertSame(4096, $packetB['mem_bytes']);
        $this->assertNum(1.0, $packetB['weight'], 0.000001);
    }

    public function testBeginRequestDiscardsUnfinishedRequestState(): void
    {
        $agent = $this->agent();

        // Request A starts but never finishes (e.g. fatal error path).
        $agent->beginRequest('GET', 'api/abandoned');
        $agent->setRoute('api/abandoned', 'abandoned');
        $agent->recordQuery('select * from abandoned where id = 1', 250.0);
        $agent->markFailed();
        $this->now += 10.0;

        // Request B begins: everything from A must be gone.
        $agent->beginRequest('GET', 'api/fresh');
        $agent->recordQuery('select 1', 2.0);
        $this->now += 0.005;
        $agent->finishRequest(200, 1024);
        $packet = $this->onlySent();

        self::assertSame('api/fresh', $packet['route']);
        self::assertArrayNotHasKey('route_name', $packet);
        self::assertArrayNotHasKey('error', $packet);
        self::assertArrayNotHasKey('slow_request', $packet);
        self::assertArrayNotHasKey('slow_queries', $packet);
        self::assertSame(1, $packet['query_count']);
        self::assertCount(1, $packet['queries']);
        self::assertSame('select ?', $packet['queries'][0]['sql']);
        $this->assertNum(5.0, $packet['duration_ms']);
        self::assertArrayNotHasKey('error', $packet);
    }

    public function testFinishIsIdempotentAndLateCallsAreIgnored(): void
    {
        $agent = $this->agent();

        // Finish with no active request: no packet, no error.
        $agent->finishRequest(500, 1);
        $agent->recordQuery('select 1', 5.0);
        $agent->markFailed();
        $agent->setRoute('late/route');
        self::assertSame([], $this->sent);

        $agent->beginRequest('GET', 'api/once');
        $agent->recordQuery('select 1', 1.0);
        $this->now += 0.002;
        $agent->finishRequest(200, 100);
        $agent->finishRequest(500, 100); // second finish must be a no-op
        $agent->finishRequest(500, 100);
        $packet = $this->onlySent();
        self::assertSame(200, $packet['status']);
        self::assertArrayNotHasKey('error', $packet);

        // Late calls after finish must not leak into the next request.
        $agent->recordQuery('select * from leaked where id = 9', 900.0);
        $agent->markFailed();
        $agent->setRoute('leaked/route', 'leaked');

        $this->sent = [];
        $agent->beginRequest('GET', 'api/two');
        $this->now += 0.001;
        $agent->finishRequest(200, 100);
        $packet = $this->onlySent();
        self::assertSame('api/two', $packet['route']);
        self::assertArrayNotHasKey('route_name', $packet);
        self::assertArrayNotHasKey('queries', $packet);
        self::assertArrayNotHasKey('error', $packet);
        self::assertSame(0, $packet['query_count']);
    }

    public function testOversizedPacketsDropLowestMaxDigestFirst(): void
    {
        // Limit 320 bytes allows the base packet plus one digest, not two.
        $agent = $this->agent(['max_payload_bytes' => 320, 'slow_query_ms' => 10_000.0]);
        $agent->beginRequest('GET', 'api/x');
        // Long digest with a small max: must be dropped first.
        $agent->recordQuery(str_repeat('a', 200) . ' = 1', 1.0);
        // Short digest with a large max: must survive.
        $agent->recordQuery('select 1', 500.0);
        $this->now += 0.010;
        $agent->finishRequest(200, 0);

        self::assertCount(1, $this->sent);
        self::assertLessThanOrEqual(320, strlen($this->sent[0]));
        $packet = $this->decode($this->sent[0]);
        self::assertTrue($packet['truncated']);
        self::assertCount(1, $packet['queries']);
        self::assertSame('select ?', $packet['queries'][0]['sql']);
        $this->assertNum(500.0, $packet['queries'][0]['max_ms']);
        self::assertSame(2, $packet['query_count']);
        $this->assertNum(501.0, $packet['query_total_ms']);
    }

    public function testTrimOrderIsLowestMaxRegardlessOfInsertionOrder(): void
    {
        // The short high-max digest fits next to the base packet; the long
        // low-max digest does not, and must be the one dropped even though it
        // was recorded last (order is by max_ms, not by insertion or total).
        $agent = $this->agent(['max_payload_bytes' => 320, 'slow_query_ms' => 10_000.0]);
        $agent->beginRequest('GET', 'api/x');
        $agent->recordQuery('select 1', 900.0); // high max, short SQL
        $agent->recordQuery(str_repeat('c', 200) . ' = 2', 100.0); // low max, long SQL
        $this->now += 0.010;
        $agent->finishRequest(200, 0);

        self::assertCount(1, $this->sent);
        self::assertLessThanOrEqual(320, strlen($this->sent[0]));
        $packet = $this->decode($this->sent[0]);
        self::assertTrue($packet['truncated']);
        self::assertCount(1, $packet['queries']);
        self::assertSame('select ?', $packet['queries'][0]['sql']);
        $this->assertNum(900.0, $packet['queries'][0]['max_ms']);
        self::assertSame(2, $packet['query_count']);
    }

    public function testManyDigestsAndSlowQueriesFitOneDatagram(): void
    {
        // Five short slow queries (slowest 154 ms) plus twelve distinct long
        // digests (max 5..16 ms) whose combined JSON far exceeds 1400 bytes.
        $agent = $this->agent(['max_digests' => 15]);
        $agent->beginRequest('GET', 'api/heavy');
        for ($i = 0; $i < 5; $i++) {
            $agent->recordQuery('select * from slow', 150.0 + $i);
        }
        for ($i = 0; $i < 12; $i++) {
            // A distinct identifier per query keeps the 12 digests separate;
            // the literal id is normalized away.
            $agent->recordQuery(str_repeat(chr(97 + $i), 180) . ' where id = ' . $i, 5.0 + $i);
        }
        $this->now += 0.020;
        $agent->finishRequest(200, 1);

        self::assertCount(1, $this->sent);
        self::assertLessThanOrEqual(1400, strlen($this->sent[0]));
        $packet = $this->decode($this->sent[0]);
        self::assertTrue($packet['truncated']);
        self::assertSame(17, $packet['query_count']);

        // Slow samples are trimmed only after the digests, so all five short
        // ones survive, ordered slowest first.
        self::assertCount(5, $packet['slow_queries']);
        $this->assertNum(154.0, $packet['slow_queries'][0]['ms']);
        $this->assertNum(150.0, $packet['slow_queries'][4]['ms']);

        // Digests were dropped by lowest max first, so the survivors are the
        // heaviest digest ("select * from slow", max 154) plus the highest
        // max_ms values from the long digests, in descending order.
        $kept = $packet['queries'];
        self::assertGreaterThanOrEqual(1, count($kept));
        self::assertLessThan(13, count($kept));
        self::assertSame('select * from slow', $kept[0]['sql']);
        $maxes = array_map(static fn (array $d): float => (float) $d['max_ms'], $kept);
        $expected = [154.0];
        for ($m = 16; count($expected) < count($kept); $m--) {
            $expected[] = (float) $m;
        }
        self::assertSame($expected, $maxes);
    }

    public function testSlowSamplesAreDroppedLowestFirstWhenBudgetIsTight(): void
    {
        // 330 bytes fits the base packet + exactly one ~65-char slow sample.
        $agent = $this->agent(['max_payload_bytes' => 330, 'slow_query_ms' => 10.0]);
        $agent->beginRequest('GET', 'api/y');
        $agent->recordQuery(str_repeat('s', 60) . ' = 1', 150.0);
        $agent->recordQuery(str_repeat('t', 60) . ' = 2', 120.0);
        $agent->recordQuery(str_repeat('u', 60) . ' = 3', 90.0);
        $this->now += 0.020;
        $agent->finishRequest(200, 0);

        self::assertCount(1, $this->sent);
        self::assertLessThanOrEqual(330, strlen($this->sent[0]));
        $packet = $this->decode($this->sent[0]);
        self::assertTrue($packet['truncated']);
        // All digests go before any slow sample is dropped.
        self::assertArrayNotHasKey('queries', $packet);
        // Of the slow samples only the slowest survives.
        self::assertCount(1, $packet['slow_queries']);
        $this->assertNum(150.0, $packet['slow_queries'][0]['ms']);
        self::assertStringStartsWith('sss', $packet['slow_queries'][0]['sql']);
        // Attribution is preserved.
        self::assertSame('demo', $packet['ns']);
        self::assertSame('node-a', $packet['node']);
        self::assertSame(3, $packet['query_count']);
        $this->assertNum(360.0, $packet['query_total_ms']);
    }

    public function testSlowSamplesAreDroppedLeastSlowFirstAfterDigests(): void
    {
        $agent = $this->agent(['max_payload_bytes' => 300, 'slow_query_ms' => 10.0, 'max_slow_samples' => 5]);
        $agent->beginRequest('GET', 'api/y');
        // Each SQL normalizes to ~200 bytes, so nothing fits next to the base packet.
        $agent->recordQuery(str_repeat('s', 195) . ' = 1', 150.0);
        $agent->recordQuery(str_repeat('t', 195) . ' = 2', 120.0);
        $agent->recordQuery(str_repeat('u', 195) . ' = 3', 90.0);
        $this->now += 0.020;
        $agent->finishRequest(200, 0);

        self::assertCount(1, $this->sent);
        self::assertLessThanOrEqual(300, strlen($this->sent[0]));
        $packet = $this->decode($this->sent[0]);
        self::assertTrue($packet['truncated']);
        self::assertArrayNotHasKey('queries', $packet);
        self::assertArrayNotHasKey('slow_queries', $packet);
        self::assertSame(3, $packet['query_count']);
        $this->assertNum(360.0, $packet['query_total_ms']);
        self::assertSame(200, $packet['status']);
        self::assertSame('api/y', $packet['route']);
    }

    public function testSlowSamplesKeepTheSlowestWhenOverTheSampleLimit(): void
    {
        $agent = $this->agent(['max_slow_samples' => 2]);
        $agent->beginRequest('GET', 'api/slow');
        $agent->recordQuery('select * from a where id = 1', 150.0);
        $agent->recordQuery('select * from b where id = 2', 300.0);
        $agent->recordQuery('select * from c where id = 3', 200.0);
        $agent->recordQuery('select * from d where id = 4', 250.0);
        $this->now += 0.010;
        $agent->finishRequest(200, 0);

        $packet = $this->decode($this->sent[0]);
        self::assertCount(2, $packet['slow_queries']);
        $this->assertNum(300.0, $packet['slow_queries'][0]['ms']);
        self::assertSame('select * from b where id = ?', $packet['slow_queries'][0]['sql']);
        $this->assertNum(250.0, $packet['slow_queries'][1]['ms']);
        self::assertCount(4, $packet['queries']);
        self::assertSame(4, $packet['query_count']);
        $this->assertNum(900.0, $packet['query_total_ms']);
        $this->assertNum(300.0, $packet['query_max_ms']);
    }

    public function testDigestCountIsBoundedWhileTotalsStayComplete(): void
    {
        $agent = $this->agent(['max_digests' => 2]);
        $agent->beginRequest('GET', 'api/bounded');
        $agent->recordQuery('select * from first where id = 1', 1.0);
        $agent->recordQuery('select * from second where id = 2', 2.0);
        $agent->recordQuery('select * from third where id = 3', 3.0);
        $agent->recordQuery('select * from first where id = 4', 4.0);
        $this->now += 0.010;
        $agent->finishRequest(200, 0);

        $packet = $this->decode($this->sent[0]);
        self::assertSame(4, $packet['query_count']);
        $this->assertNum(10.0, $packet['query_total_ms']);
        $this->assertNum(4.0, $packet['query_max_ms']);
        self::assertCount(2, $packet['queries']);
        $digests = array_column($packet['queries'], 'total_ms', 'sql');
        self::assertArrayHasKey('select * from first where id = ?', $digests);
        self::assertArrayHasKey('select * from second where id = ?', $digests);
        self::assertArrayNotHasKey('select * from third where id = ?', $digests);
        $this->assertNum(5.0, $digests['select * from first where id = ?']);
    }

    public function testUnmatchedPathsAreNormalizedAndMethodsAreSanitized(): void
    {
        $agent = $this->agent();

        $agent->beginRequest('get', '/api/users/123/550e8400-e29b-41d4-a716-446655440000/files/deadbeefdeadbeefdead/');
        $this->now += 0.002;
        $agent->finishRequest(404, 0);
        $packet = $this->onlySent();
        self::assertSame('GET', $packet['m']);
        self::assertSame('api/users/{id}/{id}/files/{hash}', $packet['route']);
        self::assertSame(404, $packet['status']);

        $this->sent = [];
        $agent->beginRequest('BAD METHOD', '/');
        $this->now += 0.002;
        $agent->finishRequest(200, 0);
        $packet = $this->onlySent();
        self::assertSame('OTHER', $packet['m']);
        self::assertSame('/', $packet['route']);

        // Control characters in routes and names never leak raw into JSON.
        $this->sent = [];
        $agent->beginRequest('GET', 'api/weird');
        $agent->setRoute("api/\x00bad\nroute", "name\r\nwith\tcontrol");
        $this->now += 0.002;
        $agent->finishRequest(200, 0);
        $packet = $this->onlySent();
        self::assertStringNotContainsString("\n", $packet['route']);
        self::assertStringNotContainsString("\0", $packet['route']);
        self::assertStringNotContainsString("\n", $packet['route_name']);
        self::assertStringContainsString('api/', $packet['route']);

        // Over-long route and route name are bounded.
        $this->sent = [];
        $agent->beginRequest('GET', 'api/long');
        $agent->setRoute(str_repeat('r', 500), str_repeat('n', 500));
        $this->now += 0.002;
        $agent->finishRequest(200, 0);
        $packet = $this->onlySent();
        self::assertLessThanOrEqual(200, strlen($packet['route']));
        self::assertLessThanOrEqual(160, strlen($packet['route_name']));
    }

    public function testEmitterExceptionsAreSwallowedAndDoNotLeakState(): void
    {
        $calls = 0;
        $captured = [];
        $emit = function (string $payload) use (&$calls, &$captured): bool {
            $calls++;
            if ($calls === 1) {
                throw new RuntimeException('simulated UDP failure');
            }
            $captured[] = $payload;
            return true;
        };
        $agent = $this->agent([], $emit);

        $agent->beginRequest('GET', 'api/one');
        $agent->recordQuery('select * from one where id = 1', 5.0);
        $this->now += 0.010;
        $agent->finishRequest(500, 100);
        self::assertFalse($agent->isRecording());
        self::assertSame(1, $calls);
        self::assertSame([], $captured);

        $agent->beginRequest('GET', 'api/two');
        $this->now += 0.004;
        $agent->finishRequest(200, 100);
        self::assertSame(2, $calls);
        self::assertCount(1, $captured);
        $packet = $this->decode($captured[0]);
        self::assertSame('api/two', $packet['route']);
        self::assertSame(200, $packet['status']);
        self::assertArrayNotHasKey('error', $packet);
        self::assertArrayNotHasKey('queries', $packet);
        self::assertSame(0, $packet['query_count']);
    }

    public function testDisabledAgentRecordsNothing(): void
    {
        $agent = $this->agent(['enabled' => false]);
        self::assertFalse($agent->isEnabled());

        $agent->beginRequest('GET', 'api/anything');
        self::assertFalse($agent->isRecording());
        $agent->setRoute('api/anything', 'anything');
        $agent->recordQuery('select * from t where id = 1', 5000.0);
        $agent->markFailed();
        $agent->finishRequest(500, 100);

        self::assertSame([], $this->sent);
        self::assertFalse($agent->isRecording());
    }

    public function testInvalidQueryTimingsAndStatusesAreClamped(): void
    {
        $agent = $this->agent();
        $agent->beginRequest('GET', 'api/clamp');
        $agent->recordQuery('select 1', -5.0);
        $agent->recordQuery('select 2', NAN);
        $this->now += 0.002;
        // Invalid status falls back to 500.
        $agent->finishRequest(999, -50);
        $packet = $this->onlySent();
        self::assertSame(500, $packet['status']);
        self::assertTrue($packet['error']);
        self::assertSame(0, $packet['mem_bytes']);
        self::assertSame(2, $packet['query_count']);
        $this->assertNum(0.0, $packet['query_total_ms'], 0.0);
        $this->assertNum(0.0, $packet['query_max_ms'], 0.0);
    }
}
