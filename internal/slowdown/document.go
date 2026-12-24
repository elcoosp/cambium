package slowdown

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
)

// FactorScale is the fixed-point scale for measured slowdown factors:
// 100 means 1.00x (no slowdown), 150 means 1.50x.
const FactorScale = 100

// DocumentVersion is the only calibration document version accepted.
const DocumentVersion = 1

// Document is a versioned slowdown table with the provenance required to
// reproduce it.
type Document struct {
	Version   int    `json:"version"`
	Commit    string `json:"commit"`
	GoVersion string `json:"go"`
	Hardware  string `json:"hardware"`
	Cmd       string `json:"cmd"`
	RawPath   string `json:"raw_path"`
	Table     Table  `json:"stages"`
}

// Factor returns the measured slowdown factor (1.0 = no slowdown) for stage.
func (s Table) Factor(stage string) (float64, bool) {
	v, ok := s[stage]
	if !ok {
		return 0, false
	}
	return float64(v) / FactorScale, true
}

// FromFactors converts measured factors into a fixed-point Table, rounding to
// the nearest hundredth and clamping non-positive values to 1.
func FromFactors(factors map[string]float64) Table {
	out := make(Table, len(factors))
	for stage, f := range factors {
		if math.IsNaN(f) || f < 1 {
			f = 1
		}
		out[stage] = int64(math.Round(f * FactorScale))
	}
	return out
}

// SaveDocument writes a calibration document as indented JSON with a newline.
func SaveDocument(w io.Writer, doc Document) error {
	if doc.Version == 0 {
		doc.Version = DocumentVersion
	}
	if err := doc.Validate(); err != nil {
		return err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return fmt.Errorf("slowdown: encode document: %w", err)
	}
	_, err := w.Write(buf.Bytes())
	if err != nil {
		return fmt.Errorf("slowdown: write document: %w", err)
	}
	return nil
}

// LoadDocument decodes and validates a calibration document, rejecting
// unknown fields and missing stages.
func LoadDocument(r io.Reader) (Document, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	var doc Document
	if err := dec.Decode(&doc); err != nil {
		return Document{}, fmt.Errorf("slowdown: decode document: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return Document{}, errors.New("slowdown: trailing data after document")
		}
		return Document{}, fmt.Errorf("slowdown: trailing data: %w", err)
	}
	if err := doc.Validate(); err != nil {
		return Document{}, err
	}
	return doc, nil
}

// Validate checks version, provenance and required measured stages.
func (d Document) Validate() error {
	if d.Version != DocumentVersion {
		return fmt.Errorf("slowdown: unsupported document version %d", d.Version)
	}
	if d.Commit == "" || d.Hardware == "" || d.GoVersion == "" {
		return errors.New("slowdown: document missing commit, go version or hardware")
	}
	required := []string{"compile", "test", "git"}
	for _, stage := range required {
		v, ok := d.Table[stage]
		if !ok {
			return fmt.Errorf("slowdown: table missing stage %q", stage)
		}
		if v < FactorScale {
			return fmt.Errorf("slowdown: stage %q factor %d below 1.0x", stage, v)
		}
	}
	return nil
}

// SortedStages returns the table's stage names in deterministic order.
func (s Table) SortedStages() []string {
	keys := make([]string, 0, len(s))
	for k := range s {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
