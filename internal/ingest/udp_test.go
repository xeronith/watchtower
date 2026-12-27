package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"watchtower/internal/model"
	"watchtower/internal/ring"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func validPacketJSON(t *testing.T) []byte {
	t.Helper()
	p := model.Packet{
		V:            1,
		Pod:          "app-1",
		Namespace:    "demo",
		Node:         "node-a",
		TS:           time.Date(2026, 12, 27, 10, 0, 10, 0, time.UTC).UnixMilli(),
		Method:       "GET",
		Route:        "api/users/{id}",
		Status:       200,
		DurationMS:   12,
		MemoryBytes:  2 << 20,
		Weight:       20,
		QueryCount:   1,
		QueryTotalMS: 2,
		QueryMaxMS:   2,
		Digests: []model.Digest{{
			SQL: "select * from users where id = ?", Count: 1, TotalMS: 2, MaxMS: 2,
		}},
	}
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestParsePacketValidation(t *testing.T) {
	good := validPacketJSON(t)
	p, err := ParsePacket(good)
	if err != nil {
		t.Fatalf("valid packet rejected: %v", err)
	}
	if p.Method != "GET" || p.Weight != 20 || len(p.Digests) != 1 {
		t.Fatalf("unexpected parsed packet: %+v", p)
	}

	cases := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"oversized", bytes.Repeat([]byte(" "), model.MaxPacketBytes+1)},
		{"invalid json", []byte("{")},
		{"trailing json", append(append([]byte{}, good...), []byte(`{"v":1}`)...)},
		{"wrong version", []byte(strings.Replace(string(good), `"v":1`, `"v":2`, 1))},
		{"missing pod", []byte(strings.Replace(string(good), `"pod":"app-1"`, `"pod":""`, 1))},
		{"huge weight", []byte(strings.Replace(string(good), `"weight":20`, `"weight":1e9`, 1))},
	}
	if _, err := ParsePacket(nil); err == nil {
		t.Fatal("nil packet accepted")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParsePacket(tc.data); err == nil {
				t.Fatalf("expected %s to be rejected", tc.name)
			}
		})
	}

	// Malformed nested query entries are dropped without losing the request.
	withBadDigest := []byte(strings.Replace(string(good), `"count":1`, `"count":0`, 1))
	p, err = ParsePacket(withBadDigest)
	if err != nil {
		t.Fatalf("packet with empty digest entry should still be accepted: %v", err)
	}
	if len(p.Digests) != 0 {
		t.Fatalf("invalid digest entry kept: %+v", p.Digests)
	}
}

func TestUDPServerIngestsDropsAndOversize(t *testing.T) {
	packets := ring.New[*model.Packet](8)
	srv, err := NewUDPServer("127.0.0.1:0", packets, discardLogger())
	if err != nil {
		t.Fatalf("NewUDPServer: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()

	conn, err := net.Dial("udp", srv.Addr().String())
	if err != nil {
		cancel()
		t.Fatalf("dial UDP: %v", err)
	}
	defer conn.Close()

	good := validPacketJSON(t)
	if _, err := conn.Write(good); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return packets.Len() == 1 })
	if _, err := conn.Write([]byte(`{"v":1}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(bytes.Repeat([]byte("x"), model.MaxPacketBytes+1)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return srv.Received() == 3 && srv.Dropped() == 2 })
	if packets.Len() != 1 {
		t.Fatalf("ring length = %d, want 1", packets.Len())
	}
	got := packets.PopN(1)[0]
	if got.Pod != "app-1" || got.Route != "api/users/{id}" {
		t.Fatalf("unexpected packet: %+v", got)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve returned error on shutdown: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not stop after context cancellation")
	}
}

func TestBatchIngestAuthBatchingAndLimits(t *testing.T) {
	good := validPacketJSON(t)

	t.Run("disabled without token", func(t *testing.T) {
		h := NewBatchHandler(ring.New[*model.Packet](4), "", discardLogger())
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/ingest", bytes.NewReader([]byte(`{"packets":[]}`))))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
	})

	t.Run("rejects missing and wrong bearer", func(t *testing.T) {
		h := NewBatchHandler(ring.New[*model.Packet](4), "ingest-secret", discardLogger())
		for _, header := range []string{"", "Bearer wrong", "Basic ingest-secret", "ingest-secret"} {
			req := httptest.NewRequest(http.MethodPost, "/v1/ingest", bytes.NewReader([]byte(`{"packets":[]}`)))
			if header != "" {
				req.Header.Set("Authorization", header)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("header %q: status = %d, want 401", header, rec.Code)
			}
		}
	})

	t.Run("accepts valid packets and drops invalid ones", func(t *testing.T) {
		packets := ring.New[*model.Packet](4)
		h := NewBatchHandler(packets, "ingest-secret", discardLogger())
		body := append(append([]byte(`{"packets":[`), good...), []byte(`,{"v":1},{"v":1}],"extra":"ignored"}`+"\n  ")...)
		req := httptest.NewRequest(http.MethodPost, "/v1/ingest", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer ingest-secret")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var res map[string]int
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if res["accepted"] != 1 || res["dropped"] != 2 {
			t.Fatalf("response = %v, want accepted=1 dropped=2", res)
		}
		if packets.Len() != 1 {
			t.Fatalf("ring len = %d, want 1 valid packet", packets.Len())
		}
		if h.Received() != 3 || h.Dropped() != 2 {
			t.Fatalf("handler counters received=%d dropped=%d", h.Received(), h.Dropped())
		}
	})

	t.Run("rejects trailing data after batch object", func(t *testing.T) {
		packets := ring.New[*model.Packet](4)
		h := NewBatchHandler(packets, "ingest-secret", discardLogger())
		for _, suffix := range []string{` {"packets":[]}`, `{}`, `garbage`} {
			body := append(append([]byte(`{"packets":[`), good...), []byte(`]}`+suffix)...)
			req := httptest.NewRequest(http.MethodPost, "/v1/ingest", bytes.NewReader(body))
			req.Header.Set("Authorization", "Bearer ingest-secret")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("suffix %q: status = %d, want 400", suffix, rec.Code)
			}
		}
		if packets.Len() != 0 {
			t.Fatalf("ring len = %d, want 0 packets from rejected bodies", packets.Len())
		}
		if h.Received() != 0 {
			t.Fatalf("received = %d, want 0", h.Received())
		}
	})

	t.Run("rejects too many packets", func(t *testing.T) {
		h := NewBatchHandler(ring.New[*model.Packet](4), "tok", discardLogger())
		var body bytes.Buffer
		body.WriteString(`{"packets":[`)
		item := `{"v":1,"pod":"p","m":"GET","route":"r","status":200,"duration_ms":1,"weight":1,"ts":1}`
		for i := 0; i < MaxBatchPackets+1; i++ {
			if i > 0 {
				body.WriteByte(',')
			}
			body.WriteString(item)
		}
		body.WriteString(`]}`)
		req := httptest.NewRequest(http.MethodPost, "/v1/ingest", &body)
		req.Header.Set("Authorization", "Bearer tok")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", rec.Code)
		}
	})

	t.Run("rejects wrong method and bad JSON", func(t *testing.T) {
		h := NewBatchHandler(ring.New[*model.Packet](4), "tok", discardLogger())
		for _, tc := range []struct {
			method string
			body   string
			want   int
		}{
			{http.MethodGet, "", http.StatusMethodNotAllowed},
			{http.MethodPost, "{", http.StatusBadRequest},
			{http.MethodPost, `{"packets":[]}`, http.StatusBadRequest},
		} {
			req := httptest.NewRequest(tc.method, "/v1/ingest", strings.NewReader(tc.body))
			req.Header.Set("Authorization", "Bearer tok")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("%s %q: status = %d, want %d", tc.method, tc.body, rec.Code, tc.want)
			}
		}
	})
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met within 2s")
}
