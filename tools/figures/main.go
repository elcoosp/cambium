// Command figures regenerates figures and the losing-region report from the
// sweep summary JSON.
package main

import (
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/elcoosp/cambium/internal/eval"
)

func main() {
	summaryPath := flag.String("summary", "bench/sweep-summary.json", "summary JSON")
	outDir := flag.String("out", "docs/figures", "figures output directory")
	flag.Parse()

	summary, err := eval.ReadSummary(*summaryPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.MkdirAll(*outDir, 0o750); err != nil { //nolint:gosec // repo path
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := writeSVG(*outDir+"/sweep-total.svg", summary); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := writeLosingRegions(*outDir+"/losing-regions.md", summary); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("figures regenerated")
}

// writeSVG draws mean total cost vs fan-out for depth 2, slow link, 64 MiB cache.
func writeSVG(path string, summary []eval.Summary) error {
	const (
		width, height = 720, 400
		left, bottom  = 60, 340
		plotW, plotH  = 620, 280
	)
	policies := map[string]bool{}
	var maxY float64
	for _, s := range summary {
		if s.Depth == 2 && s.Link == 10_000_000 && s.Cache == 64<<20 {
			policies[s.Policy] = true
			if s.MeanNs > maxY {
				maxY = s.MeanNs
			}
		}
	}
	if maxY <= 0 {
		maxY = 1
	}
	names := make([]string, 0, len(policies))
	for n := range policies {
		names = append(names, n)
	}
	sort.Strings(names)
	colors := []string{"#2563eb", "#dc2626", "#16a34a", "#9333ea", "#ea580c"}
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d">`, width, height, width, height)
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="#ffffff"/>`, width, height)
	fmt.Fprintf(&b, `<text x="20" y="24" font-family="sans-serif" font-size="14">Mean total cost (ns) vs fan-out, depth 2, 10 MB/s link, 64 MiB cache</text>`)
	fmt.Fprintf(&b, `<line x1="%d" y1="%d" x2="%d" y2="%d" stroke="#111"/>`, left, bottom, left+plotW, bottom)
	fmt.Fprintf(&b, `<line x1="%d" y1="%d" x2="%d" y2="%d" stroke="#111"/>`, left, bottom, left, bottom-plotH)
	for pi, name := range names {
		pts := []string{}
		for _, s := range summary {
			if s.Policy != name || s.Depth != 2 || s.Link != 10_000_000 || s.Cache != 64<<20 {
				continue
			}
			x := left + float64(s.Fanout)/64*plotW
			y := bottom - (s.MeanNs/maxY)*plotH
			pts = append(pts, fmt.Sprintf("%.1f,%.1f", x, y))
		}
		if len(pts) == 0 {
			continue
		}
		color := colors[pi%len(colors)]
		fmt.Fprintf(&b, `<polyline fill="none" stroke="%s" stroke-width="2" points="%s"/>`, color, strings.Join(pts, " "))
		fmt.Fprintf(&b, `<text x="%d" y="%d" fill="%s" font-family="sans-serif" font-size="12">%s</text>`, left+plotW-120, 50+pi*16, color, name)
	}
	fmt.Fprintf(&b, `<text x="%d" y="%d" font-family="sans-serif" font-size="11">fan-out 2..16</text>`, left+plotW-100, bottom+18)
	fmt.Fprintf(&b, `<text x="8" y="%d" font-family="sans-serif" font-size="11">%.2g</text>`, bottom-plotH+10, maxY)
	b.WriteString(`</svg>`)
	return os.WriteFile(path, []byte(b.String()), 0o600)
}

func writeLosingRegions(path string, summary []eval.Summary) error {
	var b strings.Builder
	b.WriteString("# Where Cambium loses (generated from bench/sweep-summary.json)\n\n")
	b.WriteString("| fan-out | depth | link (B/s) | cache (B) | Cambium mean ns | best baseline | baseline mean ns | loses by |\n")
	b.WriteString("|---:|---:|---:|---:|---:|---|---:|---:|\n")
	count := 0
	for _, s := range summary {
		if s.LosesTo == "" {
			continue
		}
		count++
		fmt.Fprintf(&b, "| %d | %d | %d | %d | %.0f | %s | %.0f | %.1f%% |\n",
			s.Fanout, s.Depth, s.Link, s.Cache, s.MeanNs, s.LosesTo, s.MeanNs/(1+s.LosesByPct/100), s.LosesByPct)
	}
	if count == 0 {
		b.WriteString("\nNo losing config was detected in this sweep.\n")
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}
