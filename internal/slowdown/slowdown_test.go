package slowdown

import (
	"testing"

	googoleak "go.uber.org/goleak"
)

func TestMain(m *testing.M) { googoleak.VerifyTestMain(m) }

func TestTableGetSetAndDeterministicString(t *testing.T) {
	tab := DefaultTable()
	v, ok := tab.Get("compile")
	if !ok || v != 10 {
		t.Fatalf("Get(compile) = %d, %v", v, ok)
	}
	if _, ok := tab.Get("unknown"); ok {
		t.Fatal("Get(unknown) should miss")
	}
	tab.Set("git", 7)
	if got := tab.String(); got != "Table{compile=10, git=7, test=5}" {
		t.Fatalf("String() = %q", got)
	}
	empty := Table{}
	if empty.String() != "Table{}" {
		t.Fatalf("empty String() = %q", empty.String())
	}
}
