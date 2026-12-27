<?php

declare(strict_types=1);

namespace Watchtower\Laravel\Profiling;

/**
 * Converts raw xhprof_disable() call-graph edges into the compact JSON shape
 * accepted by the collector's profile ingest endpoint.
 */
final class XhprofNormalizer
{
    public function normalize(array $raw, int $maxEdges = 300): array
    {
        $maxEdges = max(1, min(1000, $maxEdges));
        $edges = [];

        foreach ($raw as $key => $metrics) {
            if (!is_string($key) || !is_array($metrics)) {
                continue;
            }
            $separator = strpos($key, '==>');
            if ($separator === false) {
                // Root totals such as "main()" have no caller edge.
                continue;
            }
            $parent = self::name(substr($key, 0, $separator));
            $function = self::name(substr($key, $separator + 3));
            if ($parent === '' || $function === '') {
                continue;
            }

            $calls = self::number($metrics['ct'] ?? 0, 1e12);
            $wallMs = self::number($metrics['wt'] ?? 0, 1e15) / 1000.0;
            $cpuMs = self::number($metrics['cpu'] ?? 0, 1e15) / 1000.0;
            $memBytes = self::number($metrics['mu'] ?? 0, 1e15);

            if ($calls <= 0.0 && $wallMs <= 0.0 && $cpuMs <= 0.0 && $memBytes <= 0.0) {
                continue;
            }

            $edgeKey = $parent . "\0" . $function;
            if (!isset($edges[$edgeKey])) {
                $edges[$edgeKey] = [
                    'parent' => $parent,
                    'function' => $function,
                    'calls' => 0.0,
                    'wall_ms' => 0.0,
                    'cpu_ms' => 0.0,
                    'mem_bytes' => 0.0,
                ];
            }
            $edges[$edgeKey]['calls'] += $calls;
            $edges[$edgeKey]['wall_ms'] += $wallMs;
            $edges[$edgeKey]['cpu_ms'] += $cpuMs;
            $edges[$edgeKey]['mem_bytes'] += $memBytes;
        }

        $list = array_values($edges);
        usort($list, static function (array $a, array $b): int {
            return ($b['cpu_ms'] <=> $a['cpu_ms'])
                ?: ($b['wall_ms'] <=> $a['wall_ms'])
                ?: ($b['mem_bytes'] <=> $a['mem_bytes'])
                ?: strcmp($a['function'], $b['function'])
                ?: strcmp($a['parent'], $b['parent']);
        });

        return array_map(static fn (array $edge): array => [
            'parent' => $edge['parent'],
            'function' => $edge['function'],
            'calls' => round(max(0.0, $edge['calls']), 3),
            'wall_ms' => round(max(0.0, $edge['wall_ms']), 4),
            'cpu_ms' => round(max(0.0, $edge['cpu_ms']), 4),
            'mem_bytes' => round(max(0.0, $edge['mem_bytes']), 0),
        ], array_slice($list, 0, $maxEdges));
    }

    private static function name(string $value): string
    {
        $value = strip_tags($value);
        $value = preg_replace('/[\x00-\x1F\x7F]+/', '', $value) ?? '';
        $value = trim($value);
        return strlen($value) > 512 ? substr($value, 0, 512) : $value;
    }

    private static function number(mixed $value, float $max): float
    {
        if (!is_numeric($value)) {
            return 0.0;
        }
        $number = (float) $value;
        if (!is_finite($number) || $number <= 0.0) {
            return 0.0;
        }
        return min($max, $number);
    }
}
