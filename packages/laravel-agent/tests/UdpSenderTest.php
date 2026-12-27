<?php

declare(strict_types=1);

namespace Watchtower\Laravel\Tests;

use InvalidArgumentException;
use PHPUnit\Framework\TestCase;
use Watchtower\Laravel\UdpSender;

final class UdpSenderTest extends TestCase
{
    public function testRejectsHostnamesToKeepDnsOffTheRequestPath(): void
    {
        foreach (['collector', 'collector.default.svc.cluster.local', 'localhost', '127.0.0.1.example', '', ' '] as $host) {
            try {
                new UdpSender($host, 9109);
                self::fail("hostname '{$host}' should have been rejected");
            } catch (InvalidArgumentException $e) {
                self::assertStringContainsString('IP', $e->getMessage());
            }
        }
    }

    public function testRejectsInvalidPorts(): void
    {
        foreach ([0, -1, 65536, 70000] as $port) {
            try {
                new UdpSender('127.0.0.1', $port);
                self::fail("port {$port} should have been rejected");
            } catch (InvalidArgumentException) {
                self::addToAssertionCount(1);
            }
        }
    }

    public function testAcceptsIpLiteralsIncludingBracketedIpv6(): void
    {
        $v4 = new UdpSender('127.0.0.1', 9109);
        self::assertInstanceOf(UdpSender::class, $v4);
        $v4->close();

        $v6 = new UdpSender('::1', 9109);
        self::assertInstanceOf(UdpSender::class, $v6);
        $v6->close();

        $bracketed = new UdpSender('[::1]', 9109);
        self::assertInstanceOf(UdpSender::class, $bracketed);
        $bracketed->close();
    }

    public function testSendsDatagramToLocalUdpSocket(): void
    {
        $server = @stream_socket_server('udp://127.0.0.1:0', $errno, $errstr, STREAM_SERVER_BIND);
        if ($server === false) {
            self::markTestSkipped("cannot bind local UDP socket: {$errstr}");
        }
        stream_set_blocking($server, false);
        $address = stream_socket_get_name($server, false);
        $port = (int) substr($address, strrpos($address, ':') + 1);

        $sender = new UdpSender('127.0.0.1', $port);
        $payload = str_repeat('a', UdpSender::MAX_DATAGRAM_BYTES);
        self::assertTrue($sender->send($payload));

        $received = $this->receive($server);
        self::assertSame($payload, $received);
        $sender->close();
        fclose($server);
    }

    public function testRejectsEmptyAndOversizedPayloadsWithoutSending(): void
    {
        $server = @stream_socket_server('udp://127.0.0.1:0', $errno, $errstr, STREAM_SERVER_BIND);
        if ($server === false) {
            self::markTestSkipped("cannot bind local UDP socket: {$errstr}");
        }
        stream_set_blocking($server, false);
        $address = stream_socket_get_name($server, false);
        $port = (int) substr($address, strrpos($address, ':') + 1);

        $sender = new UdpSender('127.0.0.1', $port);
        self::assertFalse($sender->send(''));
        self::assertFalse($sender->send(str_repeat('b', UdpSender::MAX_DATAGRAM_BYTES + 1)));

        // Nothing should arrive for rejected payloads.
        self::assertFalse(@stream_socket_recvfrom($server, 2048));
        $sender->close();
        fclose($server);
    }

    public function testSendAfterCloseFailsOpen(): void
    {
        $sender = new UdpSender('127.0.0.1', 9109);
        $sender->close();
        self::assertFalse($sender->send('{"v":1}'));
        $sender->close(); // idempotent
    }

    public function testSendToIpv6Loopback(): void
    {
        $server = @stream_socket_server('udp://[::1]:0', $errno, $errstr, STREAM_SERVER_BIND);
        if ($server === false) {
            self::markTestSkipped('IPv6 loopback is not available in this environment');
        }
        stream_set_blocking($server, false);
        $address = stream_socket_get_name($server, false);
        $port = (int) substr($address, strrpos($address, ':') + 1);

        $sender = new UdpSender('::1', $port);
        self::assertTrue($sender->send('hello-v6'));
        self::assertSame('hello-v6', $this->receive($server));
        $sender->close();
        fclose($server);
    }

    /** @param resource $server */
    private function receive($server): string
    {
        $deadline = microtime(true) + 1.0;
        while (microtime(true) < $deadline) {
            $data = @stream_socket_recvfrom($server, 2048);
            if (is_string($data) && $data !== '') {
                return $data;
            }
            usleep(2000);
        }
        self::fail('no UDP datagram received within 1s');
    }
}
