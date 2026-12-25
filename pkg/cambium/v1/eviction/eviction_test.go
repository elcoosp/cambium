package eviction

import (
	"math"
	"testing"

	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
	"pgregory.net/rapid"
)

func lid(b byte) model.LayerID {
	var id model.LayerID
	id[31] = b
	return id
}

func TestLRUByteCapacityEvictsLRU(t *testing.T) {
	c := NewLRUCache(200)
	if !c.Add(lid(1), 100) || !c.Add(lid(2), 100) {
		t.Fatal("failed to fill cache")
	}
	if c.Used() != 200 {
		t.Fatalf("Used = %d, want 200", c.Used())
	}
	if !c.Add(lid(3), 100) {
		t.Fatal("third add should evict LRU")
	}
	if c.Contains(lid(1)) {
		t.Error("LRU layer 1 should have been evicted")
	}
	if !c.Contains(lid(2)) || !c.Contains(lid(3)) {
		t.Error("recent layers must stay resident")
	}
	if c.Used() != 200 {
		t.Fatalf("Used = %d, want 200", c.Used())
	}
}

func TestLRUAddTooLargeFailsUnchanged(t *testing.T) {
	c := NewLRUCache(100)
	c.Add(lid(1), 100)
	if c.Add(lid(2), 101) {
		t.Fatal("layer larger than capacity must not fit")
	}
	if !c.Contains(lid(1)) || c.Used() != 100 {
		t.Fatal("failed add must leave cache unchanged")
	}
}

func TestLRUPinningPreventsEviction(t *testing.T) {
	c := NewLRUCache(200)
	c.Add(lid(1), 100)
	c.Pin(lid(1))
	c.Add(lid(2), 100)
	c.Pin(lid(2))
	if c.Add(lid(3), 100) {
		t.Fatal("add must fail when only pinned layers could be evicted")
	}
	if !c.Contains(lid(1)) || !c.Contains(lid(2)) {
		t.Fatal("both pinned layers must remain")
	}
	if c.Remove(lid(1)) {
		t.Fatal("pinned layer must not be removable")
	}
	if !c.Unpin(lid(1)) {
		t.Fatal("unpin failed")
	}
	if !c.Add(lid(3), 100) {
		t.Fatal("after unpin the add should evict layer 1")
	}
	if c.Contains(lid(1)) {
		t.Error("unpinned layer 1 should now be evicted")
	}
	if !c.Contains(lid(2)) || !c.Contains(lid(3)) {
		t.Error("pinned layer 2 and new layer 3 must remain")
	}
}

func TestAncestorCacheExactContainsAndPinning(t *testing.T) {
	c := NewAncestorLRUCache(200)
	base := LayerEntry{ID: lid(1), Bytes: 100}
	child := LayerEntry{ID: lid(2), Bytes: 100}
	if !c.Add(child, []LayerEntry{base}) {
		t.Fatal("add with ancestor failed")
	}
	if !c.Contains(lid(2)) || !c.Contains(lid(1)) {
		t.Fatal("child and ancestor must be resident")
	}
	if c.Contains(lid(3)) {
		t.Fatal("ancestor must not fabricate hits for unrelated layers")
	}
	// Add a second descendant of the same base: the LRU evicts the first
	// descendant but the pinned ancestor stays.
	child2 := LayerEntry{ID: lid(3), Bytes: 100}
	if !c.Add(child2, []LayerEntry{base}) {
		t.Fatal("second descendant should fit")
	}
	if c.Contains(lid(2)) {
		t.Fatal("unpinned first descendant should have been evicted")
	}
	if !c.Contains(lid(1)) || !c.Contains(lid(3)) {
		t.Fatal("ancestor and second descendant must remain")
	}
	if c.descendants[lid(1)] != 1 {
		t.Fatalf("ancestor refcount = %d, want 1", c.descendants[lid(1)])
	}
	// Removing the last descendant releases the ancestor pin and prunes the map.
	if !c.Remove(lid(3)) {
		t.Fatal("removing the descendant should succeed")
	}
	if _, ok := c.ancestorsOf[lid(3)]; ok {
		t.Fatal("ancestry map not pruned on remove")
	}
	if c.base.Pinned(lid(1)) {
		t.Fatal("ancestor still pinned after last descendant removal")
	}
	if !c.base.Remove(lid(1)) {
		t.Fatal("unpinned ancestor should be removable")
	}
}

func TestAncestorContainsDoesNotCountAncestor(t *testing.T) {
	c := NewAncestorLRUCache(1000)
	c.Add(LayerEntry{ID: lid(1), Bytes: 100}, nil)
	if c.Contains(lid(2)) {
		t.Fatal("layer 2 is not resident")
	}
}

func TestEvictValueOverflowSafe(t *testing.T) {
	v := EvictValue(math.MaxInt64, math.MaxInt64, 1)
	if math.IsInf(v, 0) || math.IsNaN(v) {
		t.Fatalf("EvictValue overflowed: %v", v)
	}
	if got := EvictValue(1, 1, 0); !math.IsInf(got, 1) {
		t.Fatalf("zero-byte layer should have +Inf value, got %v", got)
	}
	if a, b := EvictValue(1, 100, 100), EvictValue(2, 100, 100); !(a < b) {
		t.Fatalf("value should rise with live descendants: %v vs %v", a, b)
	}
}

func TestComputeEvictionOrderDeterministicTies(t *testing.T) {
	layers := []LayerValue{
		{LID: lid(3), LiveDesc: 1, RefetchTim: 10, Bytes: 10},
		{LID: lid(1), LiveDesc: 1, RefetchTim: 10, Bytes: 10},
		{LID: lid(2), LiveDesc: 0, RefetchTim: 10, Bytes: 10},
		{LID: lid(4), LiveDesc: 5, RefetchTim: 10, Bytes: 10},
	}
	got := ComputeEvictionOrder(layers)
	want := []int{2, 1, 0, 3}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
}

func TestLRUPropertyPinnedNeverEvicted(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		capBytes := rapid.Int64Range(1, 1000).Draw(t, "cap")
		c := NewLRUCache(capBytes)
		pinned := map[model.LayerID]bool{}
		ops := rapid.IntRange(1, 200).Draw(t, "ops")
		for i := 0; i < ops; i++ {
			key := lid(byte(rapid.IntRange(0, 15).Draw(t, "key")))
			switch rapid.IntRange(0, 4).Draw(t, "op") {
			case 0, 1:
				size := rapid.Int64Range(0, 400).Draw(t, "size")
				_ = c.Add(key, size)

			case 2:
				if c.Contains(key) {
					if c.Pin(key) {
						pinned[key] = true
					}
				}
			case 3:
				if c.Unpin(key) {
					pinned[key] = false
				}
			case 4:
				_ = c.Remove(key)
			}
			for k := range pinned {
				if pinned[k] && !c.Contains(k) {
					t.Fatalf("pinned layer %x missing after op %d", k, i)
				}
			}
			if c.Used() > capBytes {
				t.Fatalf("used %d exceeds capacity %d", c.Used(), capBytes)
			}
			// Contains agrees with Keys.
			seen := map[model.LayerID]bool{}
			for _, k := range c.Keys() {
				seen[k] = true
			}
			for b := 0; b < 16; b++ {
				k := lid(byte(b))
				if c.Contains(k) != seen[k] {
					t.Fatalf("Contains(%x) != presence in Keys", k)
				}
			}
		}
	})
}
