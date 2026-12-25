// Package eval runs parameter sweeps over the simulator and summarizes them.
package eval

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"

	"github.com/elcoosp/cambium/internal/sim"
	"github.com/elcoosp/cambium/pkg/cambium/v1/placement"
	"github.com/elcoosp/cambium/pkg/cambium/v1/trace"
)

// Config describes a sweep grid.
type Config struct {
	Seeds      int
	Fanouts    []int
	Depths     []int
	Links      []int64 // bytes per second
	Caches     []int64 // bytes
	Hosts      int
	SlowdownNs int64
}

// DefaultConfig is the standard 30-seed sweep.
func DefaultConfig() Config {
	return Config{
		Seeds:      30,
		Fanouts:    []int{2, 4, 8, 16},
		Depths:     []int{1, 2},
		Links:      []int64{10_000_000, 1_000_000_000},
		Caches:     []int64{1 << 20, 64 << 20},
		Hosts:      4,
		SlowdownNs: 1_000_000,
	}
}

// Row is one raw sweep measurement.
type Row struct {
	Seed       int64  `json:"seed"`
	Fanout     int    `json:"fanout"`
	Depth      int    `json:"depth"`
	Link       int64  `json:"link"`
	Cache      int64  `json:"cache"`
	Policy     string `json:"policy"`
	TotalNs    int64  `json:"total_ns"`
	TransferNs int64  `json:"transfer_ns"`
	LowerBound int64  `json:"lower_bound_ns"`
}

// Summary is the per-config aggregate over seeds.
type Summary struct {
	Fanout     int     `json:"fanout"`
	Depth      int     `json:"depth"`
	Link       int64   `json:"link"`
	Cache      int64   `json:"cache"`
	Policy     string  `json:"policy"`
	N          int     `json:"n"`
	MeanNs     float64 `json:"mean_ns"`
	CILowNs    float64 `json:"ci_low_ns"`
	CIHighNs   float64 `json:"ci_high_ns"`
	MeanLower  float64 `json:"mean_lower_bound_ns"`
	LosesTo    string  `json:"loses_to,omitempty"`
	LosesByPct float64 `json:"loses_by_pct,omitempty"`
}

// Run executes the full sweep and returns raw rows.
func Run(cfg Config) []Row {
	rows := make([]Row, 0, cfg.Seeds*len(cfg.Fanouts)*len(cfg.Depths)*len(cfg.Links)*len(cfg.Caches)*len(sim.PolicyNames()))
	for seed := int64(1); seed <= int64(cfg.Seeds); seed++ {
		for _, fanout := range cfg.Fanouts {
			for _, depth := range cfg.Depths {
				tr := trace.Generate(trace.DefaultConfig(seed, fanout, depth))
				for _, link := range cfg.Links {
					for _, cache := range cfg.Caches {
						sc := sim.NewScenario(tr, cfg.Hosts, link, cache, map[string]int64{placement.StageCompile: cfg.SlowdownNs})
						results, err := sim.RunAll(sc)
						if err != nil {
							panic(err)
						}
						for _, r := range results {
							rows = append(rows, Row{
								Seed:       seed,
								Fanout:     fanout,
								Depth:      depth,
								Link:       link,
								Cache:      cache,
								Policy:     r.Policy,
								TotalNs:    r.TotalNs,
								TransferNs: r.TransferNs,
								LowerBound: r.LowerBoundNs,
							})
						}
					}
				}
			}
		}
	}
	return rows
}

// Summarize aggregates rows by (fanout, depth, link, cache, policy) with a
// normal 95% confidence interval over seeds and detects regions where Cambium
// loses to the best baseline.
func Summarize(rows []Row) []Summary {
	type key struct {
		fanout, depth int
		link, cache   int64
		policy        string
	}
	groups := map[key][]Row{}
	for _, r := range rows {
		k := key{r.Fanout, r.Depth, r.Link, r.Cache, r.Policy}
		groups[k] = append(groups[k], r)
	}
	keys := make([]key, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.fanout != b.fanout {
			return a.fanout < b.fanout
		}
		if a.depth != b.depth {
			return a.depth < b.depth
		}
		if a.link != b.link {
			return a.link < b.link
		}
		if a.cache != b.cache {
			return a.cache < b.cache
		}
		return a.policy < b.policy
	})
	out := make([]Summary, 0, len(keys))
	for _, k := range keys {
		g := groups[k]
		var sum, sumLower float64
		vals := make([]float64, len(g))
		for i, r := range g {
			vals[i] = float64(r.TotalNs)
			sum += vals[i]
			sumLower += float64(r.LowerBound)
		}
		n := float64(len(g))
		mean := sum / n
		ci := 0.0
		if len(g) > 1 {
			var variance float64
			for _, v := range vals {
				variance += (v - mean) * (v - mean)
			}
			std := math.Sqrt(variance / float64(len(g)-1))
			ci = 1.96 * std / math.Sqrt(n)
		}
		out = append(out, Summary{
			Fanout:    k.fanout,
			Depth:     k.depth,
			Link:      k.link,
			Cache:     k.cache,
			Policy:    k.policy,
			N:         len(g),
			MeanNs:    mean,
			CILowNs:   mean - ci,
			CIHighNs:  mean + ci,
			MeanLower: sumLower / n,
		})
	}
	// Losing-region detection: compare Cambium against the best baseline in
	// each config.
	type cfgKey struct {
		fanout, depth int
		link, cache   int64
	}
	bestBaseline := map[cfgKey]float64{}
	bestName := map[cfgKey]string{}
	for _, s := range out {
		if s.Policy == "cambium" {
			continue
		}
		ck := cfgKey{s.Fanout, s.Depth, s.Link, s.Cache}
		if cur, ok := bestBaseline[ck]; !ok || s.MeanNs < cur {
			bestBaseline[ck] = s.MeanNs
			bestName[ck] = s.Policy
		}
	}
	for i := range out {
		s := &out[i]
		if s.Policy != "cambium" {
			continue
		}
		ck := cfgKey{s.Fanout, s.Depth, s.Link, s.Cache}
		if best, ok := bestBaseline[ck]; ok && s.MeanNs > best && best > 0 {
			s.LosesTo = bestName[ck]
			s.LosesByPct = (s.MeanNs - best) / best * 100
		}
	}
	return out
}

// WriteRaw writes rows as NDJSON.
func WriteRaw(path string, rows []Row) error {
	f, err := os.Create(path) //nolint:gosec // output path is chosen by the caller
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	enc := json.NewEncoder(f)
	for _, r := range rows {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	return f.Close()
}

// ReadRaw reads rows from NDJSON.
func ReadRaw(path string) ([]Row, error) {
	f, err := os.Open(path) //nolint:gosec // path is chosen by the caller
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var rows []Row
	dec := json.NewDecoder(f)
	for dec.More() {
		var r Row
		if err := dec.Decode(&r); err != nil {
			return nil, err
		}
		rows = append(rows, r)
	}
	return rows, nil
}

// WriteSummary writes the summary as pretty JSON.
func WriteSummary(path string, s []Summary) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

// ReadSummary reads a summary JSON file.
func ReadSummary(path string) ([]Summary, error) {
	data, err := os.ReadFile(path) //nolint:gosec // path is chosen by the caller
	if err != nil {
		return nil, err
	}
	var s []Summary
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("eval: decode summary: %w", err)
	}
	return s, nil
}
