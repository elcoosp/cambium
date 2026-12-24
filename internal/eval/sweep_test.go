package eval

import (
	"math"
	"testing"
)

func TestSummarizeMeanCIAndLosingDetection(t *testing.T) {
	rows := []Row{
		{Seed: 1, Fanout: 2, Depth: 1, Link: 1000, Cache: 1, Policy: "cambium", TotalNs: 200, LowerBound: 100},
		{Seed: 2, Fanout: 2, Depth: 1, Link: 1000, Cache: 1, Policy: "cambium", TotalNs: 400, LowerBound: 100},
		{Seed: 1, Fanout: 2, Depth: 1, Link: 1000, Cache: 1, Policy: "locality", TotalNs: 100, LowerBound: 100},
		{Seed: 2, Fanout: 2, Depth: 1, Link: 1000, Cache: 1, Policy: "locality", TotalNs: 100, LowerBound: 100},
	}
	out := Summarize(rows)
	if len(out) != 2 {
		t.Fatalf("summary rows = %d, want 2", len(out))
	}
	var camb, loc *Summary
	for i := range out {
		switch out[i].Policy {
		case "cambium":
			camb = &out[i]
		case "locality":
			loc = &out[i]
		}
	}
	if camb == nil || loc == nil {
		t.Fatal("missing policy summaries")
	}
	if camb.MeanNs != 300 || camb.N != 2 {
		t.Fatalf("cambium mean = %v n = %d", camb.MeanNs, camb.N)
	}
	std := math.Sqrt(20000) // sample std of {200,400}
	if math.Abs(camb.CILowNs-(300-1.96*std/math.Sqrt(2))) > 1e-6 {
		t.Fatalf("CI low = %v", camb.CILowNs)
	}
	if loc.MeanLower != 100 {
		t.Fatalf("lower bound mean = %v", loc.MeanLower)
	}
	if camb.LosesTo != "locality" || math.Abs(camb.LosesByPct-200) > 1e-9 {
		t.Fatalf("losing detection: loses_to=%q by=%v", camb.LosesTo, camb.LosesByPct)
	}
	if loc.LosesTo != "" {
		t.Fatalf("baseline should not be marked losing, got %q", loc.LosesTo)
	}
}

func TestRawRoundTrip(t *testing.T) {
	rows := []Row{{Seed: 1, Fanout: 2, Depth: 1, Link: 10, Cache: 20, Policy: "random", TotalNs: 5, TransferNs: 3, LowerBound: 2}}
	path := t.TempDir() + "/raw.ndjson"
	if err := WriteRaw(path, rows); err != nil {
		t.Fatal(err)
	}
	got, err := ReadRaw(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != rows[0] {
		t.Fatalf("round trip mismatch: %+v", got)
	}
}
