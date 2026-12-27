package ingest

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync/atomic"

	"watchtower/internal/httpx"
	"watchtower/internal/model"
	"watchtower/internal/ring"
)

const (
	MaxBatchPackets = 1000
	MaxBatchBody    = 1 << 20
)

// BatchHandler implements POST /v1/ingest. It is optional: when token is empty
// the route behaves as if it did not exist. The Laravel agent does not call
// this endpoint on the request path; it exists for non-FPM producers and for
// controlled testing.
type BatchHandler struct {
	packets  *ring.Ring[*model.Packet]
	token    string
	logger   *slog.Logger
	received atomic.Uint64
	dropped  atomic.Uint64
}

func NewBatchHandler(packets *ring.Ring[*model.Packet], token string, logger *slog.Logger) *BatchHandler {
	return &BatchHandler{packets: packets, token: token, logger: logger}
}

func (h *BatchHandler) Received() uint64 { return h.received.Load() }
func (h *BatchHandler) Dropped() uint64  { return h.dropped.Load() }

func (h *BatchHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.token == "" {
		httpx.WriteError(w, http.StatusNotFound, "batch ingest is disabled")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		httpx.WriteError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !httpx.Authorized(r, h.token) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		httpx.WriteError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, MaxBatchBody)
	defer r.Body.Close()

	var batch struct {
		Packets []json.RawMessage `json:"packets"`
	}
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&batch); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.WriteError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		httpx.WriteError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	// Reject trailing data after the top-level object, matching the strictness
	// of UDP packet parsing. Trailing whitespace decodes to io.EOF and is fine.
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.WriteError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		httpx.WriteError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if len(batch.Packets) == 0 {
		httpx.WriteError(w, http.StatusBadRequest, "packets must contain at least one packet")
		return
	}
	if len(batch.Packets) > MaxBatchPackets {
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "too many packets in one batch")
		return
	}

	accepted := 0
	dropped := 0
	for _, raw := range batch.Packets {
		h.received.Add(1)
		p, err := ParsePacket(raw)
		if err != nil {
			dropped++
			h.dropped.Add(1)
			continue
		}
		h.packets.Push(p)
		accepted++
	}
	httpx.WriteJSON(w, http.StatusAccepted, map[string]int{
		"accepted": accepted,
		"dropped":  dropped,
	})
}
