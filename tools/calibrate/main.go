// Command calibrate measures real compile/test/git slowdown factors on the
// workload driver and writes a versioned slowdown table, raw output and
// optional ledger rows.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/elcoosp/cambium/internal/calibrate"
	"github.com/elcoosp/cambium/internal/slowdown"
)

type ledgerRow struct {
	ID       string  `json:"id"`
	Commit   string  `json:"commit"`
	Go       string  `json:"go"`
	Hardware string  `json:"hardware"`
	Cmd      string  `json:"cmd"`
	RawPath  string  `json:"raw_path"`
	Metric   string  `json:"metric"`
	Value    float64 `json:"value"`
	Display  string  `json:"display"`
}

func main() {
	mode := flag.String("mode", "smoke", "calibration mode: smoke or full")
	out := flag.String("out", "bench/slowdown.json", "slowdown table JSON output path")
	raw := flag.String("raw", "", "raw sample output path (default bench/raw/slowdown_<commit>.txt)")
	commit := flag.String("commit", "", "commit recorded in the table (default git HEAD)")
	ledger := flag.String("ledger", "", "append ledger rows here (full mode only)")
	flag.Parse()

	if *mode != "smoke" && *mode != "full" {
		fmt.Fprintf(os.Stderr, "calibrate: unknown mode %q\n", *mode)
		os.Exit(1)
	}
	opts, err := calibrate.OptionsForMode(*mode)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	commitShort := *commit
	if commitShort == "" {
		commitShort = gitCommit()
	}
	rawPath := *raw
	if rawPath == "" {
		rawPath = filepath.Join("bench", "raw", fmt.Sprintf("slowdown_%s.txt", commitShort))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	res, err := calibrate.Measure(ctx, opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	hw := hardware()
	goVersion := runtime.Version()
	cmdLine := "go run ./tools/calibrate -mode " + *mode
	doc := slowdown.Document{
		Version:   slowdown.DocumentVersion,
		Commit:    commitShort,
		GoVersion: goVersion,
		Hardware:  hw,
		Cmd:       cmdLine,
		RawPath:   filepath.ToSlash(rawPath),
		Table:     res.Table,
	}
	if err := os.MkdirAll(filepath.Dir(*out), 0o750); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	tableFile, err := os.Create(*out) //nolint:gosec // output path chosen by the caller
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := slowdown.SaveDocument(tableFile, doc); err != nil {
		_ = tableFile.Close()
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := tableFile.Close(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := writeRaw(rawPath, doc, res); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	appended := 0
	if *mode == "full" && *ledger != "" {
		appended, err = appendLedger(*ledger, doc, res)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	fmt.Printf("slowdown mode=%s commit=%s hardware=%q\n", *mode, commitShort, hw)
	for _, st := range res.Stages {
		fmt.Printf("%s isolated_ms=%.2f loaded_ms=%.2f factor=%.2fx samples=%d/%d\n",
			st.Stage, float64(st.IsolatedMedianNs)/1e6, float64(st.LoadedMedianNs)/1e6,
			st.Factor, st.IsolatedN, st.LoadedN)
	}
	fmt.Printf("wrote %s raw=%s ledger_rows=%d\n", *out, rawPath, appended)
}

func gitCommit() string {
	out, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(out))
}

func hardware() string {
	base := runtime.GOOS + "/" + runtime.GOARCH + "/" + strconv.Itoa(runtime.NumCPU()) + "cpu"
	switch runtime.GOOS {
	case "darwin":
		if out, err := exec.Command("sysctl", "-n", "machdep.cpu.brand_string").Output(); err == nil {
			if brand := strings.TrimSpace(string(out)); brand != "" {
				return brand + " (" + base + ")"
			}
		}
	case "linux":
		if data, err := os.ReadFile("/proc/cpuinfo"); err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				if strings.HasPrefix(line, "model name") {
					if _, model, ok := strings.Cut(line, ":"); ok {
						return strings.TrimSpace(model) + " (" + base + ")"
					}
				}
			}
		}
	}
	return base
}

func writeRaw(path string, doc slowdown.Document, res calibrate.Result) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	f, err := os.Create(path) //nolint:gosec // output path chosen by the caller
	if err != nil {
		return err
	}
	fmt.Fprintf(f, "# commit=%s go=%s hardware=%q cmd=%q\n", doc.Commit, doc.GoVersion, doc.Hardware, doc.Cmd)
	for _, st := range res.Stages {
		fmt.Fprintf(f, "# stage=%s isolated_median_ns=%d loaded_median_ns=%d factor=%.4f isolated_n=%d loaded_n=%d\n",
			st.Stage, st.IsolatedMedianNs, st.LoadedMedianNs, st.Factor, st.IsolatedN, st.LoadedN)
	}
	if err := calibrate.WriteRaw(f, res.Samples); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func appendLedger(path string, doc slowdown.Document, res calibrate.Result) (int, error) {
	existing, err := readLedgerIDs(path)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return 0, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) //nolint:gosec // caller path
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	appended := 0
	for _, st := range res.Stages {
		id := "slowdown-" + st.Stage
		if existing[id] {
			continue
		}
		row := ledgerRow{
			ID:       id,
			Commit:   doc.Commit,
			Go:       doc.GoVersion,
			Hardware: doc.Hardware,
			Cmd:      doc.Cmd,
			RawPath:  doc.RawPath,
			Metric:   "slowdown_factor",
			Value:    st.Factor,
			Display:  fmt.Sprintf("%.2fx factor", st.Factor),
		}
		line, err := json.Marshal(row)
		if err != nil {
			return appended, err
		}
		if _, err := f.Write(append(line, '\n')); err != nil {
			return appended, err
		}
		existing[id] = true
		appended++
	}
	return appended, nil
}

func readLedgerIDs(path string) (map[string]bool, error) {
	ids := map[string]bool{}
	f, err := os.Open(path) //nolint:gosec // caller path
	if os.IsNotExist(err) {
		return ids, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var row ledgerRow
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return nil, fmt.Errorf("calibrate: parse ledger: %w", err)
		}
		if row.ID != "" {
			ids[row.ID] = true
		}
	}
	return ids, sc.Err()
}
