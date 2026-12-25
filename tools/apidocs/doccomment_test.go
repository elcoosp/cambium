package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// TestExportedSymbolsHaveDocComments fails when an exported identifier in
// pkg/cambium/v1 has no godoc comment, or when a package lacks a package doc.
func TestExportedSymbolsHaveDocComments(t *testing.T) {
	root := repoRoot(t)
	apiRoot := filepath.Join(root, "pkg", "cambium", "v1")
	entries, err := os.ReadDir(apiRoot)
	if err != nil {
		t.Fatalf("read %s: %v", apiRoot, err)
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, filepath.Join(apiRoot, e.Name()))
		}
	}
	sort.Strings(dirs)
	if len(dirs) == 0 {
		t.Fatalf("no packages found under %s", apiRoot)
	}

	var missing []string
	for _, dir := range dirs {
		pkgName := filepath.Base(dir)
		fset := token.NewFileSet()
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatalf("glob %s: %v", dir, err)
		}
		packageDoc := false
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			parsed, err := parser.ParseFile(fset, file, nil, parser.ParseComments)
			if err != nil {
				t.Fatalf("parse %s: %v", file, err)
			}
			if parsed.Doc != nil && strings.TrimSpace(parsed.Doc.Text()) != "" {
				packageDoc = true
			}
			ast.Inspect(parsed, func(n ast.Node) bool {
				switch decl := n.(type) {
				case *ast.FuncDecl:
					if !decl.Name.IsExported() {
						return true
					}
					if !exportedReceiver(decl.Recv) {
						return true
					}
					if decl.Doc == nil || strings.TrimSpace(decl.Doc.Text()) == "" {
						missing = append(missing, pkgName+":"+funcSymbol(decl))
					}
				case *ast.GenDecl:
					switch decl.Tok {
					case token.TYPE:
						for _, spec := range decl.Specs {
							ts, ok := spec.(*ast.TypeSpec)
							if !ok || !ts.Name.IsExported() {
								continue
							}
							if !hasDoc(decl.Doc, ts.Doc) {
								missing = append(missing, pkgName+":"+ts.Name.Name)
							}
						}
					case token.CONST, token.VAR:
						for _, spec := range decl.Specs {
							vs, ok := spec.(*ast.ValueSpec)
							if !ok {
								continue
							}
							for _, name := range vs.Names {
								if !name.IsExported() {
									continue
								}
								if !hasDoc(decl.Doc, vs.Doc) {
									missing = append(missing, pkgName+":"+name.Name)
								}
							}
						}
					}
				}
				return true
			})
		}
		if !packageDoc {
			missing = append(missing, pkgName+": package "+pkgName)
		}
	}

	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("exported symbols without doc comments (%d):\n  %s", len(missing), strings.Join(missing, "\n  "))
	}
}

func hasDoc(group, spec *ast.CommentGroup) bool {
	for _, c := range []*ast.CommentGroup{group, spec} {
		if c != nil && strings.TrimSpace(c.Text()) != "" {
			return true
		}
	}
	return false
}

func exportedReceiver(recv *ast.FieldList) bool {
	if recv == nil || len(recv.List) == 0 {
		return true
	}
	expr := recv.List[0].Type
	for {
		switch t := expr.(type) {
		case *ast.StarExpr:
			expr = t.X
		case *ast.IndexExpr:
			expr = t.X
		case *ast.Ident:
			return t.IsExported()
		default:
			return false
		}
	}
}

func funcSymbol(decl *ast.FuncDecl) string {
	if decl.Recv == nil || len(decl.Recv.List) == 0 {
		return decl.Name.Name
	}
	expr := decl.Recv.List[0].Type
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	if ident, ok := expr.(*ast.Ident); ok {
		return ident.Name + "." + decl.Name.Name
	}
	return decl.Name.Name
}

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(file)))
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("go.mod not found at %s: %v", root, err)
	}
	return root
}
