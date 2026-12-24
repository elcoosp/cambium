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
	it := NewInternTable()
	a, b := testLID(1), testLID(2)
	if got := it.Intern(a); got != 0 {
		t.Fatalf("intern(a) = %d, want 0", got)
	}
	if got := it.Intern(b); got != 1 {
		t.Fatalf("intern(b) = %d, want 1", got)
	}
	if got := it.Intern(a); got != 0 {
		t.Fatalf("intern(a) again = %d, want 0", got)
	}
	if id, ok := it.Lookup(1); !ok || id != b {
		t.Fatalf("lookup(1) = %x, %v, want b", id, ok)
	}
	if _, ok := it.Index(b); !ok {
		t.Fatal("index(b) should succeed")
	}
	if _, ok := it.Lookup(2); ok {
		t.Fatal("lookup out of range should fail")
	}
	if _, ok := it.Lookup(^uint32(0)); ok {
		t.Fatal("lookup max uint32 should fail")
	}
	it.Reset()
	if it.Len() != 0 {
		t.Fatalf("len after reset = %d, want 0", it.Len())
	}
	if got := it.Intern(b); got != 0 {
		t.Fatalf("intern(b) after reset = %d, want 0", got)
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
