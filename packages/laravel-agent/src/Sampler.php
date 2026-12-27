<?php

declare(strict_types=1);

namespace Watchtower\Laravel;

/**
 * Decides whether an ordinary request is emitted and which weight it carries.
 *
 * Errors (4xx/5xx/exceptions) and slow requests bypass sampling and are always
 * sent with weight 1. Ordinary 2xx/3xx requests are sent with probability
 * `rate` and weight `1/rate`, so summing weights in the collector estimates the
 * true request count without bias.
 */
final class Sampler
{
    /** Rates below this would need weights above the collector's 1e6 limit. */
    public const MIN_RATE = 0.000001;
    public const MAX_WEIGHT = 1000000.0;

    private float $rate;

    /** @var callable(): float */
    private $random;

    /** @param (callable(): float)|null $random returns a float in [0, 1) */
    public function __construct(float $rate, ?callable $random = null)
    {
        if (is_nan($rate) || $rate < 0.0) {
            $rate = 0.0;
        }
        if ($rate > 1.0) {
            $rate = 1.0;
        }
        if ($rate > 0.0 && $rate < self::MIN_RATE) {
            $rate = self::MIN_RATE;
        }
        $this->rate = $rate;
        $this->random = $random ?? static function (): float {
            return random_int(0, PHP_INT_MAX) / (PHP_INT_MAX + 1);
        };
    }

    public function rate(): float
    {
        return $this->rate;
    }

    /**
     * Returns 0.0 when the request must not be emitted, otherwise its weight
     * (>= 1.0). `$always` is true for errors, slow requests and slow queries.
     * `$unit` overrides the random draw for deterministic tests.
     */
    public function weight(bool $always, ?float $unit = null): float
    {
        if ($always) {
            return 1.0;
        }
        if ($this->rate <= 0.0) {
            return 0.0;
        }
        if ($this->rate >= 1.0) {
            return 1.0;
        }

        $u = $unit ?? (float) ($this->random)();
        if (!is_finite($u) || $u < 0.0) {
            $u = 0.0;
        }
        if ($u >= 1.0) {
            return 0.0;
        }
        if ($u >= $this->rate) {
            return 0.0;
        }

        $weight = round(1.0 / $this->rate, 6);
        if ($weight < 1.0) {
            $weight = 1.0;
        }
        return min($weight, self::MAX_WEIGHT);
    }
}
