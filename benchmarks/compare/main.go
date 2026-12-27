// Command compare reads two k6 --summary-export files and reports whether the
// candidate run's latency metric moved by more than a millisecond budget.
//
//	go run ./benchmarks/compare -baseline a.json -candidate b.json -max-delta-ms 0.5
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
)

type summary struct {
	Metrics map[string]map[string]float64 `json:"metrics"`
}

func load(path string) (summary, error) {
	var s summary
	raw, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, fmt.Errorf("%s: %w", path, err)
	}
	if s.Metrics == nil {
		return s, fmt.Errorf("%s: no metrics object in summary export", path)
	}
	return s, nil
}

// metric tries the requested key, then k6's common aliases for it.
func metric(s summary, name, kind string) (float64, error) {
	values, ok := s.Metrics[kind]
	if !ok {
		return 0, fmt.Errorf("metric %q not found (did the k6 summary include it?)", kind)
	}
	aliases := map[string][]string{
		"p(99)": {"p(99)", "p99"},
		"p(95)": {"p(95)", "p95"},
		"p(90)": {"p(90)", "p90"},
		"p(50)": {"p(50)", "p50", "med"},
		"med":   {"med", "p(50)"},
	}
	candidates := aliases[name]
	if len(candidates) == 0 {
		candidates = []string{name}
	}
	for _, key := range candidates {
		if v, ok := values[key]; ok {
			return v, nil
		}
	}
	available := make([]string, 0, len(values))
	for key := range values {
		available = append(available, key)
	}
	sort.Strings(available)
	return 0, fmt.Errorf("metric %q has no key %q (available: %v)", kind, name, available)
}

func main() {
	baselinePath := flag.String("baseline", "", "k6 summary JSON of the baseline run (agent disabled)")
	candidatePath := flag.String("candidate", "", "k6 summary JSON of the candidate run (agent enabled)")
	kind := flag.String("kind", "http_req_duration", "k6 trend metric to compare")
	stat := flag.String("metric", "p(99)", "statistic within the trend metric, e.g. p(99), med, avg")
	maxDelta := flag.Float64("max-delta-ms", 0.5, "maximum allowed increase in milliseconds")
	flag.Parse()

	if *baselinePath == "" || *candidatePath == "" {
		fmt.Fprintln(os.Stderr, "usage: compare -baseline off.json -candidate on.json [-metric p(99)] [-max-delta-ms 0.5]")
		os.Exit(2)
	}
	base, err := load(*baselinePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "compare:", err)
		os.Exit(2)
	}
	cand, err := load(*candidatePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "compare:", err)
		os.Exit(2)
	}
	before, err := metric(base, *stat, *kind)
	if err != nil {
		fmt.Fprintln(os.Stderr, "baseline:", err)
		os.Exit(2)
	}
	after, err := metric(cand, *stat, *kind)
	if err != nil {
		fmt.Fprintln(os.Stderr, "candidate:", err)
		os.Exit(2)
	}

	delta := after - before
	verdict := "PASS"
	exit := 0
	if delta > *maxDelta {
		verdict = "FAIL"
		exit = 1
	}
	fmt.Printf("%s %s: baseline=%.3f ms candidate=%.3f ms delta=%+.3f ms (budget +%.3f ms) %s\n",
		*kind, *stat, before, after, delta, *maxDelta, verdict)

	for _, extra := range []string{"med", "avg", "p(95)", "p(99)"} {
		if extra == *stat {
			continue
		}
		b, errB := metric(base, extra, *kind)
		c, errC := metric(cand, extra, *kind)
		if errB == nil && errC == nil {
			fmt.Printf("  %-5s baseline=%.3f ms candidate=%.3f ms delta=%+.3f ms\n", extra, b, c, c-b)
		}
	}
	os.Exit(exit)
}
