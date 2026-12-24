package slowdown

import (
	"bytes"
	"testing"
)

func FuzzLoadDocument(f *testing.F) {
	doc := Document{
		Version:   DocumentVersion,
		Commit:    "abcdef0",
		GoVersion: "go1.27.5",
		Hardware:  "test-host",
		Table:     Table{"compile": 200, "test": 150, "git": 120},
	}
	var buf bytes.Buffer
	if err := SaveDocument(&buf, doc); err == nil {
		f.Add(buf.Bytes())
	}
	f.Add([]byte(`{"version":1}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`not json`))
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := LoadDocument(bytes.NewReader(data))
		if err != nil {
			return
		}
		if err := d.Validate(); err != nil {
			t.Fatalf("accepted document fails validation: %v", err)
		}
		var out bytes.Buffer
		if err := SaveDocument(&out, d); err != nil {
			t.Fatalf("accepted document fails to save: %v", err)
		}
	})
}
