package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunIsDeterministicAndShowsAllActs(t *testing.T) {
	var first, second bytes.Buffer
	if err := run(&first); err != nil {
		t.Fatalf("first run: %v", err)
	}
	if err := run(&second); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if first.String() != second.String() {
		t.Fatal("demo output differs between runs")
	}
	out := first.String()
	for _, want := range []string{
		"== 1. Fork tree ==",
		"== 2. Live placement ==",
		"== 3. Explain trace ==",
		"== 4. Real layer store and executor ==",
		"chosen reason: transfer=",
		"candidates:",
		"layerstore:",
		"executor:",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("demo output missing %q", want)
		}
	}
}
