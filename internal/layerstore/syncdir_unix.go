//go:build !windows

package layerstore

import "os"

// syncDir fsyncs a directory so renames inside it are durable.
func syncDir(dir string) error {
	f, err := os.Open(dir) //nolint:gosec // directory path is inside the configured store root
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return f.Sync()
}
