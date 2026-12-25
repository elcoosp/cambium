// Command demo runs a deterministic three-minute terminal tour of Cambium:
// a fork tree, live placement with cost breakdowns, an explain trace, and the
// real layer store and executor code paths.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/elcoosp/cambium/internal/executor"
	"github.com/elcoosp/cambium/internal/layerstore"
	"github.com/elcoosp/cambium/internal/sim"
	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
	"github.com/elcoosp/cambium/pkg/cambium/v1/placement"
	"github.com/elcoosp/cambium/pkg/cambium/v1/trace"
)

const (
	demoSeed     int64 = 7
	demoFanout         = 3
	demoDepth          = 2
	demoHosts          = 4
	demoLink     int64 = 10_000_000
	demoCache    int64 = 1 << 20
	demoSlowdown int64 = 1_000_000
)

func main() {
	if err := run(os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(stdout io.Writer) error {
	var out strings.Builder
	tr := trace.Generate(trace.DefaultConfig(demoSeed, demoFanout, demoDepth))
	if err := trace.Validate(tr); err != nil {
		return fmt.Errorf("demo: invalid trace: %w", err)
	}
	sc := sim.NewScenario(tr, demoHosts, demoLink, demoCache, map[string]int64{placement.StageCompile: demoSlowdown})

	fmt.Fprintln(&out, "Cambium terminal demo")
	fmt.Fprintf(&out, "deterministic config: seed=%d fanout=%d depth=%d hosts=%d link=%dB/s cache=%dB slowdown=%dns\n",
		demoSeed, demoFanout, demoDepth, demoHosts, demoLink, demoCache, demoSlowdown)

	fmt.Fprintln(&out, "\n== 1. Fork tree ==")
	fmt.Fprintf(&out, "trace %s: %d sandboxes across %d fork generations\n", tr.ID, len(tr.Sandboxes), tr.Depth)
	printTree(&out, tr)

	fmt.Fprintln(&out, "\n== 2. Live placement ==")
	view, batch, err := sim.BuildView(sc)
	if err != nil {
		return fmt.Errorf("demo: build view: %w", err)
	}
	placer := placement.NewPlacer(demoLink, map[string]int64{placement.StageCompile: demoSlowdown})
	assignments := placer.Place(view, batch, make([]model.Assignment, len(batch)))
	var transferNs, contentionNs, evictionNs int64
	perHost := make(map[uint32]int, demoHosts)
	for i, a := range assignments {
		if a.Host == model.UnassignedHost {
			fmt.Fprintf(&out, "  sandbox %d -> unassigned\n", batch[i].ID)
			continue
		}
		perHost[a.Host]++
		transferNs += a.Reason.TransferNs
		contentionNs += a.Reason.ContentionNs
		evictionNs += a.Reason.EvictionNs
		fmt.Fprintf(&out, "  sandbox %d -> host %d  transfer=%dns contention=%dns eviction=%dns total=%dns\n",
			batch[i].ID, a.Host, a.Reason.TransferNs, a.Reason.ContentionNs, a.Reason.EvictionNs, a.Reason.Total())
	}
	hostIDs := make([]uint32, 0, len(perHost))
	for id := range perHost {
		hostIDs = append(hostIDs, id)
	}
	sort.Slice(hostIDs, func(i, j int) bool { return hostIDs[i] < hostIDs[j] })
	fmt.Fprint(&out, "  host load:")
	for _, id := range hostIDs {
		fmt.Fprintf(&out, " host%d=%d", id, perHost[id])
	}
	fmt.Fprintf(&out, "\n  cost breakdown: transfer=%dns contention=%dns eviction=%dns total=%dns\n",
		transferNs, contentionNs, evictionNs, transferNs+contentionNs+evictionNs)

	results, err := sim.RunAll(sc)
	if err != nil {
		return fmt.Errorf("demo: run policies: %w", err)
	}
	fmt.Fprintln(&out, "  simulation (same scenario and shared cost evaluator):")
	fmt.Fprintf(&out, "  %-12s %8s %13s %13s %12s %14s %12s\n", "policy", "assigned", "transfer_ns", "contention_ns", "eviction_ns", "total_ns", "lower_bound")
	for _, r := range results {
		fmt.Fprintf(&out, "  %-12s %8d %13d %13d %12d %14d %12d\n",
			r.Policy, r.Assigned, r.TransferNs, r.ContentionNs, r.EvictionNs, r.TotalNs, r.LowerBoundNs)
	}

	fmt.Fprintln(&out, "\n== 3. Explain trace ==")
	explained := batch[len(batch)-1].ID
	decision, err := placer.Explain(view, batch, explained)
	if err != nil {
		return fmt.Errorf("demo: explain: %w", err)
	}
	fmt.Fprintf(&out, "cambium-explain -seed %d -fanout %d -depth %d -hosts %d -link %d -cache %d -slowdown %d -sandbox %d\n",
		demoSeed, demoFanout, demoDepth, demoHosts, demoLink, demoCache, demoSlowdown, explained)
	fmt.Fprint(&out, decision.String())

	fmt.Fprintln(&out, "\n== 4. Real layer store and executor ==")
	layerCount, layerBytes, storeLine, err := runLayerStore(tr)
	if err != nil {
		return err
	}
	fmt.Fprintf(&out, "layerstore: %d unique layers, %d bytes stored and sha256-verified; %s\n", layerCount, layerBytes, storeLine)
	execLine, err := runExecutor(context.Background(), explained)
	if err != nil {
		return err
	}
	fmt.Fprintf(&out, "executor: sandbox %d %s\n", explained, execLine)

	fmt.Fprintln(&out, "\nDemo complete.")
	_, err = io.WriteString(stdout, out.String())
	return err
}

func printTree(w *strings.Builder, tr *trace.Trace) {
	children := make(map[uint64][]trace.Sandbox)
	var roots []trace.Sandbox
	for _, sb := range tr.Sandboxes {
		if sb.Parent == 0 {
			roots = append(roots, sb)
			continue
		}
		children[sb.Parent] = append(children[sb.Parent], sb)
	}
	var walk func(sb trace.Sandbox, prefix string, root, last bool)
	walk = func(sb trace.Sandbox, prefix string, root, last bool) {
		if root {
			fmt.Fprintf(w, "%s  layers=%d bytes=%d\n", sandboxLabel(sb), len(sb.Layers), layerBytes(sb.Layers))
		} else {
			connector := "├── "
			if last {
				connector = "└── "
			}
			fmt.Fprintf(w, "%s%s%s  layers=%d bytes=%d\n", prefix, connector, sandboxLabel(sb), len(sb.Layers), layerBytes(sb.Layers))
		}
		childPrefix := prefix
		if !root {
			if last {
				childPrefix += "    "
			} else {
				childPrefix += "│   "
			}
		}
		kids := children[sb.ID]
		for i, kid := range kids {
			walk(kid, childPrefix, false, i == len(kids)-1)
		}
	}
	for _, root := range roots {
		walk(root, "", true, true)
	}
}

func sandboxLabel(sb trace.Sandbox) string {
	return fmt.Sprintf("sandbox %d (parent %d)", sb.ID, sb.Parent)
}

func layerBytes(layers []trace.Layer) int64 {
	var total int64
	for _, l := range layers {
		total += l.Bytes
	}
	return total
}

func runLayerStore(tr *trace.Trace) (int, int64, string, error) {
	dir, err := os.MkdirTemp("", "cambium-demo-store-*")
	if err != nil {
		return 0, 0, "", fmt.Errorf("demo: temp store dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	store, err := layerstore.New(layerstore.Config{Root: filepath.Join(dir, "store")})
	if err != nil {
		return 0, 0, "", fmt.Errorf("demo: layerstore: %w", err)
	}
	unique := make(map[string]struct{})
	for _, sb := range tr.Sandboxes {
		for _, l := range sb.Layers {
			unique[l.ID] = struct{}{}
		}
	}
	ids := make([]string, 0, len(unique))
	for id := range unique {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	ctx := context.Background()
	var totalBytes int64
	var first model.LayerID
	for i, id := range ids {
		payload := []byte(fmt.Sprintf("cambium-demo|seed=%d|layer=%s", demoSeed, id))
		digest, err := store.Put(ctx, payload)
		if err != nil {
			return 0, 0, "", fmt.Errorf("demo: layerstore put: %w", err)
		}
		got, err := store.Get(ctx, digest)
		if err != nil {
			return 0, 0, "", fmt.Errorf("demo: layerstore get: %w", err)
		}
		if string(got) != string(payload) {
			return 0, 0, "", errors.New("demo: layerstore read back different content")
		}
		totalBytes += int64(len(payload))
		if i == 0 {
			first = digest
		}
	}
	if err := store.Pin(first); err != nil {
		return 0, 0, "", fmt.Errorf("demo: layerstore pin: %w", err)
	}
	pinnedRemoval := store.Remove(ctx, first)
	if !errors.Is(pinnedRemoval, layerstore.ErrPinned) {
		return 0, 0, "", fmt.Errorf("demo: removing a pinned layer returned %v, want ErrPinned", pinnedRemoval)
	}
	return len(ids), totalBytes, "pinned layer removal refused (layerstore: layer is pinned)", nil
}

func runExecutor(ctx context.Context, sandboxID model.SandboxID) (string, error) {
	dir, err := os.MkdirTemp("", "cambium-demo-exec-*")
	if err != nil {
		return "", fmt.Errorf("demo: temp exec dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	ex, err := executor.NewExecutor(executor.Config{
		ID:        1,
		LinkBytes: demoLink,
		CacheDir:  filepath.Join(dir, "host-1"),
	})
	if err != nil {
		return "", fmt.Errorf("demo: executor: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	helper, err := buildDemoChild(dir)
	if err != nil {
		return "", err
	}
	argv := []string{helper, strconv.FormatUint(uint64(sandboxID), 10)}
	res, err := ex.Run(ctx, uint64(sandboxID), argv)
	if err != nil {
		return "", fmt.Errorf("demo: executor run: %w", err)
	}
	return fmt.Sprintf("exit=%d stdout=%q stderr=%q", res.ExitCode, strings.TrimSpace(string(res.Stdout)), strings.TrimSpace(string(res.Stderr))), nil
}

// buildDemoChild compiles a portable helper that prints "sandbox <id> ready".
func buildDemoChild(dir string) (string, error) {
	srcDir := filepath.Join(dir, "child")
	if err := os.MkdirAll(srcDir, 0o750); err != nil {
		return "", fmt.Errorf("demo: child dir: %w", err)
	}
	src := filepath.Join(srcDir, "main.go")
	const code = `package main

import (
	"fmt"
	"os"
)

func main() {
	id := "?"
	if len(os.Args) > 1 {
		id = os.Args[1]
	}
	fmt.Printf("sandbox %s ready", id)
}
`
	if err := os.WriteFile(src, []byte(code), 0o600); err != nil {
		return "", fmt.Errorf("demo: child source: %w", err)
	}
	bin := filepath.Join(srcDir, "child")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", bin, src) //nolint:gosec // src is a temp file written by this function
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("demo: build child: %w: %s", err, out)
	}
	return bin, nil
}
