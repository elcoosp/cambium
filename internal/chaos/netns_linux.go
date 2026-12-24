//go:build linux

package chaos

import (
	"context"
	"fmt"
	"os"
	"os/exec"
)

// maybeKernelPartition optionally applies a kernel-level tc netem 100% loss
// rule to the interface named by CAMBIUM_CHAOS_TC_IFACE. It is opt-in because
// it requires CAP_NET_ADMIN and changes host networking. Without the variable
// it is a no-op and the TCP proxy remains the partition mechanism.
func maybeKernelPartition(ctx context.Context) (func(), error) {
	iface := os.Getenv("CAMBIUM_CHAOS_TC_IFACE")
	if iface == "" {
		return func() {}, nil
	}
	apply := exec.CommandContext(ctx, "tc", "qdisc", "replace", "dev", iface, "root", "netem", "loss", "100%") //nolint:gosec // opt-in interface name from the operator's environment
	if out, err := apply.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("chaos: tc netem loss: %w: %s", err, out)
	}
	return func() {
		_ = exec.CommandContext(context.WithoutCancel(ctx), "tc", "qdisc", "del", "dev", iface, "root").Run() //nolint:gosec // paired cleanup for the opt-in rule above
	}, nil
}
