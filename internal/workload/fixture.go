package workload

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Fixture is a tiny real Go git repository created in a temporary directory.
type Fixture struct {
	Dir       string
	RepoBytes int64
}

const fixtureModule = `module cambium.example/fixture

go 1.27.5
`

const fixtureValue = `package fixture

// Value is the fixture's stable answer.
func Value() int { return 42 }
`

const fixtureValueTest = `package fixture

import "testing"

func TestValue(t *testing.T) {
	if Value() != 42 {
		t.Fatalf("Value() = %d, want 42", Value())
	}
}
`

// CreateFixture initializes a small real Go repository with a commit and a
// passing go test. It never touches an existing checkout.
func CreateFixture(ctx context.Context, dir string) (Fixture, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return Fixture{}, fmt.Errorf("workload: create fixture dir: %w", err)
	}
	files := map[string]string{
		"go.mod":         fixtureModule,
		"value.go":       fixtureValue,
		"value_test.go":  fixtureValueTest,
		".gitignore":     "*.test\n",
		"doc/README.txt": "cambium workload fixture\n",
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return Fixture{}, fmt.Errorf("workload: create fixture file: %w", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			return Fixture{}, fmt.Errorf("workload: write fixture file: %w", err)
		}
	}
	if err := gitStep(ctx, dir, "init", "--quiet", "--initial-branch=main"); err != nil {
		return Fixture{}, err
	}
	if err := gitStep(ctx, dir, "add", "."); err != nil {
		return Fixture{}, err
	}
	if err := gitStep(ctx, dir,
		"-c", "user.name=cambium",
		"-c", "user.email=cambium@example.invalid",
		"-c", "commit.gpgsign=false",
		"commit", "--quiet", "-m", "fixture: initial commit"); err != nil {
		return Fixture{}, err
	}
	size, err := dirBytes(dir)
	if err != nil {
		return Fixture{}, err
	}
	return Fixture{Dir: dir, RepoBytes: size}, nil
}

// gitStep runs one git command in dir and wraps failures with its output.
func gitStep(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, gitBinary(), args...) //nolint:gosec // git binary and arguments are fixed fixture setup
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("workload: git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// dirBytes sums the size of every regular file under dir, including .git.
func dirBytes(dir string) (int64, error) {
	var total int64
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		total += info.Size()
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("workload: walk fixture: %w", err)
	}
	return total, nil
}

// Patch is a unified diff applied to a forked branch.
type Patch struct {
	ID   string `json:"id"`
	Diff string `json:"diff"`
}

// MakePatches returns n deterministic patches, each adding one passing Go test
// with a distinct test name.
func MakePatches(n int) []Patch {
	patches := make([]Patch, 0, n)
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("branch_%02d_test.go", i)
		testFn := fmt.Sprintf("TestBranch%02d", i)
		lines := []string{
			"package fixture",
			"",
			`import "testing"`,
			"",
			fmt.Sprintf("func %s(t *testing.T) {", testFn),
			"\tif Value() != 42 {",
			"\t\tt.Fatalf(\"Value() = %d, want 42\", Value())",
			"\t}",
			"}",
		}
		var diff strings.Builder
		fmt.Fprintf(&diff, "diff --git a/%s b/%s\n", name, name)
		diff.WriteString("new file mode 100644\n")
		diff.WriteString("--- /dev/null\n")
		fmt.Fprintf(&diff, "+++ b/%s\n", name)
		fmt.Fprintf(&diff, "@@ -0,0 +1,%d @@\n", len(lines))
		for _, l := range lines {
			diff.WriteString("+")
			diff.WriteString(l)
			diff.WriteString("\n")
		}
		patches = append(patches, Patch{ID: fmt.Sprintf("patch-%02d", i), Diff: diff.String()})
	}
	return patches
}
