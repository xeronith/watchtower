// Package fpm optionally scrapes a PHP-FPM pool status endpoint (pm.status_path
// with ?json). It is intended for an internal-only listener; the collector
// never exposes this URL to clients.
package fpm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

type Status struct {
	ActiveProcesses *int
	ListenQueue     *int
}

// Scrape fetches one FPM JSON status document. A nil client gets a one second
// timeout, independent of the dashboard API timeouts.
func Scrape(ctx context.Context, client *http.Client, url string) (*Status, error) {
	if client == nil {
		client = &http.Client{Timeout: time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("build FPM status request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("scrape FPM status: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("FPM status returned HTTP %d", resp.StatusCode)
	}

	var raw struct {
		ActiveProcesses *int `json:"active processes"`
		ListenQueue     *int `json:"listen queue"`
	}
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 1<<20))
	if err := decoder.Decode(&raw); err != nil {
		return nil, fmt.Errorf("decode FPM status JSON: %w", err)
	}
	if raw.ActiveProcesses == nil && raw.ListenQueue == nil {
		return nil, errors.New("FPM status JSON has neither 'active processes' nor 'listen queue'")
	}
	return &Status{ActiveProcesses: raw.ActiveProcesses, ListenQueue: raw.ListenQueue}, nil
}
