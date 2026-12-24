package model

import (
	"errors"
	"testing"
)

func testLID(b byte) LayerID {
	var id LayerID
	id[31] = b
	return id
}

func TestInvariant1ResourcesFit(t *testing.T) {
	hosts := []Host{{ID: 1, Capacity: Resources{MilliCPU: 1000, MemBytes: 1000}}}
	ok := []RunningSandbox{{Host: 1, Sandbox: Sandbox{ID: 1, Demand: Resources{MilliCPU: 500, MemBytes: 500}}}}
	if err := ValidateInvariant1(hosts, ok); err != nil {
		t.Fatalf("valid state rejected: %v", err)
	}
	over := []RunningSandbox{
		{Host: 1, Sandbox: Sandbox{ID: 1, Demand: Resources{MilliCPU: 500, MemBytes: 500}}},
		{Host: 1, Sandbox: Sandbox{ID: 2, Demand: Resources{MilliCPU: 600, MemBytes: 100}}},
	}
	err := ValidateInvariant1(hosts, over)
	var ie *InvariantError
	if !errors.As(err, &ie) || ie.Invariant != "I1" {
		t.Fatalf("expected I1 violation, got %v", err)
	}
}

func TestInvariant2LayersResidentAndPinned(t *testing.T) {
	sb := Sandbox{ID: 7, Layers: []LayerID{testLID(1)}}
	host := Host{ID: 1, Cached: map[LayerID]struct{}{testLID(1): {}}, Pinned: map[LayerID]struct{}{testLID(1): {}}}
	if err := ValidateInvariant2(host, sb); err != nil {
		t.Fatalf("valid state rejected: %v", err)
	}
	host.Pinned = nil
	if err := ValidateInvariant2(host, sb); err == nil {
		t.Fatal("unpinned layer must fail I2")
	}
	host.Cached = nil
	if err := ValidateInvariant2(host, sb); err == nil {
		t.Fatal("missing layer must fail I2")
	}
}

func TestInvariant3SingleResultCurrentEpoch(t *testing.T) {
	results := map[SandboxID][]AcceptedResult{
		1: {{Sandbox: 1, Epoch: 5}},
	}
	if err := ValidateInvariant3(results, 5); err != nil {
		t.Fatalf("valid state rejected: %v", err)
	}
	if err := ValidateInvariant3(results, 6); err == nil {
		t.Fatal("stale epoch result must fail I3")
	}
	results[1] = append(results[1], AcceptedResult{Sandbox: 1, Epoch: 5})
	if err := ValidateInvariant3(results, 5); err == nil {
		t.Fatal("duplicate accepted result must fail I3")
	}
}

func TestInternTable(t *testing.T) {
	it := newInternTable()
	a, b := testLID(1), testLID(2)
	if got := it.intern(a); got != 0 {
		t.Fatalf("intern(a) = %d, want 0", got)
	}
	if got := it.intern(b); got != 1 {
		t.Fatalf("intern(b) = %d, want 1", got)
	}
	if got := it.intern(a); got != 0 {
		t.Fatalf("intern(a) again = %d, want 0", got)
	}
	if id, ok := it.lookup(1); !ok || id != b {
		t.Fatalf("lookup(1) = %x, %v, want b", id, ok)
	}
	if _, ok := it.lookup(2); ok {
		t.Fatal("lookup out of range should fail")
	}
	if _, ok := it.lookup(-1); ok {
		t.Fatal("lookup negative should fail")
	}
}

func TestInvariantErrorFormatting(t *testing.T) {
	if got := (&InvariantError{Invariant: "I2"}).Error(); got != "I2 violated" {
		t.Fatalf("Error() = %q", got)
	}
	if got := (&InvariantError{Invariant: "I2", Detail: "missing"}).Error(); got != "I2: missing" {
		t.Fatalf("Error() = %q", got)
	}
}
