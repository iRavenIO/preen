//go:build preentest

package paths

import "testing"

// The profile folders of Edge, Brave and Arc are protected as Chrome's is.
func TestBrowserFoldersProtected(t *testing.T) {
	t.Cleanup(SetRootForTest(t.TempDir()))
	c, err := NewChecker()
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"Google/Chrome", "Microsoft Edge", "BraveSoftware/Brave-Browser", "Arc"} {
		base := c.plain + "/Library/Application Support/" + dir
		for _, p := range []string{base, base + "/Default/Login Data", base + "/Default"} {
			if c.Check(p).Allowed {
				t.Errorf("%s is allowed", p)
			}
		}
	}
	if c.Check(c.plain + "/Library/Application Support/BraveSoftware").Allowed {
		t.Error("the folder that holds Brave's is allowed")
	}
}
