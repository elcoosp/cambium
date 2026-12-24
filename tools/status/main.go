// Command status regenerates docs/status.json from the front matter of
// milestones/CB-*.md files.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type Row struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Status   string   `json:"status"`
	Gate     string   `json:"gate"`
	Deps     []string `json:"deps"`
	Evidence []string `json:"evidence"`
}

func parseFrontMatter(src string) map[string]string {
	out := map[string]string{}
	lines := strings.Split(src, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return out
	}
	key := ""
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "---" {
			break
		}
		if strings.HasPrefix(line, "  - ") {
			if key != "" {
				out[key] += "\x00" + strings.TrimSpace(strings.TrimPrefix(line, "  - "))
			}
			continue
		}
		if k, v, ok := strings.Cut(line, ":"); ok {
			key = strings.TrimSpace(k)
			out[key] = strings.TrimSpace(v)
		}
	}
	return out
}

func splitList(s string) []string {
	out := []string{}
	for _, item := range strings.Split(s, "\x00") {
		item = strings.TrimSpace(item)
		if item == "" || item == "[]" {
			continue
		}
		out = append(out, item)
	}
	return out
}

func main() {
	matches, err := filepath.Glob(filepath.Join("milestones", "CB-*.md"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	sort.Strings(matches)
	rows := make([]Row, 0, len(matches))
	for _, path := range matches {
		raw, err := os.ReadFile(filepath.Clean(path)) //nolint:gosec // path comes from the milestones glob above
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fm := parseFrontMatter(string(raw))
		rows = append(rows, Row{
			ID:       fm["id"],
			Title:    fm["title"],
			Status:   fm["status"],
			Gate:     fm["gate"],
			Deps:     splitList(fm["deps"]),
			Evidence: splitList(fm["evidence"]),
		})
	}
	doc := struct {
		Generated string `json:"generated_by"`
		Rows      []Row  `json:"rows"`
	}{
		Generated: "go run ./tools/status",
		Rows:      rows,
	}
	enc, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.WriteFile(filepath.Join("docs", "status.json"), append(enc, '\n'), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
