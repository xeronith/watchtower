<?php

declare(strict_types=1);

namespace Watchtower\Laravel\Tests;

use PHPUnit\Framework\TestCase;
use Watchtower\Laravel\Sampler;

final class SamplerTest extends TestCase
{
    public function testOrdinaryRequestsAreSampledWithInverseRateWeight(): void
    {
        $sampler = new Sampler(0.05);

        self::assertSame(20.0, $sampler->weight(false, 0.0));
        self::assertSame(20.0, $sampler->weight(false, 0.049999));
        self::assertSame(0.0, $sampler->weight(false, 0.05));
        self::assertSame(0.0, $sampler->weight(false, 0.999));
    }

    public function testAlwaysSampledCasesBypassTheRate(): void
    {
        $sampler = new Sampler(0.0);
        self::assertSame(1.0, $sampler->weight(true, 0.99));

        $quarter = new Sampler(0.25);
        self::assertSame(1.0, $quarter->weight(true, 0.99));
    }

    public function testZeroRateDropsOrdinaryRequests(): void
    {
        $sampler = new Sampler(0.0);
        self::assertSame(0.0, $sampler->rate());
        self::assertSame(0.0, $sampler->weight(false, 0.0));
        self::assertSame(0.0, $sampler->weight(false, 0.5));
    }

    public function testFullRateSendsEverythingWithWeightOne(): void
    {
        $sampler = new Sampler(1.0);
        self::assertSame(1.0, $sampler->weight(false, 0.0));
        self::assertSame(1.0, $sampler->weight(false, 0.999999));
    }

    public function testRateIsClampedToValidRange(): void
    {
        self::assertSame(0.0, (new Sampler(-0.5))->rate());
        self::assertSame(1.0, (new Sampler(2.5))->rate());
        self::assertSame(0.0, (new Sampler(NAN))->rate());

        $tiny = new Sampler(1e-12);
        self::assertSame(Sampler::MIN_RATE, $tiny->rate());
        self::assertSame(Sampler::MAX_WEIGHT, $tiny->weight(false, 0.0));
    }

    public function testWeightsAreRoundedAndAtLeastOne(): void
    {
        self::assertSame(10.0, (new Sampler(0.1))->weight(false, 0.05));
        self::assertSame(3.333333, (new Sampler(0.3))->weight(false, 0.05));
        self::assertSame(1.0, (new Sampler(0.9999999))->weight(false, 0.5));
    }

    public function testInjectedRandomSourceIsUsed(): void
    {
        $sampled = new Sampler(0.5, static fn (): float => 0.2);
        self::assertSame(2.0, $sampled->weight(false));

        $dropped = new Sampler(0.5, static fn (): float => 0.7);
        self::assertSame(0.0, $dropped->weight(false));
    }

    public function testBoundaryAndBrokenRandomDraws(): void
    {
        $sampler = new Sampler(0.25);

        // A broken RNG returning NaN is treated as 0 and sampled, never fatal.
        self::assertSame(4.0, $sampler->weight(false, NAN));
        self::assertSame(4.0, $sampler->weight(false, -1.0));
        self::assertSame(0.0, $sampler->weight(false, 1.0));
        self::assertSame(0.0, $sampler->weight(false, 1.5));
    }

    public function testObservedSamplingRateMatchesConfiguredRate(): void
    {
        $sampler = new Sampler(0.1);
        $sent = 0;
        $weightTotal = 0.0;
        $trials = 20000;
        for ($i = 0; $i < $trials; $i++) {
            $weight = $sampler->weight(false);
            if ($weight > 0.0) {
                $sent++;
                $weightTotal += $weight;
            }
        }

        // About 4 sigma for a binomial(n=20000, p=0.1): sd(rate) ~ 0.0021.
        self::assertEqualsWithDelta(0.1, $sent / $trials, 0.0085);
        // Horvitz-Thompson estimate should recover the true request count.
        self::assertEqualsWithDelta($trials, $weightTotal, $trials * 0.085);
    }
}
