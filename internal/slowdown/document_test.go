package slowdown

import (
	"bytes"
	"strings"
	"testing"
)

func TestFromFactorsAndFactor(t *testing.T) {
	tab := FromFactors(map[string]float64{
		"compile": 1.234,
		"test":    0.5,
		"git":     2.0,
	})
	if tab["compile"] != 123 {
		t.Fatalf("compile = %d, want 123", tab["compile"])
	}
	if tab["test"] != FactorScale {
		t.Fatalf("clamped test = %d, want %d", tab["test"], FactorScale)
	}
	f, ok := tab.Factor("git")
	if !ok || f != 2.0 {
		t.Fatalf("Factor(git) = %v, %v", f, ok)
	}
	if _, ok := tab.Factor("missing"); ok {
		t.Fatal("Factor(missing) should miss")
	}
	got := tab.SortedStages()
	want := []string{"compile", "git", "test"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("SortedStages = %v, want %v", got, want)
	}
}

func TestDocumentRoundTripAndValidation(t *testing.T) {
	doc := Document{
		Version:   DocumentVersion,
		Commit:    "abc1234",
		GoVersion: "go1.27.5",
		Hardware:  "test machine",
		Cmd:       "go run ./tools/calibrate -mode smoke",
		RawPath:   "bench/raw/slowdown_abc1234.txt",
		Table:     Table{"compile": 140, "test": 210, "git": 105},
	}
	var buf bytes.Buffer
	if err := SaveDocument(&buf, doc); err != nil {
		t.Fatalf("SaveDocument: %v", err)
	}
	got, err := LoadDocument(&buf)
	if err != nil {
		t.Fatalf("LoadDocument: %v", err)
	}
	if got.Table.String() != doc.Table.String() || got.Commit != doc.Commit {
		t.Fatalf("round trip mismatch: %+v", got)
	}
	bad := []string{
		`{"version":2,"commit":"a","go":"g","hardware":"h","stages":{"compile":100,"test":100,"git":100}}`,
		`{"version":1,"commit":"a","go":"g","hardware":"h","stages":{"compile":100,"test":100}}`,
		`{"version":1,"commit":"","go":"g","hardware":"h","stages":{"compile":100,"test":100,"git":100}}`,
		`{"version":1,"commit":"a","go":"g","hardware":"h","stages":{"compile":90,"test":100,"git":100}}`,
		`{"version":1,"commit":"a","go":"g","hardware":"h","extra":1,"stages":{"compile":100,"test":100,"git":100}}`,
	}
	for _, s := range bad {
		if _, err := LoadDocument(strings.NewReader(s)); err == nil {
			t.Fatalf("LoadDocument accepted invalid document: %s", s)
		}
	}
}
