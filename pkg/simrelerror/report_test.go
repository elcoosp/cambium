package simrelerror

import (
	"testing"

	googoleak "go.uber.org/goleak"
)

func TestMain(m *testing.M) { googoleak.VerifyTestMain(m) }

func TestReportRecordsDiscrepancies(t *testing.T) {
	r := NewSimToRealErrorReport(42, "run-1")
	if len(r.Discrepancies) != 0 {
		t.Fatalf("new report has %d discrepancies", len(r.Discrepancies))
	}
	r.AddDiscrepancy("timing", "p99 differs by 12%", "low")
	if len(r.Discrepancies) != 1 || r.Discrepancies[0].Category != "timing" {
		t.Fatalf("discrepancy not recorded: %+v", r.Discrepancies)
	}
	if got := r.String(); got != "SimToRealErrorReport(seed=42, run=run-1, discrepancies=1)" {
		t.Fatalf("String() = %q", got)
	}
}
