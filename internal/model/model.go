// Package model holds the wire format shared by the Laravel agent and the
// collector. Version 1 packets are deliberately small so a sampled request
// fits in a single UDP datagram.
package model

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	SchemeVersion    = 1
	MaxPacketBytes   = 1400
	MaxSQLBytes      = 300
	MaxDigestEntries = 20
	MaxSlowEntries   = 10
	MaxClockSkew     = 5 * time.Minute
)

// Digest is one normalized SQL template and its per-request aggregate.
type Digest struct {
	SQL     string  `json:"sql"`
	Count   int     `json:"count"`
	TotalMS float64 `json:"total_ms"`
	MaxMS   float64 `json:"max_ms"`
}

// SlowQuery is a single slow SQL observation. SQL is already normalized.
type SlowQuery struct {
	SQL string  `json:"sql"`
	MS  float64 `json:"ms"`
}

// Packet is one sampled request emitted by the agent.
type Packet struct {
	V            int         `json:"v"`
	Pod          string      `json:"pod"`
	Namespace    string      `json:"ns,omitempty"`
	Node         string      `json:"node,omitempty"`
	TS           int64       `json:"ts"`
	Method       string      `json:"m"`
	Route        string      `json:"route"`
	RouteName    string      `json:"route_name,omitempty"`
	Status       int         `json:"status"`
	DurationMS   float64     `json:"duration_ms"`
	MemoryBytes  int64       `json:"mem_bytes"`
	Weight       float64     `json:"weight"`
	Error        bool        `json:"error,omitempty"`
	SlowRequest  bool        `json:"slow_request,omitempty"`
	QueryCount   int         `json:"query_count"`
	QueryTotalMS float64     `json:"query_total_ms"`
	QueryMaxMS   float64     `json:"query_max_ms"`
	Digests      []Digest    `json:"queries,omitempty"`
	SlowQueries  []SlowQuery `json:"slow_queries,omitempty"`
	Truncated    bool        `json:"truncated,omitempty"`
}

// PodMetric is one cgroup (and optionally FPM status) observation.
type PodMetric struct {
	TS                 time.Time
	Pod                string
	Namespace          string
	Node               string
	CPUMillicores      float64
	MemoryBytes        float64
	FPMActiveProcesses *int
	FPMListenQueue     *int
}

// ValidateAndNormalize checks trust-boundary fields and bounds everything that
// ends up in Postgres or the dashboard. Invalid base fields drop the packet;
// oversized lists are truncated, never trusted.
func ValidateAndNormalize(p *Packet) error {
	if p == nil {
		return errors.New("nil packet")
	}
	if p.V != SchemeVersion {
		return fmt.Errorf("unsupported version %d", p.V)
	}

	p.Pod = cleanText(p.Pod, 128)
	if p.Pod == "" {
		return errors.New("pod is required")
	}
	p.Namespace = cleanText(p.Namespace, 64)
	p.Node = cleanText(p.Node, 128)
	p.Route = cleanText(p.Route, 200)
	if p.Route == "" {
		p.Route = "__unmatched__"
	}
	p.RouteName = cleanText(p.RouteName, 160)

	p.Method = strings.ToUpper(cleanText(p.Method, 16))
	if !validMethod(p.Method) {
		return errors.New("invalid method")
	}
	if p.Status < 100 || p.Status > 599 {
		return errors.New("status out of range")
	}
	if !finite(p.DurationMS) || p.DurationMS < 0 || p.DurationMS > 86_400_000 {
		return errors.New("duration_ms out of range")
	}
	if p.MemoryBytes < 0 {
		p.MemoryBytes = 0
	}
	if p.Weight == 0 {
		p.Weight = 1
	}
	if !finite(p.Weight) || p.Weight < 1 || p.Weight > 1_000_000 {
		return errors.New("weight out of range")
	}
	if p.QueryCount < 0 || p.QueryCount > 1_000_000 {
		return errors.New("query_count out of range")
	}
	if !finite(p.QueryTotalMS) || p.QueryTotalMS < 0 || !finite(p.QueryMaxMS) || p.QueryMaxMS < 0 {
		return errors.New("query timing out of range")
	}
	if p.TS < 0 {
		return errors.New("timestamp out of range")
	}

	digests := make([]Digest, 0, min(len(p.Digests), MaxDigestEntries))
	for _, d := range p.Digests {
		if len(digests) >= MaxDigestEntries {
			break
		}
		d.SQL = cleanText(d.SQL, MaxSQLBytes)
		if d.SQL == "" || d.Count <= 0 || d.Count > 1_000_000 {
			continue
		}
		if !finite(d.TotalMS) || d.TotalMS < 0 {
			d.TotalMS = 0
		}
		if !finite(d.MaxMS) || d.MaxMS < 0 {
			d.MaxMS = 0
		}
		digests = append(digests, d)
	}
	p.Digests = digests

	slow := make([]SlowQuery, 0, min(len(p.SlowQueries), MaxSlowEntries))
	for _, s := range p.SlowQueries {
		if len(slow) >= MaxSlowEntries {
			break
		}
		s.SQL = cleanText(s.SQL, MaxSQLBytes)
		if s.SQL == "" || !finite(s.MS) || s.MS < 0 {
			continue
		}
		slow = append(slow, s)
	}
	p.SlowQueries = slow

	return nil
}

func finite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func validMethod(method string) bool {
	if method == "" || len(method) > 16 {
		return false
	}
	for i := 0; i < len(method); i++ {
		if method[i] < 'A' || method[i] > 'Z' {
			return false
		}
	}
	return true
}

// cleanText removes control characters, makes the string valid UTF-8 and
// truncates on a rune boundary.
func cleanText(s string, maxBytes int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	s = strings.ToValidUTF8(s, "?")
	s = strings.TrimSpace(s)
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut])
}
