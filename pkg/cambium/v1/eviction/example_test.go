package eviction_test

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/elcoosp/cambium/pkg/cambium/v1/eviction"
	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
)

func exID(b byte) model.LayerID {
	var id model.LayerID
	id[31] = b
	return id
}

func exIDs(keys []model.LayerID) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(strconv.Itoa(int(k[31])))
	}
	b.WriteByte(']')
	return b.String()
}

func ExampleNewLRUCache() {
	c := eviction.NewLRUCache(200)
	fmt.Println(c.Capacity(), c.Len(), c.Used())

	// Incorrect: a negative capacity is clamped to zero, so no layer fits.
	c = eviction.NewLRUCache(-5)
	fmt.Println(c.Capacity(), c.Add(exID(1), 1))
	// Output:
	// 200 0 0
	// 0 false
}

func ExampleLRUCache() {
	c := eviction.NewLRUCache(200)
	fmt.Println(c.Add(exID(1), 100), c.Add(exID(2), 100))
	fmt.Println(exIDs(c.Keys()))
	c.Pin(exID(1))
	fmt.Println(c.Add(exID(3), 100))
	fmt.Println(exIDs(c.Keys()), c.Used())

	// Incorrect: a pinned layer cannot be removed until it is unpinned.
	fmt.Println(c.Remove(exID(1)))
	c.Unpin(exID(1))
	fmt.Println(c.Remove(exID(1)))
	// Output:
	// true true
	// [1 2]
	// true
	// [1 3] 200
	// false
	// true
}

func ExampleLRUCache_Add() {
	c := eviction.NewLRUCache(100)
	fmt.Println(c.Add(exID(1), 100))
	fmt.Println(c.Contains(exID(1)))

	// Incorrect: a layer larger than the whole capacity is rejected unchanged.
	fmt.Println(c.Add(exID(2), 101), c.Used())

	// Correct: re-adding a resident layer refreshes it without double-counting.
	fmt.Println(c.Add(exID(1), 50), c.Used())
	// Output:
	// true
	// true
	// false 100
	// true 100
}

func ExampleLRUCache_Capacity() {
	c := eviction.NewLRUCache(512)
	fmt.Println(c.Capacity())

	// Correct: capacity never changes after construction.
	c.Add(exID(1), 100)
	fmt.Println(c.Capacity())
	// Output:
	// 512
	// 512
}

func ExampleLRUCache_Contains() {
	c := eviction.NewLRUCache(200)
	c.Add(exID(1), 100)
	fmt.Println(c.Contains(exID(1)))

	// Incorrect: Contains reports residency, not whether a layer was ever seen.
	fmt.Println(c.Contains(exID(2)))
	// Output:
	// true
	// false
}

func ExampleLRUCache_Keys() {
	c := eviction.NewLRUCache(200)
	c.Add(exID(1), 100)
	c.Add(exID(2), 100)
	c.Add(exID(1), 100)
	fmt.Println(exIDs(c.Keys()))

	// Correct: the order is least to most recently used, not insertion order
	// after a hit.
	fmt.Println(c.Keys()[1] == exID(1))
	// Output:
	// [2 1]
	// true
}

func ExampleLRUCache_Len() {
	c := eviction.NewLRUCache(200)
	c.Add(exID(1), 50)
	c.Add(exID(1), 60)
	fmt.Println(c.Len())

	// Incorrect: Len counts distinct resident layers, not bytes or adds.
	fmt.Println(c.Used())
	// Output:
	// 1
	// 50
}

func ExampleLRUCache_Pin() {
	c := eviction.NewLRUCache(200)
	c.Add(exID(1), 100)
	fmt.Println(c.Pin(exID(1)), c.Pinned(exID(1)))

	// Incorrect: pinning a layer that is not resident fails.
	fmt.Println(c.Pin(exID(2)))
	// Output:
	// true true
	// false
}

func ExampleLRUCache_Pinned() {
	c := eviction.NewLRUCache(200)
	c.Add(exID(1), 100)
	fmt.Println(c.Pinned(exID(1)))
	c.Pin(exID(1))
	fmt.Println(c.Pinned(exID(1)))

	// Correct: pins are counted; one Unpin is not enough after two Pins.
	c.Pin(exID(1))
	c.Unpin(exID(1))
	fmt.Println(c.Pinned(exID(1)))
	// Output:
	// false
	// true
	// true
}

func ExampleLRUCache_Remove() {
	c := eviction.NewLRUCache(200)
	fmt.Println(c.Remove(exID(1)))
	c.Add(exID(1), 100)
	c.Pin(exID(1))

	// Incorrect: pinned layers cannot be removed.
	fmt.Println(c.Remove(exID(1)))
	c.Unpin(exID(1))
	fmt.Println(c.Remove(exID(1)))
	// Output:
	// false
	// false
	// true
}

func ExampleLRUCache_Unpin() {
	c := eviction.NewLRUCache(200)
	c.Add(exID(1), 100)
	fmt.Println(c.Unpin(exID(1)))
	c.Pin(exID(1))
	fmt.Println(c.Unpin(exID(1)), c.Pinned(exID(1)))

	// Incorrect: unpinning an unpinned layer reports false, not a panic.
	fmt.Println(c.Unpin(exID(1)))
	// Output:
	// false
	// true false
	// false
}

func ExampleLRUCache_Used() {
	c := eviction.NewLRUCache(200)
	c.Add(exID(1), 100)
	c.Add(exID(2), 100)
	fmt.Println(c.Used())

	// Correct: eviction keeps Used within Capacity.
	c.Add(exID(3), 100)
	fmt.Println(c.Used(), c.Used() <= c.Capacity())
	// Output:
	// 200
	// 200 true
}

func ExampleNewAncestorLRUCache() {
	c := eviction.NewAncestorLRUCache(200)
	fmt.Println(c.Len(), c.Used())

	// Incorrect: a zero-capacity ancestor cache cannot hold any non-empty layer.
	c = eviction.NewAncestorLRUCache(0)
	fmt.Println(c.Add(eviction.LayerEntry{ID: exID(1), Bytes: 1}, nil))
	// Output:
	// 0 0
	// false
}

func ExampleAncestorLRUCache() {
	base := eviction.LayerEntry{ID: exID(1), Bytes: 100}
	child := eviction.LayerEntry{ID: exID(2), Bytes: 100}
	c := eviction.NewAncestorLRUCache(200)
	fmt.Println(c.Add(child, []eviction.LayerEntry{base}))
	fmt.Println(c.Contains(exID(2)), c.Contains(exID(1)))

	// Correct: adding another child evicts the unpinned first child while the
	// pinned ancestor stays resident.
	fmt.Println(c.Add(eviction.LayerEntry{ID: exID(3), Bytes: 100}, []eviction.LayerEntry{base}))
	fmt.Println(c.Contains(exID(2)), c.Contains(exID(3)), c.Contains(exID(1)))

	// Incorrect: removing an ancestor that a live descendant still needs fails.
	fmt.Println(c.Remove(exID(1)))
	// Output:
	// true
	// true true
	// true
	// false true true
	// false
}

func ExampleAncestorLRUCache_Add() {
	base := eviction.LayerEntry{ID: exID(1), Bytes: 50}
	c := eviction.NewAncestorLRUCache(200)
	fmt.Println(c.Add(eviction.LayerEntry{ID: exID(2), Bytes: 50}, []eviction.LayerEntry{base}))
	fmt.Println(c.Len(), c.Used())

	// Incorrect: when no unpinned layer can be evicted, Add leaves the cache
	// unchanged.
	c.Pin(exID(2))
	fmt.Println(c.Add(eviction.LayerEntry{ID: exID(3), Bytes: 200}, nil))
	// Output:
	// true
	// 2 100
	// false
}

func ExampleAncestorLRUCache_Contains() {
	base := eviction.LayerEntry{ID: exID(1), Bytes: 50}
	c := eviction.NewAncestorLRUCache(200)
	c.Add(eviction.LayerEntry{ID: exID(2), Bytes: 50}, []eviction.LayerEntry{base})
	fmt.Println(c.Contains(exID(1)), c.Contains(exID(2)))

	// Incorrect: an unrelated layer is never reported as a hit, even when the
	// cache holds an ancestor of something else.
	fmt.Println(c.Contains(exID(3)))
	// Output:
	// true true
	// false
}

func ExampleAncestorLRUCache_Pin() {
	c := eviction.NewAncestorLRUCache(200)
	c.Add(eviction.LayerEntry{ID: exID(1), Bytes: 50}, nil)
	fmt.Println(c.Pin(exID(1)))

	// Incorrect: pinning a non-resident layer fails.
	fmt.Println(c.Pin(exID(2)))
	// Output:
	// true
	// false
}

func ExampleAncestorLRUCache_Unpin() {
	c := eviction.NewAncestorLRUCache(200)
	c.Add(eviction.LayerEntry{ID: exID(1), Bytes: 50}, nil)
	c.Pin(exID(1))
	fmt.Println(c.Unpin(exID(1)))

	// Incorrect: ancestor pins cannot be released through Unpin; only the last
	// descendant removal releases them.
	fmt.Println(c.Unpin(exID(1)))
	// Output:
	// true
	// false
}

func ExampleAncestorLRUCache_Remove() {
	base := eviction.LayerEntry{ID: exID(1), Bytes: 50}
	c := eviction.NewAncestorLRUCache(200)
	c.Add(eviction.LayerEntry{ID: exID(2), Bytes: 50}, []eviction.LayerEntry{base})
	fmt.Println(c.Remove(exID(2)))
	fmt.Println(c.Remove(exID(1)))

	// Incorrect: removing an unknown layer reports false.
	fmt.Println(c.Remove(exID(9)))
	// Output:
	// true
	// true
	// false
}

func ExampleAncestorLRUCache_Used() {
	c := eviction.NewAncestorLRUCache(200)
	c.Add(eviction.LayerEntry{ID: exID(2), Bytes: 50}, []eviction.LayerEntry{{ID: exID(1), Bytes: 25}})
	fmt.Println(c.Used())

	// Correct: Used counts ancestors and descendants together.
	fmt.Println(c.Len())
	// Output:
	// 75
	// 2
}

func ExampleAncestorLRUCache_Len() {
	c := eviction.NewAncestorLRUCache(200)
	c.Add(eviction.LayerEntry{ID: exID(2), Bytes: 50}, []eviction.LayerEntry{{ID: exID(1), Bytes: 25}})
	fmt.Println(c.Len())

	// Incorrect: Len counts layers, not pin counts.
	fmt.Println(c.Contains(exID(1)), c.Contains(exID(2)))
	// Output:
	// 2
	// true true
}

func ExampleAncestorLRUCache_Keys() {
	c := eviction.NewAncestorLRUCache(200)
	c.Add(eviction.LayerEntry{ID: exID(2), Bytes: 50}, []eviction.LayerEntry{{ID: exID(1), Bytes: 25}})
	fmt.Println(exIDs(c.Keys()))

	// Correct: Keys is ordered least to most recently used.
	fmt.Println(c.Keys()[len(c.Keys())-1] == exID(1))
	// Output:
	// [2 1]
	// true
}

func ExampleLayerEntry() {
	e := eviction.LayerEntry{ID: exID(1), Bytes: 4096}
	fmt.Println(e.Bytes > 0)

	// Incorrect: a larger ancestor entry can make Add fail even when the
	// descendant alone fits; sizes must reflect real layer bytes.
	e.Bytes = 1 << 40
	fmt.Println(e.Bytes > 1<<30)
	// Output:
	// true
	// true
}

func ExampleLayerValue() {
	v := eviction.LayerValue{LID: exID(1), LiveDesc: 2, RefetchTim: 100, Bytes: 50}
	fmt.Println(eviction.EvictValue(v.LiveDesc, v.RefetchTim, v.Bytes))

	// Incorrect: omitting Bytes gives a zero-byte layer, which is never evicted.
	bad := eviction.LayerValue{LID: exID(2), LiveDesc: 2, RefetchTim: 100}
	fmt.Println(math.IsInf(eviction.EvictValue(bad.LiveDesc, bad.RefetchTim, bad.Bytes), 1))
	// Output:
	// 4
	// true
}

func ExampleEvictValue() {
	fmt.Println(eviction.EvictValue(2, 100, 50))
	fmt.Println(eviction.EvictValue(1, 100, 50))

	// Correct: zero-byte layers get +Inf so they are kept, not evicted first.
	fmt.Println(math.IsInf(eviction.EvictValue(0, 0, 0), 1))

	// Incorrect: negative inputs are clamped to zero, yielding 0 not NaN.
	fmt.Println(eviction.EvictValue(-5, -5, 10))
	// Output:
	// 4
	// 2
	// true
	// 0
}

func ExampleComputeEvictionOrder() {
	layers := []eviction.LayerValue{
		{LID: exID(3), LiveDesc: 1, RefetchTim: 10, Bytes: 10},
		{LID: exID(1), LiveDesc: 1, RefetchTim: 10, Bytes: 10},
		{LID: exID(2), LiveDesc: 0, RefetchTim: 10, Bytes: 10},
		{LID: exID(4), LiveDesc: 5, RefetchTim: 10, Bytes: 10},
	}
	fmt.Println(eviction.ComputeEvictionOrder(layers))

	// Correct: equal scores break ties by LayerID ascending, so the result is
	// deterministic independent of input order.
	swapped := []eviction.LayerValue{layers[1], layers[0], layers[2], layers[3]}
	fmt.Println(eviction.ComputeEvictionOrder(swapped))

	// Incorrect: the result holds indices into the input slice, not layer IDs.
	fmt.Println(len(eviction.ComputeEvictionOrder(nil)))
	// Output:
	// [2 1 0 3]
	// [2 0 1 3]
	// 0
}
