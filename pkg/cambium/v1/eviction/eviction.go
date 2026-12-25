// Package eviction implements byte-capacity layer cache eviction: a pinned
// least-recently-used cache, an ancestor-aware variant that keeps the
// ancestors of live descendants pinned, and the overflow-safe value ordering
// used to pick victims.
package eviction

import (
	"container/list"
	"math"
	"slices"
	"sort"

	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
)

// LayerValue is the eviction metadata for one resident layer.
type LayerValue struct {
	LID        model.LayerID
	LiveDesc   int64 // number of live descendants
	RefetchTim int64 // refetch time in nanoseconds
	Bytes      int64
}

// LRUCache is a byte-capacity Least Recently Used cache with pinning.
type LRUCache struct {
	capacity int64
	used     int64
	items    *list.List // front = most recently used, values are model.LayerID
	position map[model.LayerID]*list.Element
	sizes    map[model.LayerID]int64
	pins     map[model.LayerID]int
	onEvict  func(model.LayerID)
}

// NewLRUCache creates a cache holding at most capacityBytes bytes.
func NewLRUCache(capacityBytes int64) *LRUCache {
	if capacityBytes < 0 {
		capacityBytes = 0
	}
	return &LRUCache{
		capacity: capacityBytes,
		items:    list.New(),
		position: make(map[model.LayerID]*list.Element),
		sizes:    make(map[model.LayerID]int64),
		pins:     make(map[model.LayerID]int),
	}
}

// Capacity returns the byte capacity of the cache.
func (c *LRUCache) Capacity() int64 { return c.capacity }

// Used returns the number of resident bytes.
func (c *LRUCache) Used() int64 { return c.used }

// Len returns the number of resident layers.
func (c *LRUCache) Len() int { return c.items.Len() }

// Add inserts a layer of the given size, evicting least recently used unpinned
// layers until it fits. It returns false and leaves the cache unchanged when
// the layer cannot fit without evicting a pinned layer (or is larger than the
// whole capacity).
func (c *LRUCache) Add(lid model.LayerID, size int64) bool {
	if size < 0 {
		size = 0
	}
	if elem, ok := c.position[lid]; ok {
		c.items.MoveToFront(elem)
		return true
	}
	if size > c.capacity {
		return false
	}
	if !c.reclaim(c.used + size - c.capacity) {
		return false
	}
	c.position[lid] = c.items.PushFront(lid)
	c.sizes[lid] = size
	c.used += size
	return true
}

// reclaim evicts unpinned least recently used layers until at least need bytes
// are freed. It returns false when pinned layers block reclaiming enough.
func (c *LRUCache) reclaim(need int64) bool {
	if need <= 0 {
		return true
	}
	if c.used > c.capacity {
		need = c.used - c.capacity
	}
	for need > 0 {
		evicted := false
		for elem := c.items.Back(); elem != nil; elem = elem.Prev() {
			lid := elem.Value.(model.LayerID)
			if c.pins[lid] > 0 {
				continue
			}
			size := c.sizes[lid]
			delete(c.position, lid)
			delete(c.sizes, lid)
			c.items.Remove(elem)
			c.used -= size
			need -= size
			evicted = true
			if c.onEvict != nil {
				c.onEvict(lid)
			}
			break
		}
		if !evicted {
			return false
		}
	}
	return true
}

// Contains reports whether the layer itself is resident. Ancestors never count
// as a hit.
func (c *LRUCache) Contains(lid model.LayerID) bool {
	_, ok := c.position[lid]
	return ok
}

// Pinned reports whether the layer is currently pinned.
func (c *LRUCache) Pinned(lid model.LayerID) bool {
	return c.pins[lid] > 0
}

// Pin pins a resident layer. It returns false if the layer is not resident.
func (c *LRUCache) Pin(lid model.LayerID) bool {
	if _, ok := c.position[lid]; !ok {
		return false
	}
	c.pins[lid]++
	return true
}

// Unpin releases one pin on a layer. It returns false if the layer was not pinned.
func (c *LRUCache) Unpin(lid model.LayerID) bool {
	if c.pins[lid] == 0 {
		return false
	}
	c.pins[lid]--
	if c.pins[lid] == 0 {
		delete(c.pins, lid)
	}
	return true
}

// Remove deletes a layer. Pinned layers cannot be removed; Remove returns false.
func (c *LRUCache) Remove(lid model.LayerID) bool {
	elem, ok := c.position[lid]
	if !ok {
		return false
	}
	if c.pins[lid] > 0 {
		return false
	}
	c.items.Remove(elem)
	c.used -= c.sizes[lid]
	delete(c.position, lid)
	delete(c.sizes, lid)
	if c.onEvict != nil {
		c.onEvict(lid)
	}
	return true
}

// Keys returns resident layers from least recently used to most recently used.
func (c *LRUCache) Keys() []model.LayerID {
	keys := make([]model.LayerID, 0, c.items.Len())
	for elem := c.items.Back(); elem != nil; elem = elem.Prev() {
		keys = append(keys, elem.Value.(model.LayerID))
	}
	return keys
}

// LayerEntry is a layer and its size.
type LayerEntry struct {
	ID    model.LayerID
	Bytes int64
}

// AncestorLRUCache is a byte-capacity LRU cache that keeps the ancestors of
// live descendants pinned while any descendant is resident.
type AncestorLRUCache struct {
	base        *LRUCache
	descendants map[model.LayerID]int             // ancestor -> live descendant count
	ancestorsOf map[model.LayerID][]model.LayerID // descendant -> ancestors
}

// NewAncestorLRUCache creates a cache holding at most capacityBytes bytes.
func NewAncestorLRUCache(capacityBytes int64) *AncestorLRUCache {
	c := &AncestorLRUCache{
		base:        NewLRUCache(capacityBytes),
		descendants: make(map[model.LayerID]int),
		ancestorsOf: make(map[model.LayerID][]model.LayerID),
	}
	c.base.onEvict = c.releaseAncestors
	return c
}

// releaseAncestors drops the descendant's hold on its ancestors when the
// descendant is evicted, so ancestor pins never leak.
func (c *AncestorLRUCache) releaseAncestors(lid model.LayerID) {
	for _, anc := range c.ancestorsOf[lid] {
		c.descendants[anc]--
		if c.descendants[anc] <= 0 {
			delete(c.descendants, anc)
			c.base.Unpin(anc)
		}
	}
	delete(c.ancestorsOf, lid)
}

// Add inserts a layer and its ancestor chain. Ancestors are inserted if needed
// with the sizes provided in ancestors and stay pinned while the descendant is
// resident. It returns false (and changes nothing) when the entries cannot fit
// without evicting pinned layers.
func (c *AncestorLRUCache) Add(entry LayerEntry, ancestors []LayerEntry) bool {
	// Fast path: the descendant is already resident.
	alreadyDescendant := c.base.Contains(entry.ID)

	if !c.base.Contains(entry.ID) && !c.base.Add(entry.ID, entry.Bytes) {
		return false
	}
	for _, anc := range ancestors {
		if !c.base.Contains(anc.ID) {
			if !c.base.Add(anc.ID, anc.Bytes) {
				if !alreadyDescendant {
					c.base.Remove(entry.ID)
				}
				return false
			}
		}
	}
	if !alreadyDescendant {
		ids := make([]model.LayerID, 0, len(ancestors))
		for _, anc := range ancestors {
			ids = append(ids, anc.ID)
			c.descendants[anc.ID]++
			if !c.base.Pin(anc.ID) {
				return false
			}
		}
		c.ancestorsOf[entry.ID] = ids
	}
	return true
}

// Contains reports whether this layer is itself resident. Ancestors do not
// fabricate hits.
func (c *AncestorLRUCache) Contains(lid model.LayerID) bool {
	return c.base.Contains(lid)
}

// Pin pins a resident layer against eviction.
func (c *AncestorLRUCache) Pin(lid model.LayerID) bool { return c.base.Pin(lid) }

// Unpin releases a pin previously taken with Pin. Ancestor pins are managed by
// Add and are released only when the last live descendant is removed.
func (c *AncestorLRUCache) Unpin(lid model.LayerID) bool {
	return c.base.Unpin(lid)
}

// Remove removes a layer, releasing the ancestor pins it held and pruning the
// ancestry maps. Pinned layers (including ancestors still needed by a live
// descendant) cannot be removed; Remove returns false for them.
func (c *AncestorLRUCache) Remove(lid model.LayerID) bool {
	if c.descendants[lid] > 0 {
		return false
	}
	return c.base.Remove(lid)
}

// Used returns the number of resident bytes.
func (c *AncestorLRUCache) Used() int64 { return c.base.Used() }

// Len returns the number of resident layers.
func (c *AncestorLRUCache) Len() int { return c.base.Len() }

// Keys returns resident layers from least to most recently used.
func (c *AncestorLRUCache) Keys() []model.LayerID { return c.base.Keys() }

// EvictValue computes the eviction value density for a layer:
// value = live_descendants * refetch_time / bytes. Lower values are evicted
// first. Zero-byte layers are free to keep and get +Inf. The multiplication is
// done in float64 so it cannot overflow int64.
func EvictValue(liveDescendants int64, refetchTime int64, bytes int64) float64 {
	if bytes <= 0 {
		return math.Inf(1)
	}
	if liveDescendants < 0 {
		liveDescendants = 0
	}
	if refetchTime < 0 {
		refetchTime = 0
	}
	return float64(liveDescendants) * float64(refetchTime) / float64(bytes)
}

// ComputeEvictionOrder returns indices into layers sorted by eviction value,
// lowest first, with deterministic ties broken by LayerID ascending. Scores are
// computed once, outside the comparator, and the sort is stable.
func ComputeEvictionOrder(layers []LayerValue) []int {
	type scored struct {
		idx   int
		score float64
	}
	items := make([]scored, len(layers))
	for i := range layers {
		items[i] = scored{
			idx:   i,
			score: EvictValue(layers[i].LiveDesc, layers[i].RefetchTim, layers[i].Bytes),
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].score != items[j].score {
			return items[i].score < items[j].score
		}
		return slices.Compare(layers[items[i].idx].LID[:], layers[items[j].idx].LID[:]) < 0
	})
	order := make([]int, len(items))
	for i := range items {
		order[i] = items[i].idx
	}
	return order
}
