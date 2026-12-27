package cgroup

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSamplerCgroupV2CPUAndMemory(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "cpu.stat"), "usage_usec 1000000\nnr_periods 10\n")
	writeFile(t, filepath.Join(root, "memory.current"), "104857600\n")

	s := NewSampler(root, "app-1", "demo", "node-a")
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)

	if _, err := s.Sample(t0); !errors.Is(err, ErrWarmup) {
		t.Fatalf("first sample error = %v, want ErrWarmup", err)
	}

	// +3,000,000 usec CPU over 10 seconds = 0.3 cores = 300 millicores.
	writeFile(t, filepath.Join(root, "cpu.stat"), "usage_usec 4000000\nnr_periods 20\n")
	writeFile(t, filepath.Join(root, "memory.current"), "209715200\n")
	m, err := s.Sample(t0.Add(10 * time.Second))
	if err != nil {
		t.Fatalf("second sample: %v", err)
	}
	if m.CPUMillicores != 300 {
		t.Fatalf("cpu = %v millicores, want 300", m.CPUMillicores)
	}
	if m.MemoryBytes != 209715200 {
		t.Fatalf("memory = %v, want 209715200", m.MemoryBytes)
	}
	if m.Pod != "app-1" || m.Namespace != "demo" || m.Node != "node-a" {
		t.Fatalf("tags not preserved: %+v", m)
	}
	if !m.TS.Equal(t0.Add(10 * time.Second)) {
		t.Fatalf("ts = %s", m.TS)
	}

	// +2,000,000 usec over 4 seconds = 500 millicores.
	writeFile(t, filepath.Join(root, "cpu.stat"), "usage_usec 6000000\n")
	m, err = s.Sample(t0.Add(14 * time.Second))
	if err != nil {
		t.Fatalf("third sample: %v", err)
	}
	if m.CPUMillicores != 500 {
		t.Fatalf("cpu = %v millicores, want 500", m.CPUMillicores)
	}
	if m.MemoryBytes != 209715200 {
		t.Fatalf("memory should come from the latest sample, got %v", m.MemoryBytes)
	}
}

func TestSamplerCgroupV1CPUAndMemory(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "cpuacct", "cpuacct.usage"), "1000000000\n")
	writeFile(t, filepath.Join(root, "memory", "memory.usage_in_bytes"), "52428800\n")

	s := NewSampler(root, "", "", "")
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	if _, err := s.Sample(t0); !errors.Is(err, ErrWarmup) {
		t.Fatalf("first sample error = %v, want ErrWarmup", err)
	}

	// +2 seconds of CPU over 5 wall seconds = 400 millicores.
	writeFile(t, filepath.Join(root, "cpuacct", "cpuacct.usage"), "3000000000\n")
	m, err := s.Sample(t0.Add(5 * time.Second))
	if err != nil {
		t.Fatalf("second sample: %v", err)
	}
	if m.CPUMillicores != 400 {
		t.Fatalf("cpu = %v millicores, want 400", m.CPUMillicores)
	}
	if m.MemoryBytes != 52428800 {
		t.Fatalf("memory = %v, want 52428800", m.MemoryBytes)
	}
	if m.Pod != "collector" {
		t.Fatalf("empty pod should default to collector, got %q", m.Pod)
	}
}

func TestSamplerCounterResetDoesNotUnderflow(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "cpu.stat"), "usage_usec 5000000\n")
	writeFile(t, filepath.Join(root, "memory.current"), "1000\n")
	s := NewSampler(root, "p", "", "")
	t0 := time.Now()
	if _, err := s.Sample(t0); !errors.Is(err, ErrWarmup) {
		t.Fatalf("warmup error = %v", err)
	}
	writeFile(t, filepath.Join(root, "cpu.stat"), "usage_usec 100\n")
	m, err := s.Sample(t0.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if m.CPUMillicores != 0 {
		t.Fatalf("counter reset cpu = %v, want 0", m.CPUMillicores)
	}
}

func TestSamplerMissingOrMalformedCgroup(t *testing.T) {
	root := t.TempDir()
	s := NewSampler(root, "p", "", "")
	if _, err := s.Sample(time.Now()); err == nil || errors.Is(err, ErrWarmup) {
		t.Fatalf("missing files error = %v, want non-warmup error", err)
	}

	writeFile(t, filepath.Join(root, "cpu.stat"), "usage_usec not-a-number\n")
	writeFile(t, filepath.Join(root, "memory.current"), "123\n")
	s = NewSampler(root, "p", "", "")
	if _, err := s.Sample(time.Now()); err == nil || errors.Is(err, ErrWarmup) {
		t.Fatalf("malformed cpu.stat error = %v, want non-warmup error", err)
	}

	writeFile(t, filepath.Join(root, "cpu.stat"), "nr_periods 5\n")
	s = NewSampler(root, "p", "", "")
	if _, err := s.Sample(time.Now()); err == nil || errors.Is(err, ErrWarmup) {
		t.Fatalf("missing usage_usec error = %v, want non-warmup error", err)
	}
}
