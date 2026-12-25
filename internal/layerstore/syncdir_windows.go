//go:build windows

package layerstore

// syncDir is a no-op on Windows: directory handles cannot be flushed with
// FlushFileBuffers; file contents are already fsynced before rename.
func syncDir(string) error { return nil }
