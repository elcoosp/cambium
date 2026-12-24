// Package eviction implements the eviction component.
package eviction

import (
	"container/list"
	"sort"

	"github.com/elcoosp/cambium/internal/model"
)

// LayerValue represents the computed value of a layer for eviction decisions.
type LayerValue struct {
	LID        model.LayerID
	LiveDesc   int64 // number of live descendants
	RefetchTim int64 // refetch time in nanoseconds
	Bytes      int64
	Score      float64 // value / bytes, lower = evict first
}

// LRUCache is a Least Recently Used cache for layers.
type LRUCache struct {
	capacity int
	items    *list.List // list of layerIDs
	position map[model.LayerID]*list.Element
}

// NewLRUCache creates a new LRU cache with the given capacity.
func NewLRUCache(capacity int) *LRUCache {
	return &LRUCache{
		capacity: capacity,
		items:    list.New(),
		position: make(map[model.LayerID]*list.Element),
	}
}

// Add adds a layer to the cache. If the cache is full, the least recently used layer is evicted.
func (c *LRUCache) Add(lid model.LayerID) {
	// If already in cache, move to front
	if elem, ok := c.position[lid]; ok {
		c.items.MoveToFront(elem)
		return
	}

	// If at capacity, evict the least recently used (back of list)
	if c.items.Len() >= c.capacity {
		evictElem := c.items.Back()
		if evictElem != nil {
			evictLID := evictElem.Value.(model.LayerID)
			delete(c.position, evictLID)
			c.items.Remove(evictElem)
		}
	}

	// Add new layer to front
	c.position[lid] = c.items.PushFront(lid)
}

// Contains checks if a layer is in the cache.
func (c *LRUCache) Contains(lid model.LayerID) bool {
	_, ok := c.position[lid]
	return ok
}

// Remove removes a layer from the cache.
func (c *LRUCache) Remove(lid model.LayerID) {
	if elem, ok := c.position[lid]; ok {
		c.items.Remove(elem)
		delete(c.position, lid)
	}
}

// AncestorLRUCache is an ancestor-aware LRU cache.
// It tracks layer dependencies and ensures ancestor layers are not evicted
// before their descendants.
type AncestorLRUCache struct {
	base     *LRUCache
	ancestry map[model.LayerID]map[model.LayerID]bool
}

// NewAncestorLRUCache creates a new ancestor-aware LRU cache.
func NewAncestorLRUCache(capacity int) *AncestorLRUCache {
	return &AncestorLRUCache{
		base:     NewLRUCache(capacity),
		ancestry: make(map[model.LayerID]map[model.LayerID]bool),
	}
}

// Add adds a layer to the ancestor-aware cache.
func (c *AncestorLRUCache) Add(lid model.LayerID, ancestors []model.LayerID) {
	// Add base layer
	c.base.Add(lid)

	// Track ancestry
	if c.ancestry[lid] == nil {
		c.ancestry[lid] = make(map[model.LayerID]bool)
	}
	for _, anc := range ancestors {
		c.ancestry[lid][anc] = true
		// Also ensure ancestor is in cache
		c.base.Add(anc)
	}
}

// Contains checks if a layer is in the cache, considering ancestry.
// A layer is considered present if it's in the base cache OR if it has
// ancestors that are in the cache (preventing eviction of ancestors before descendants).
func (c *AncestorLRUCache) Contains(lid model.LayerID) bool {
	// Check if the layer itself is in the base cache
	if c.base.Contains(lid) {
		return true
	}
	// Check if any ancestor of this layer is in the base cache
	// This prevents evicting ancestor layers before their descendants
	for ancestor := range c.ancestry[lid] {
		if c.base.Contains(ancestor) {
			return true
		}
	}
	return false
}

// EvictValue computes the eviction value for a layer.
// value(layer) = live_descendants * refetch_time / bytes
// Lower value = should be evicted first. Returns 0 if bytes is 0.
func EvictValue(liveDescendants int64, refetchTime int64, bytes int64) float64 {
	if bytes == 0 {
		return 0
	}
	return float64(liveDescendants*refetchTime) / float64(bytes)
}

// ComputeEvictionOrder computes the order of layers to evict based on value.
// Lower value = should be evicted first.
// Uses EvictValue to compute scores from LayerValue structs.
func ComputeEvictionOrder(layers []LayerValue) []int {
	// Create indices
	indices := make([]int, len(layers))
	for i := range layers {
		indices[i] = i
	}

	// Sort by eviction value (value/bytes), lower first
	sort.Slice(indices, func(i, j int) bool {
		return EvictValue(layers[indices[i]].LiveDesc, layers[indices[i]].RefetchTim, layers[indices[i]].Bytes) <
			EvictValue(layers[indices[j]].LiveDesc, layers[indices[j]].RefetchTim, layers[indices[j]].Bytes)
	})

	return indices
}
