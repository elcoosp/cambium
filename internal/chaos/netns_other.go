//go:build !linux

package chaos

import "context"

// maybeKernelPartition is a no-op off Linux; the TCP proxy is the partition
// mechanism on every platform.
func maybeKernelPartition(context.Context) (func(), error) {
	return nil, nil //nolint:nilnil // nil cleanup means no kernel partition was applied
}
