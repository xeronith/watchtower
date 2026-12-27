// Package ingest accepts version 1 packets over UDP (the request-path path used
// by the Laravel agent) and, optionally, over an authenticated HTTP batch
// endpoint. Both feeds are validated and pushed into the bounded ring buffer.
package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync/atomic"

	"watchtower/internal/model"
	"watchtower/internal/ring"
)

// ParsePacket decodes one datagram-sized JSON packet. Trailing JSON and
// oversized payloads are rejected so the UDP reader never does unbounded work.
func ParsePacket(data []byte) (*model.Packet, error) {
	if len(data) == 0 || len(data) > model.MaxPacketBytes {
		return nil, fmt.Errorf("packet size %d is outside 1..%d bytes", len(data), model.MaxPacketBytes)
	}
	var p model.Packet
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&p); err != nil {
		return nil, fmt.Errorf("decode packet: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errors.New("packet has trailing data")
	}
	if err := model.ValidateAndNormalize(&p); err != nil {
		return nil, err
	}
	return &p, nil
}

// UDPServer reads datagrams and never writes back. A full ring evicts the
// oldest packet; the socket read loop itself is never blocked by storage.
type UDPServer struct {
	conn     *net.UDPConn
	packets  *ring.Ring[*model.Packet]
	logger   *slog.Logger
	received atomic.Uint64
	dropped  atomic.Uint64
}

func NewUDPServer(addr string, packets *ring.Ring[*model.Packet], logger *slog.Logger) (*UDPServer, error) {
	if packets == nil {
		return nil, errors.New("nil packet ring")
	}
	udpAddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, fmt.Errorf("resolve UDP listen address %q: %w", addr, err)
	}
	conn, err := net.ListenUDP("udp", udpAddr)
	if err != nil {
		return nil, fmt.Errorf("listen UDP on %q: %w", addr, err)
	}
	// Best effort: a larger kernel receive buffer absorbs bursts during a
	// short storage stall. Failure here is not fatal.
	_ = conn.SetReadBuffer(4 << 20)
	return &UDPServer{conn: conn, packets: packets, logger: logger}, nil
}

func (s *UDPServer) Addr() net.Addr {
	return s.conn.LocalAddr()
}

func (s *UDPServer) Close() error {
	return s.conn.Close()
}

// Received and Dropped count datagrams, not packets accepted into the ring.
func (s *UDPServer) Received() uint64 { return s.received.Load() }
func (s *UDPServer) Dropped() uint64  { return s.dropped.Load() }

// Serve blocks until ctx is cancelled or the socket is closed. Read buffers are
// fixed per server goroutine, not per datagram.
func (s *UDPServer) Serve(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = s.conn.Close()
		case <-done:
		}
	}()
	defer close(done)

	// Larger than MaxPacketBytes on purpose: an oversized datagram is observed
	// as n > 1400 and dropped instead of being silently truncated into a packet.
	buf := make([]byte, 2048)
	for {
		n, _, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return fmt.Errorf("read UDP datagram: %w", err)
		}
		s.ProcessDatagram(buf[:n])
	}
}

// ProcessDatagram is exported for the UDP loop and tests. It fails open: any
// parse, validation or size error increments dropped and returns.
func (s *UDPServer) ProcessDatagram(data []byte) {
	s.received.Add(1)
	if len(data) == 0 || len(data) > model.MaxPacketBytes {
		s.dropped.Add(1)
		return
	}
	p, err := ParsePacket(data)
	if err != nil {
		s.dropped.Add(1)
		return
	}
	s.packets.Push(p)
}
