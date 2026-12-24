package workload

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	googoleak "go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	googoleak.VerifyTestMain(m)
}

func TestDriverThirtyTwoBranchesJournaled(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	fixture, err := CreateFixture(ctx, filepath.Join(t.TempDir(), "fixture"))
	if err != nil {
		t.Fatalf("CreateFixture: %v", err)
	}
	var journal bytes.Buffer
	d := Driver{
		RepoPath:    fixture.Dir,
		Patches:     MakePatches(32),
		Concurrency: 8,
		WorkDir:     filepath.Join(t.TempDir(), "work"),
	}
	jobs, err := d.Run(ctx, &journal)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(jobs) != 32 {
		t.Fatalf("got %d jobs, want 32", len(jobs))
	}
	passed := 0
	for i, j := range jobs {
		if j.Index != i || j.Branch != "branch-"+pad3(i) {
			t.Fatalf("job %d has index %d branch %q", i, j.Index, j.Branch)
		}
		if j.Error != "" {
			t.Fatalf("job %d error: %s", i, j.Error)
		}
		if !j.Passed || j.ExitCode != 0 {
			t.Fatalf("job %d did not pass: %+v", i, j)
		}
		if j.DurationNs <= 0 || j.TestNs <= 0 || j.ForkNs <= 0 {
			t.Fatalf("job %d missing timings: %+v", i, j)
		}
		if !strings.Contains(j.Output, "ok") {
			t.Fatalf("job %d output missing ok: %q", i, j.Output)
		}
		passed++
	}
	if passed != 32 {
		t.Fatalf("passed = %d, want 32", passed)
	}
	// Journal is NDJSON, one decodable object per finished branch.
	lines := strings.Split(strings.TrimSpace(journal.String()), "\n")
	if len(lines) != 32 {
		t.Fatalf("journal has %d lines, want 32", len(lines))
	}
	seen := map[int]bool{}
	for _, line := range lines {
		var j Job
		if err := json.Unmarshal([]byte(line), &j); err != nil {
			t.Fatalf("journal line is not JSON: %v: %q", err, line)
		}
		seen[j.Index] = true
	}
	if len(seen) != 32 {
		t.Fatalf("journal has %d distinct indexes, want 32", len(seen))
	}
	// The source repository must remain untouched.
	out, err := runCmd(ctx, fixture.Dir, gitBinary(), "status", "--porcelain")
	if err != nil {
		t.Fatalf("git status: %v", err)
	}
	if strings.TrimSpace(string(out)) != "" {
		t.Fatalf("fixture repo mutated: %q", out)
	}
}

func TestDriverRecordsFailingPatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	fixture, err := CreateFixture(ctx, filepath.Join(t.TempDir(), "fixture"))
	if err != nil {
		t.Fatalf("CreateFixture: %v", err)
	}
	diff := "diff --git a/fail_test.go b/fail_test.go\n" +
		"new file mode 100644\n" +
		"--- /dev/null\n" +
		"+++ b/fail_test.go\n" +
		"@@ -0,0 +1,7 @@\n" +
		"+package fixture\n" +
		"+\n" +
		"+import \"testing\"\n" +
		"+\n" +
		"+func TestFail(t *testing.T) {\n" +
		"+\tt.Fatal(\"boom\")\n" +
		"+}\n"
	d := Driver{
		RepoPath:    fixture.Dir,
		Patches:     []Patch{{ID: "bad", Diff: diff}},
		Concurrency: 1,
		WorkDir:     filepath.Join(t.TempDir(), "work"),
	}
	jobs, err := d.Run(ctx, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(jobs) != 1 {
		t.Fatalf("got %d jobs, want 1", len(jobs))
	}
	if jobs[0].Passed || jobs[0].ExitCode == 0 {
		t.Fatalf("failing test reported as passing: %+v", jobs[0])
	}
	if !strings.Contains(jobs[0].Output, "boom") {
		t.Fatalf("output missing failure detail: %q", jobs[0].Output)
	}
}

func TestDriverCancellation(t *testing.T) {
	ctx := context.Background()
	fixture, err := CreateFixture(ctx, filepath.Join(t.TempDir(), "fixture"))
	if err != nil {
		t.Fatalf("CreateFixture: %v", err)
	}
	slow := "package fixture\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestSlow(t *testing.T) { time.Sleep(5 * time.Second) }\n"
	if err := os.WriteFile(filepath.Join(fixture.Dir, "slow_test.go"), []byte(slow), 0o600); err != nil {
		t.Fatalf("write slow test: %v", err)
	}
	if err := gitStep(ctx, fixture.Dir, "add", "slow_test.go"); err != nil {
		t.Fatalf("git add: %v", err)
	}
	if err := gitStep(ctx, fixture.Dir,
		"-c", "user.name=cambium", "-c", "user.email=cambium@example.invalid",
		"-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "slow"); err != nil {
		t.Fatalf("git commit: %v", err)
	}
	runCtx, cancel := context.WithTimeout(ctx, 700*time.Millisecond)
	defer cancel()
	d := Driver{
		RepoPath:    fixture.Dir,
		Patches:     MakePatches(2),
		Concurrency: 2,
		WorkDir:     filepath.Join(t.TempDir(), "work"),
	}
	start := time.Now()
	_, err = d.Run(runCtx, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("cancellation took %v", elapsed)
	}
}

func pad3(i int) string {
	return fmt.Sprintf("%03d", i)
}
