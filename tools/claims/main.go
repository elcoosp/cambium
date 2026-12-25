// Command claims validates that every performance claim in the docs resolves to
// a row in bench/ledger.jsonl and that ledger raw files exist.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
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

var (
	claimMarker = regexp.MustCompile(`<!--\s*claim:([a-zA-Z0-9._-]+)\s*-->`)
	claimNumber = regexp.MustCompile(`\b\d+(?:[.,]\d+)?\s*(?:%|M events/s|events/s|ms|µs|ns/op|allocations?|x faster)\b`)
	docFiles    = []string{"README.md", "FAILURE_TRADEOFFS.md", filepath.Join("docs", "SLO.md")}
	ledgerFile  = filepath.Join("bench", "ledger.jsonl")
)

func main() {
	rows, err := readLedger(ledgerFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	failures := 0
	used := map[string]bool{}
	for _, r := range rows {
		if r.ID == "" {
			fmt.Fprintf(os.Stderr, "ledger: row with empty id\n")
			failures++
		}
		if _, err := os.Stat(r.RawPath); err != nil {
			fmt.Fprintf(os.Stderr, "ledger %s: raw file %s missing\n", r.ID, r.RawPath)
			failures++
		}
	}
	for _, file := range docFiles {
		n, err := checkDoc(file, rows, used)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		failures += n
	}
	if failures > 0 {
		fmt.Fprintf(os.Stderr, "claims: %d problem(s)\n", failures)
		os.Exit(1)
	}
	fmt.Printf("claims: %d ledger row(s), all claims resolve\n", len(rows))
}

func readLedger(path string) ([]ledgerRow, error) {
	f, err := os.Open(path) //nolint:gosec // fixed repo path
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var rows []ledgerRow
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var r ledgerRow
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return nil, fmt.Errorf("ledger %s: %w", path, err)
		}
		rows = append(rows, r)
	}
	return rows, sc.Err()
}

func checkDoc(file string, rows []ledgerRow, used map[string]bool) (int, error) {
	byID := map[string]ledgerRow{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	f, err := os.Open(file) //nolint:gosec // fixed doc path
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	failures := 0
	inCode := false
	sc := bufio.NewScanner(f)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := sc.Text()
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inCode = !inCode
			continue
		}
		if inCode {
			continue
		}
		markers := claimMarker.FindAllStringSubmatch(line, -1)
		for _, m := range markers {
			id := m[1]
			row, ok := byID[id]
			if !ok {
				fmt.Fprintf(os.Stderr, "%s:%d: claim %q has no ledger row\n", file, lineNo, id)
				failures++
				continue
			}
			if row.Display == "" || !strings.Contains(line, row.Display) {
				fmt.Fprintf(os.Stderr, "%s:%d: claim %q display %q not found on line\n", file, lineNo, id, row.Display)
				failures++
			}
			used[id] = true
		}
		if len(markers) == 0 && claimNumber.MatchString(line) {
			fmt.Fprintf(os.Stderr, "%s:%d: numeric claim without ledger marker: %s\n", file, lineNo, strings.TrimSpace(line))
			failures++
		}
	}
	return failures, sc.Err()
}
