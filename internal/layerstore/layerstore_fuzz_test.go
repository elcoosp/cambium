package layerstore

import (
	"encoding/hex"
	"strings"
	"testing"
)

func FuzzParseDigest(f *testing.F) {
	valid := strings.Repeat("a", 64)
	f.Add(valid)
	f.Add(strings.Repeat("A", 64))
	f.Add(strings.Repeat("z", 64))
	f.Add("../objects/" + strings.Repeat("a", 54))
	f.Add("")
	f.Fuzz(func(t *testing.T, s string) {
		id, err := ParseDigest(s)
		if err != nil {
			return
		}
		if len(s) != 64 || strings.ToLower(s) != s {
			t.Fatalf("accepted non-canonical digest %q", s)
		}
		if got := hex.EncodeToString(id[:]); got != s {
			t.Fatalf("round trip = %q, want %q", got, s)
		}
	})
}
