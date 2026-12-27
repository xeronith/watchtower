<?php

declare(strict_types=1);

namespace Watchtower\Laravel;

/**
 * Turns raw SQL into a bounded, literal-free digest suitable for grouping.
 *
 * Every string, number, placeholder and quoted literal becomes "?", comments
 * are dropped, keywords/identifiers are lower-cased, placeholder lists and
 * repeated tuples collapse, and whitespace is collapsed. The input text is
 * scanned once, byte by byte, with no backtracking-prone regular expressions,
 * so a hostile or huge statement cannot stall a request.
 */
final class SqlNormalizer
{
    public const MAX_BYTES = 240;

    public function normalize(string $sql): string
    {
        $length = strlen($sql);
        if ($length === 0) {
            return '';
        }

        $tokens = [];
        $i = 0;

        while ($i < $length) {
            $c = $sql[$i];

            // Whitespace (including form feed / vertical tab).
            if ($c === ' ' || $c === "\t" || $c === "\n" || $c === "\r" || $c === "\f" || $c === "\v") {
                $i++;
                continue;
            }

            // -- line comment
            if ($c === '-' && $i + 1 < $length && $sql[$i + 1] === '-') {
                $newline = strpos($sql, "\n", $i + 2);
                $i = $newline === false ? $length : $newline + 1;
                continue;
            }

            // # line comment (MySQL)
            if ($c === '#') {
                $newline = strpos($sql, "\n", $i + 1);
                $i = $newline === false ? $length : $newline + 1;
                continue;
            }

            // /* block comment */ (also covers MySQL /*! ... */ hints)
            if ($c === '/' && $i + 1 < $length && $sql[$i + 1] === '*') {
                $end = strpos($sql, '*/', $i + 2);
                $i = $end === false ? $length : $end + 2;
                continue;
            }

            // Postgres dollar-quoted string: $tag$ ... $tag$ or $$ ... $$
            if ($c === '$' && preg_match('/\G\$([A-Za-z_][A-Za-z0-9_]*)?\$/', $sql, $m, 0, $i) === 1) {
                $tag = $m[0];
                $end = strpos($sql, $tag, $i + strlen($tag));
                $i = $end === false ? $length : $end + strlen($tag);
                $tokens[] = '?';
                continue;
            }

            // Positional placeholder $1, $2, ...
            if ($c === '$' && $i + 1 < $length && ctype_digit($sql[$i + 1])) {
                $i += 2;
                while ($i < $length && ctype_digit($sql[$i])) {
                    $i++;
                }
                $tokens[] = '?';
                continue;
            }

            // Single-quoted string. Prefixes such as E'..' or N'..' arrive here
            // as a separate word token followed by "?", which is still safe.
            if ($c === "'") {
                $i = $this->skipQuoted($sql, $i, $length, "'");
                $tokens[] = '?';
                continue;
            }

            // Double-quoted token: identifiers in standard SQL, but strings in
            // MySQL's default mode, so treat it as a literal and never leak it.
            if ($c === '"') {
                $i = $this->skipQuoted($sql, $i, $length, '"');
                $tokens[] = '?';
                continue;
            }

            // Backtick-quoted identifier (MySQL): keep the name, it is not data.
            if ($c === '`') {
                $end = strpos($sql, '`', $i + 1);
                if ($end === false) {
                    $tokens[] = '?';
                    $i = $length;
                    continue;
                }
                $identifier = substr($sql, $i + 1, $end - $i - 1);
                $tokens[] = '`' . strtolower($this->scrub($identifier)) . '`';
                $i = $end + 1;
                continue;
            }

            // Numeric literal (integer, decimal, exponent, 0x hex).
            if (ctype_digit($c) || ($c === '.' && $i + 1 < $length && ctype_digit($sql[$i + 1]))) {
                if ($c === '0' && $i + 1 < $length && ($sql[$i + 1] === 'x' || $sql[$i + 1] === 'X')) {
                    $i += 2;
                    while ($i < $length && ctype_xdigit($sql[$i])) {
                        $i++;
                    }
                    $tokens[] = '?';
                    continue;
                }
                while ($i < $length && (ctype_digit($sql[$i]) || $sql[$i] === '.')) {
                    $i++;
                }
                if ($i < $length && ($sql[$i] === 'e' || $sql[$i] === 'E')) {
                    $j = $i + 1;
                    if ($j < $length && ($sql[$j] === '+' || $sql[$j] === '-')) {
                        $j++;
                    }
                    if ($j < $length && ctype_digit($sql[$j])) {
                        $i = $j;
                        while ($i < $length && ctype_digit($sql[$i])) {
                            $i++;
                        }
                    }
                }
                $tokens[] = '?';
                continue;
            }

            // "::" cast: two literal colons, never a named placeholder.
            if ($c === ':' && $i + 1 < $length && $sql[$i + 1] === ':') {
                $tokens[] = '::';
                $i += 2;
                continue;
            }

            // Named placeholder :name (kept distinct from casts and "12:30").
            if ($c === ':' && $i + 1 < $length && (ctype_alpha($sql[$i + 1]) || $sql[$i + 1] === '_')
                && ($i === 0 || (!ctype_alnum($sql[$i - 1]) && $sql[$i - 1] !== '_' && $sql[$i - 1] !== ':'))) {
                $i += 2;
                while ($i < $length && (ctype_alnum($sql[$i]) || $sql[$i] === '_')) {
                    $i++;
                }
                $tokens[] = '?';
                continue;
            }

            // Positional placeholder "?".
            if ($c === '?') {
                $tokens[] = '?';
                $i++;
                continue;
            }

            // Unquoted keyword / identifier.
            if (ctype_alpha($c) || $c === '_' || ord($c) >= 0x80) {
                $start = $i;
                $i++;
                while ($i < $length) {
                    $ch = $sql[$i];
                    if (ctype_alnum($ch) || $ch === '_' || $ch === '$' || ord($ch) >= 0x80) {
                        $i++;
                        continue;
                    }
                    break;
                }
                $tokens[] = strtolower($this->scrub(substr($sql, $start, $i - $start)));
                continue;
            }

            // Remaining punctuation and operators (one token each).
            $tokens[] = $c;
            $i++;
        }

        if ($tokens === []) {
            return '';
        }

        $normalized = implode(' ', $tokens);

        // Collapse placeholder tuples: (?, ?), (?, ?) -> (?+) and IN (?, ?) -> in (?).
        $tuple = '\( \?(?: , \?)* \)';
        $collapsed = preg_replace('/(?:' . $tuple . ')(?: , ' . $tuple . ')*/', '(?+)', $normalized);
        if (is_string($collapsed)) {
            $normalized = $collapsed;
        }
        $collapsed = preg_replace('/\b(in) \(\?\+\)/', '$1 (?)', $normalized);
        if (is_string($collapsed)) {
            $normalized = $collapsed;
        }

        $normalized = trim($normalized);
        if (strlen($normalized) > self::MAX_BYTES) {
            $normalized = rtrim(substr($normalized, 0, self::MAX_BYTES - 3)) . '...';
        }
        return $normalized;
    }

    /**
     * Consumes a quoted run starting at the opening quote. Handles both doubled
     * quotes ('' / "") and backslash escapes, so MySQL and standard SQL inputs
     * can never terminate a literal early and leak the remainder as SQL.
     */
    private function skipQuoted(string $sql, int $i, int $length, string $quote): int
    {
        $i++; // opening quote
        while ($i < $length) {
            $ch = $sql[$i];
            if ($ch === '\\') {
                $i += 2;
                continue;
            }
            if ($ch === $quote) {
                if ($i + 1 < $length && $sql[$i + 1] === $quote) {
                    $i += 2;
                    continue;
                }
                return $i + 1;
            }
            $i++;
        }
        return $length;
    }

    /** Non-ASCII bytes become "?" so truncation is always valid UTF-8 and safe. */
    private function scrub(string $value): string
    {
        $scrubbed = preg_replace('/[^\x20-\x7E]/', '?', $value);
        return is_string($scrubbed) ? $scrubbed : '';
    }
}
