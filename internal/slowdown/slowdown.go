// Package slowdown implements the slowdown component.
package slowdown

import (
	"fmt"
	"sort"
	"strings"
)

// Table maps stage types (compile, test, git) to slowdown factors.
// These are measured on the executor per stage type, never guessed.
type Table map[string]int64

// DefaultTable returns a default slowdown table.
func DefaultTable() Table {
	return Table{
		"compile": 10,
		"test":    5,
		"git":     2,
	}
}

// Get returns the slowdown factor for the given stage.
func (s Table) Get(stage string) (int64, bool) {
	val, ok := s[stage]
	return val, ok
}

// Set sets the slowdown factor for the given stage.
func (s Table) Set(stage string, value int64) {
	s[stage] = value
}

// String returns a string representation of the slowdown table.
func (s Table) String() string {
	keys := make([]string, 0, len(s))
	for k := range s {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, s[k]))
	}
	return "Table{" + strings.Join(parts, ", ") + "}"
}
