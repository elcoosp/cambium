// Command apidocs renders docs/API.md from the godoc of the public
// pkg/cambium/v1 packages.
//
// Output is deterministic: packages are emitted in a fixed order and each
// section is the verbatim output of `go doc -all` for that package.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

const modulePath = "github.com/elcoosp/cambium"

// publicPackages is the order in which packages appear in docs/API.md.
var publicPackages = []string{"model", "placement", "eviction", "trace"}

func main() {
	out := flag.String("out", filepath.Join("docs", "API.md"), "output file, or - for stdout")
	check := flag.Bool("check", false, "verify that the output file is up to date and fail otherwise")
	flag.Parse()

	doc, err := generate()
	if err != nil {
		fmt.Fprintln(os.Stderr, "apidocs:", err)
		os.Exit(1)
	}

	if *check {
		existing, err := os.ReadFile(*out) //nolint:gosec // repo-relative output path
		if err != nil {
			fmt.Fprintln(os.Stderr, "apidocs:", err)
			os.Exit(1)
		}
		if !bytes.Equal(existing, doc) {
			fmt.Fprintf(os.Stderr, "apidocs: %s is out of date; run `go run ./tools/apidocs`\n", *out)
			os.Exit(1)
		}
		return
	}

	if *out == "-" {
		_, _ = os.Stdout.Write(doc)
		return
	}
	if err := os.WriteFile(*out, doc, 0o644); err != nil { //nolint:gosec // repo-relative output path
		fmt.Fprintln(os.Stderr, "apidocs:", err)
		os.Exit(1)
	}
}

func generate() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString("# Cambium v1 API reference\n\n")
	buf.WriteString("Generated from `go doc -all` by `go run ./tools/apidocs`. Do not edit by hand.\n\n")
	buf.WriteString("The rendered godoc for these packages is also published at\n")
	buf.WriteString("https://pkg.go.dev/" + modulePath + "/pkg/cambium/v1\n\n")
	buf.WriteString("| Package | Import path |\n|---|---|\n")
	for _, pkg := range publicPackages {
		fmt.Fprintf(&buf, "| `%s` | `%s/pkg/cambium/v1/%s` |\n", pkg, modulePath, pkg)
	}
	buf.WriteString("\n")

	for _, pkg := range publicPackages {
		importPath := modulePath + "/pkg/cambium/v1/" + pkg
		cmd := exec.Command("go", "doc", "-all", importPath) //nolint:gosec // importPath is built from the fixed publicPackages list
		cmd.Stderr = os.Stderr
		raw, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("go doc %s: %w", importPath, err)
		}
		fmt.Fprintf(&buf, "## package %s\n\n```text\n", pkg)
		buf.Write(bytes.TrimRight(raw, "\n"))
		buf.WriteString("\n```\n\n")
	}
	return buf.Bytes(), nil
}
