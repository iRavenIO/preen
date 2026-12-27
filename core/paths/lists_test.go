package paths

import "testing"

func TestProtectedReturnsCopies(t *testing.T) {
	sub, root := Protected()
	if len(sub) != len(subtreeProtected) || len(root) != len(rootProtected) {
		t.Fatalf("lengths %d, %d differ from the lists", len(sub), len(root))
	}
	sub[0], root[0] = "changed", "changed"
	if subtreeProtected[0] == "changed" || rootProtected[0] == "changed" {
		t.Fatal("Protected returned the lists themselves")
	}
}
