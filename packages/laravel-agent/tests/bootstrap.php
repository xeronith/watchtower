<?php

declare(strict_types=1);

require __DIR__.'/../vendor/autoload.php';

if (!defined('XHPROF_FLAGS_CPU')) {
    define('XHPROF_FLAGS_CPU', 2);
}

if (!defined('XHPROF_FLAGS_MEMORY')) {
    define('XHPROF_FLAGS_MEMORY', 4);
}

// Minimal XHProf stubs so profiling can be exercised without the extension.
if (!function_exists('xhprof_enable')) {
    function xhprof_enable(int $flags = 0): void
    {
        $GLOBALS['__watchtower_xhprof_flags'] = $flags;
    }
}

if (!function_exists('xhprof_disable')) {
    function xhprof_disable(): array
    {
        $raw = $GLOBALS['__watchtower_xhprof_raw'] ?? [];

        return is_array($raw) ? $raw : [];
    }
}
