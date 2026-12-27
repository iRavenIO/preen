package startup

import (
	"os"
	"strings"
	"testing"
)

// Nothing sets the lock managed yet: in the source of the package, outside its
// tests, the name stands only in its declaration and in the order of the locks.
// It is never assigned, appended or compared anywhere else.
func TestNothingSetsTheManagedLock(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	decl := 0
	for _, e := range entries {
		n := e.Name()
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		src, err := os.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			if !strings.Contains(line, "ReasonManaged") || strings.HasPrefix(strings.TrimSpace(line), "//") {
				continue
			}
			switch {
			case n == "startup.go" && strings.Contains(line, `ReasonManaged = "managed"`):
				decl++
			case n == "startup.go" && strings.Contains(line, "ReasonThisSession, ReasonManaged,"):
			default:
				t.Errorf("%s:%d uses ReasonManaged: %s", n, i+1, strings.TrimSpace(line))
			}
		}
	}
	if decl != 1 {
		t.Errorf("ReasonManaged is declared %d times", decl)
	}
}
