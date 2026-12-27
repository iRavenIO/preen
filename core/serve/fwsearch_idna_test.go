package serve

import (
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/firewall"
)

func TestSearchQueryOutsideASCII(t *testing.T) {
	for q, ok := range map[string]bool{"büch": true, "é": true, "a b": false, "é*": false, "a\u200db": true, "\xff": false} {
		if (searchQueryCheck(&q) == "") != ok {
			t.Errorf("%q: %q", q, searchQueryCheck(&q))
		}
	}
}

func TestSearchTextHasOneForm(t *testing.T) {
	for in, want := range map[string]string{"Bu\u0308ch": "b\u00fcch", "a\u200cb\u200d": "ab"} {
		if got := searchText(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// A Persian name with a joiner is found with it and without it.
func TestSearchFindsANameWithAJoiner(t *testing.T) {
	const word = "\u0645\u06cc\u200c\u062e\u0648\u0627\u0647\u0645"
	r, err := firewall.ParseListFileDetail(strings.NewReader(word + ".example\n"))
	if err != nil || len(r.Names) != 1 {
		t.Fatalf("%v %v", r.Names, err)
	}
	for _, q := range []string{word, strings.ReplaceAll(word, "\u200c", "")} {
		if searchQueryCheck(&q) != "" || !strings.Contains(searchText(firewall.ReadableName(r.Names[0])), searchText(q)) {
			t.Errorf("%q does not find %q", q, r.Names[0])
		}
	}
}
