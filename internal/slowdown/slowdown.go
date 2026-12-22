package slowdown

import "fmt"

// SlowdownTable maps stage types (compile, test, git) to slowdown factors.
// These are measured on the executor per stage type, never guessed.
type SlowdownTable map[string]int64

// DefaultSlowdownTable returns a default slowdown table.
func DefaultSlowdownTable() SlowdownTable {
	return SlowdownTable{
		"compile": 10,
		"test":    5,
		"git":     2,
	}
}

// Get returns the slowdown factor for the given stage.
func (s SlowdownTable) Get(stage string) (int64, bool) {
	val, ok := s[stage]
	return val, ok
}

// Set sets the slowdown factor for the given stage.
func (s SlowdownTable) Set(stage string, value int64) {
	s[stage] = value
}

// String returns a string representation of the slowdown table.
func (s SlowdownTable) String() string {
	keys := make([]string, 0, len(s))
	for k := range s {
		keys = append(keys, k)
	}
	return fmt.Sprintf("SlowdownTable{%v}", keys)
}
