package model

import (
	"math"
	"strings"
	"testing"
	"time"
)

func validPacket() Packet {
	return Packet{
		V:            SchemeVersion,
		Pod:          "app-1",
		Namespace:    "demo",
		Node:         "node-a",
		TS:           time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC).UnixMilli(),
		Method:       "get",
		Route:        "api/users/{id}",
		Status:       200,
		DurationMS:   12.5,
		MemoryBytes:  1024,
		Weight:       20,
		QueryCount:   1,
		QueryTotalMS: 2,
		QueryMaxMS:   2,
		Digests: []Digest{{
			SQL: "select * from users where id = ?", Count: 1, TotalMS: 2, MaxMS: 2,
		}},
	}
}

func TestValidateAndNormalizeAcceptsAndBounds(t *testing.T) {
	p := validPacket()
	p.Method = " get "
	p.Pod = "  app-1\x00 "
	p.Weight = 0 // missing weight means one observation
	p.Digests = append(p.Digests,
		Digest{SQL: "", Count: 1},
		Digest{SQL: "select 1", Count: -1},
		Digest{SQL: strings.Repeat("x", 400), Count: 1, TotalMS: math.NaN(), MaxMS: -3},
	)
	p.SlowQueries = []SlowQuery{
		{SQL: " select * from t where a = ? ", MS: 120},
		{SQL: "", MS: 120},
		{SQL: "select bad", MS: -1},
	}

	if err := ValidateAndNormalize(&p); err != nil {
		t.Fatalf("valid packet rejected: %v", err)
	}
	if p.Method != "GET" {
		t.Fatalf("method = %q, want GET", p.Method)
	}
	if p.Pod != "app-1" {
		t.Fatalf("pod = %q, want control characters stripped", p.Pod)
	}
	if p.Weight != 1 {
		t.Fatalf("weight = %v, want 1", p.Weight)
	}
	if len(p.Digests) != 2 {
		t.Fatalf("digests kept = %d, want 2", len(p.Digests))
	}
	if len(p.Digests[1].SQL) != MaxSQLBytes {
		t.Fatalf("long SQL len = %d, want %d", len(p.Digests[1].SQL), MaxSQLBytes)
	}
	if p.Digests[1].TotalMS != 0 || p.Digests[1].MaxMS != 0 {
		t.Fatalf("invalid entry timings were not clamped: %+v", p.Digests[1])
	}
	if len(p.SlowQueries) != 1 || p.SlowQueries[0].SQL != "select * from t where a = ?" {
		t.Fatalf("slow queries not normalized: %+v", p.SlowQueries)
	}
}

func TestValidateAndNormalizeRejectsBadBaseFields(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Packet)
	}{
		{"nil handled separately", nil},
		{"version", func(p *Packet) { p.V = 2 }},
		{"empty pod", func(p *Packet) { p.Pod = " \x00 " }},
		{"method", func(p *Packet) { p.Method = "GET /" }},
		{"empty method", func(p *Packet) { p.Method = "" }},
		{"status", func(p *Packet) { p.Status = 99 }},
		{"negative duration", func(p *Packet) { p.DurationMS = -1 }},
		{"nan duration", func(p *Packet) { p.DurationMS = math.NaN() }},
		{"infinite duration", func(p *Packet) { p.DurationMS = math.Inf(1) }},
		{"weight", func(p *Packet) { p.Weight = 2_000_000 }},
		{"nan weight", func(p *Packet) { p.Weight = math.NaN() }},
		{"query count", func(p *Packet) { p.QueryCount = -1 }},
		{"query total", func(p *Packet) { p.QueryTotalMS = math.Inf(1) }},
		{"timestamp", func(p *Packet) { p.TS = -1 }},
	}
	if err := ValidateAndNormalize(nil); err == nil {
		t.Fatal("nil packet accepted")
	}
	for _, tc := range cases {
		if tc.edit == nil {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			p := validPacket()
			tc.edit(&p)
			if err := ValidateAndNormalize(&p); err == nil {
				t.Fatalf("expected rejection for %s", tc.name)
			}
		})
	}
}

func TestValidateAndNormalizeCapsLists(t *testing.T) {
	p := validPacket()
	p.Digests = make([]Digest, 50)
	for i := range p.Digests {
		p.Digests[i] = Digest{SQL: "select 1", Count: 1}
	}
	p.SlowQueries = make([]SlowQuery, 50)
	for i := range p.SlowQueries {
		p.SlowQueries[i] = SlowQuery{SQL: "select 1", MS: 100}
	}
	if err := ValidateAndNormalize(&p); err != nil {
		t.Fatal(err)
	}
	if len(p.Digests) != MaxDigestEntries {
		t.Fatalf("digests = %d, want %d", len(p.Digests), MaxDigestEntries)
	}
	if len(p.SlowQueries) != MaxSlowEntries {
		t.Fatalf("slow queries = %d, want %d", len(p.SlowQueries), MaxSlowEntries)
	}
}
