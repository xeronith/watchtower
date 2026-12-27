<?php

declare(strict_types=1);

namespace Watchtower\Laravel\Tests;

use PHPUnit\Framework\Attributes\DataProvider;
use PHPUnit\Framework\TestCase;
use Watchtower\Laravel\SqlNormalizer;

final class SqlNormalizerTest extends TestCase
{
    private SqlNormalizer $normalizer;

    protected function setUp(): void
    {
        $this->normalizer = new SqlNormalizer();
    }

    /** @return iterable<string, array{string, string}> */
    public static function digests(): iterable
    {
        yield 'numbers and case' => [
            'SELECT * FROM users WHERE id = 42',
            'select * from users where id = ?',
        ];
        yield 'whitespace and keywords' => [
            "select\t*\nfrom\r\n   users   where  id=17",
            'select * from users where id = ?',
        ];
        yield 'single quoted string with doubled quote' => [
            "select * from users where name = 'O''Brien'",
            'select * from users where name = ?',
        ];
        yield 'single quoted string with backslash escape' => [
            "select * from users where name = 'it\\'s me' and active = 1",
            'select * from users where name = ? and active = ?',
        ];
        yield 'double quoted token is never leaked' => [
            'select * from users where name = "bob"',
            'select * from users where name = ?',
        ];
        yield 'backtick identifiers are kept' => [
            'SELECT `user_id` FROM `users` WHERE `id` = 7',
            'select `user_id` from `users` where `id` = ?',
        ];
        yield 'line and block comments removed' => [
            "SELECT /* trace-id=abc */ * FROM users -- trailing\nWHERE id = 5 # mysql",
            'select * from users where id = ?',
        ];
        yield 'comment between tokens does not glue words' => [
            'select/*x*/1',
            'select ?',
        ];
        yield 'in list literals collapse' => [
            'select * from users where id in (1, 2, 3)',
            'select * from users where id in (?)',
        ];
        yield 'in list placeholders collapse the same way' => [
            'select * from users where id in (?, ?, ?)',
            'select * from users where id in (?)',
        ];
        yield 'single element in list is stable' => [
            'select * from users where id in (?)',
            'select * from users where id in (?)',
        ];
        yield 'multi-row values tuples collapse' => [
            "insert into jobs (a, b) values (1, 'x'), (2, 'y'), (3, 'z')",
            'insert into jobs ( a , b ) values (?+)',
        ];
        yield 'postgres casts dollar quotes and placeholders' => [
            'select $$secret$$::text, created_at::date from t where x = $1 and y = :name',
            'select ? :: text , created_at :: date from t where x = ? and y = ?',
        ];
        yield 'numeric formats' => [
            'select 0x1F, 1.5e-3, .5, -12',
            'select ? , ? , ? , - ?',
        ];
        yield 'mysql double quote string and hash comment' => [
            "select * from t where a = \"value\" # note\nand b = 2",
            'select * from t where a = ? and b = ?',
        ];
        yield 'backslash quote cannot end a literal early' => [
            "select * from t where a = 'x\\' OR 1=1 --' and b = 2",
            'select * from t where a = ? and b = ?',
        ];
        yield 'unterminated string consumes the rest' => [
            "select * from t where a = 'never closed and b = 2",
            'select * from t where a = ?',
        ];
        yield 'empty and comment only' => ['   -- nothing here', ''];
    }

    #[DataProvider('digests')]
    public function testNormalizes(string $input, string $expected): void
    {
        self::assertSame($expected, $this->normalizer->normalize($input));
    }

    public function testTruncatesToMaxBytesOnAsciiBoundary(): void
    {
        $digest = $this->normalizer->normalize('select ' . str_repeat('a', 500) . ' from t');
        self::assertSame(SqlNormalizer::MAX_BYTES, strlen($digest));
        self::assertStringEndsWith('...', $digest);
    }

    public function testNonAsciiBytesAreScrubbedSoTruncationStaysValid(): void
    {
        $digest = $this->normalizer->normalize("select * from café where name = 'Zoë'");
        // Both UTF-8 bytes of "é" become "?", one per byte.
        self::assertSame('select * from caf?? where name = ?', $digest);
        self::assertTrue(mb_check_encoding($digest, 'UTF-8'));
    }

    public function testSameQueryWithDifferentLiteralsHasSameDigest(): void
    {
        $a = $this->normalizer->normalize("select * from orders where user_id = 12 and status = 'paid'");
        $b = $this->normalizer->normalize("select * from orders where user_id = 987654 and status = 'failed'");
        self::assertSame($a, $b);
    }
}
