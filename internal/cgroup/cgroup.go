// Package cgroup samples the cgroup that contains the collector process. It
// supports cgroup v2 (cpu.stat + memory.current) and cgroup v1 (cpuacct.usage
// + memory.usage_in_bytes). WATCHTOWER_CGROUP_PATH can point at another cgroup
// directory, for example when the collector shares a pod cgroup as a sidecar.
package cgroup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"watchtower/internal/model"
)

var ErrWarmup = errors.New("cgroup sampler warming up: first CPU sample establishes a baseline")

type layout int

const (
	layoutUnknown layout = iota
	layoutV2
	layoutV1
)

type Sampler struct {
	root      string
	pod       string
	namespace string
	node      string
	layout    layout

	havePrev    bool
	prevUsageNS uint64
	prevAt      time.Time
}

func NewSampler(root, pod, namespace, node string) *Sampler {
	if strings.TrimSpace(root) == "" {
		root = "/sys/fs/cgroup"
	}
	if strings.TrimSpace(pod) == "" {
		pod = "collector"
	}
	return &Sampler{root: root, pod: pod, namespace: namespace, node: node}
}

// Sample returns CPU millicores averaged since the previous call and current
// memory usage. The first call returns ErrWarmup because a counter delta is
// required to compute CPU usage.
func (s *Sampler) Sample(now time.Time) (model.PodMetric, error) {
	layout, err := s.detect()
	if err != nil {
		return model.PodMetric{}, err
	}
	usageNS, err := s.cpuUsageNS(layout)
	if err != nil {
		return model.PodMetric{}, err
	}
	memoryBytes, err := s.memoryBytes(layout)
	if err != nil {
		return model.PodMetric{}, err
	}

	now = now.UTC()
	metric := model.PodMetric{
		TS:          now,
		Pod:         s.pod,
		Namespace:   s.namespace,
		Node:        s.node,
		MemoryBytes: float64(memoryBytes),
	}
	if !s.havePrev {
		s.havePrev = true
		s.prevUsageNS = usageNS
		s.prevAt = now
		return model.PodMetric{}, ErrWarmup
	}

	elapsed := now.Sub(s.prevAt).Seconds()
	deltaNS := uint64(0)
	if usageNS >= s.prevUsageNS {
		deltaNS = usageNS - s.prevUsageNS
	}
	s.prevUsageNS = usageNS
	s.prevAt = now
	if elapsed <= 0 {
		return model.PodMetric{}, fmt.Errorf("cgroup sample interval must be positive, got %gs", elapsed)
	}

	// cores = (delta nanoseconds / 1e9) / elapsed seconds
	// millicores = cores * 1000 = deltaNS / elapsed / 1e6
	metric.CPUMillicores = float64(deltaNS) / elapsed / 1e6
	return metric, nil
}

func (s *Sampler) detect() (layout, error) {
	if s.layout != layoutUnknown {
		return s.layout, nil
	}
	if fileExists(filepath.Join(s.root, "cpu.stat")) && fileExists(filepath.Join(s.root, "memory.current")) {
		s.layout = layoutV2
		return s.layout, nil
	}
	for _, cpu := range v1CPUPaths {
		for _, mem := range v1MemoryPaths {
			if fileExists(filepath.Join(s.root, cpu)) && fileExists(filepath.Join(s.root, mem)) {
				s.layout = layoutV1
				return s.layout, nil
			}
		}
	}
	return layoutUnknown, fmt.Errorf("no supported cgroup layout under %q (need cgroup v2 cpu.stat + memory.current or cgroup v1 cpuacct/memory files)", s.root)
}

var (
	v1CPUPaths    = []string{"cpuacct/cpuacct.usage", "cpu,cpuacct/cpuacct.usage"}
	v1MemoryPaths = []string{"memory/memory.usage_in_bytes"}
)

func (s *Sampler) cpuUsageNS(layout layout) (uint64, error) {
	if layout == layoutV2 {
		data, err := os.ReadFile(filepath.Join(s.root, "cpu.stat"))
		if err != nil {
			return 0, fmt.Errorf("read cgroup v2 cpu.stat: %w", err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) != 2 || fields[0] != "usage_usec" {
				continue
			}
			usec, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				return 0, fmt.Errorf("parse cgroup v2 usage_usec: %w", err)
			}
			if usec > (^uint64(0))/1000 {
				return 0, errors.New("cgroup v2 usage_usec overflows nanoseconds")
			}
			return usec * 1000, nil
		}
		return 0, errors.New("cgroup v2 cpu.stat has no usage_usec line")
	}

	for _, candidate := range v1CPUPaths {
		data, err := os.ReadFile(filepath.Join(s.root, candidate))
		if err != nil {
			continue
		}
		usage, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("parse cgroup v1 %s: %w", candidate, err)
		}
		return usage, nil
	}
	return 0, errors.New("cgroup v1 cpuacct.usage is unreadable")
}

func (s *Sampler) memoryBytes(layout layout) (uint64, error) {
	if layout == layoutV2 {
		data, err := os.ReadFile(filepath.Join(s.root, "memory.current"))
		if err != nil {
			return 0, fmt.Errorf("read cgroup v2 memory.current: %w", err)
		}
		value, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("parse cgroup v2 memory.current: %w", err)
		}
		return value, nil
	}
	for _, candidate := range v1MemoryPaths {
		data, err := os.ReadFile(filepath.Join(s.root, candidate))
		if err != nil {
			continue
		}
		value, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("parse cgroup v1 %s: %w", candidate, err)
		}
		return value, nil
	}
	return 0, errors.New("cgroup v1 memory.usage_in_bytes is unreadable")
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
