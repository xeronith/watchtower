<?php

declare(strict_types=1);

namespace Watchtower\Laravel;

use InvalidArgumentException;
use RuntimeException;

/**
 * Fire-and-forget UDP sender.
 *
 * The collector host must be an IP literal, checked here, so sending never
 * performs a DNS lookup on the request path. The socket is created once (when
 * the service provider builds the agent) and is non-blocking: if the kernel
 * send buffer is full the datagram is dropped instead of waiting.
 */
final class UdpSender
{
    public const MAX_DATAGRAM_BYTES = 1400;

    /** @var resource|null */
    private $socket = null;

    private bool $closed = false;

    /**
     * @throws InvalidArgumentException when host is not an IPv4/IPv6 literal or port is invalid
     * @throws RuntimeException when the UDP socket cannot be opened
     */
    public function __construct(string $host, int $port)
    {
        $host = trim($host, " \t\n\r\0\x0B[]");
        if ($host === '' || filter_var($host, FILTER_VALIDATE_IP) === false) {
            throw new InvalidArgumentException(
                'Watchtower collector host must be an IPv4 or IPv6 literal; hostnames are rejected to keep DNS off the request path.'
            );
        }
        if ($port < 1 || $port > 65535) {
            throw new InvalidArgumentException('Watchtower collector port must be between 1 and 65535.');
        }

        $uri = 'udp://' . (str_contains($host, ':') ? '[' . $host . ']' : $host) . ':' . $port;
        $errno = 0;
        $errstr = '';
        $socket = @stream_socket_client($uri, $errno, $errstr, 1.0, STREAM_CLIENT_CONNECT);
        if ($socket === false) {
            throw new RuntimeException(sprintf('unable to open UDP socket to %s: %s (%d)', $uri, $errstr, $errno));
        }
        stream_set_blocking($socket, false);
        $this->socket = $socket;
    }

    /**
     * Sends one datagram and returns true only when the whole payload was
     * handed to the kernel. False means dropped (never throws).
     */
    public function send(string $payload): bool
    {
        if ($this->closed || $this->socket === null) {
            return false;
        }
        $length = strlen($payload);
        if ($length === 0 || $length > self::MAX_DATAGRAM_BYTES) {
            return false;
        }
        $written = @stream_socket_sendto($this->socket, $payload);
        return $written === $length;
    }

    public function close(): void
    {
        if ($this->closed) {
            return;
        }
        $this->closed = true;
        if (is_resource($this->socket)) {
            @fclose($this->socket);
        }
        $this->socket = null;
    }

    public function __destruct()
    {
        $this->close();
    }
}
