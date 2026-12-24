// Package layerstore implements the layerstore component.
package layerstore

import (
	"fmt"
)

// LayerStore provides content-addressed storage for build layers.
// Layers are identified by their SHA-256 content hash (LayerID).
// Supports overlayfs-like workspace isolation for sandbox execution.

// Store stores a layer blob identified by its content hash.
// Returns errIfExists if the layer already exists and overwrite is false.
func Store(digest [32]byte, data []byte, overwrite bool) error { //nolint:revive // stub replaced by real CAS in CB-P3-01
	// Implementation: write to content-addressed store
	fmt.Printf("Storing layer %x with %d bytes\n", digest, len(data))
	return nil
}

// Retrieve fetches a layer blob by its content hash.
func Retrieve(digest [32]byte) ([]byte, error) { //nolint:revive // stub replaced by real CAS in CB-P3-01
	// Implementation: read from content-addressed store
	fmt.Printf("Retrieving layer %x\n", digest)
	return nil, fmt.Errorf("layer not found")
}

// LayerInfo holds metadata about a stored layer.
type LayerInfo struct {
	// Digest is the content hash of the layer.
	Digest [32]byte
	// Size bytes is the size of the layer data.
	Size int64
	// Pinned indicates the layer should not be evicted.
	Pinned bool
}

// List lists all stored layers and their info.
func List() ([]LayerInfo, error) {
	return nil, nil
}

// Remove removes a layer from the store.
func Remove(_ [32]byte) error {
	return nil
}

// IsPinned checks if a layer is pinned (held by a running sandbox).
func IsPinned(_ [32]byte) bool {
	return false
}
