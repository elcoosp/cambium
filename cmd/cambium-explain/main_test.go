package main

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elcoosp/cambium/pkg/cambium/v1/placement"
)

var update = flag.Bool("update", false, "rewrite golden files")

const goldenTrace = "../../pkg/cambium/v1/trace/testdata/golden/trace-small.json"

func TestExplainGolden(t *testing.T) {
	base := []string{"-seed", "1", "-fanout", "2", "-depth", "2", "-sandbox", "4",
		"-hosts", "3", "-link", "1000000", "-cache", "8192", "-slowdown", "500000"}
	cases := []struct {
		name  string
		extra []string
	}{
		{name: "explain-golden.txt"},
		{name: "explain-golden.json", extra: []string{"-json"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			args := append(append([]string(nil), base...), tc.extra...)
			if err := run(args, &buf); err != nil {
				t.Fatalf("run: %v", err)
			}
			path := filepath.Join("testdata", tc.name)
			if *update {
				if err := os.MkdirAll("testdata", 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path) //nolint:gosec // golden file in the test tree
			if err != nil {
				t.Fatalf("read golden: %v", err)
			}
			got := strings.ReplaceAll(buf.String(), "\r\n", "\n")
			expected := strings.ReplaceAll(string(want), "\r\n", "\n")
			if got != expected {
				t.Errorf("output mismatch\n got:\n%s\nwant:\n%s", got, expected)
			}
		})
	}
}

func TestExplainTraceFile(t *testing.T) {
	var buf bytes.Buffer
	if err := run([]string{"-trace", goldenTrace, "-sandbox", "1"}, &buf); err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.Contains(buf.String(), "sandbox 1 -> host ") {
		t.Errorf("unexpected output:\n%s", buf.String())
	}
}

func TestExplainUnknownSandbox(t *testing.T) {
	var buf bytes.Buffer
	err := run([]string{"-trace", goldenTrace, "-sandbox", "999"}, &buf)
	if !errors.Is(err, placement.ErrSandboxNotFound) {
		t.Fatalf("err = %v, want ErrSandboxNotFound", err)
	}
}
