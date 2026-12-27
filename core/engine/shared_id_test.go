package engine

import (
	"testing"

	"github.com/iRavenIO/preen/core/apps"
)

func TestSharedID(t *testing.T) {
	all := []apps.App{
		{Path: "/Applications/Foo.app", BundleID: "com.acme.foo", NestedIDs: []string{"com.acme.foo.helper"}},
		{Path: "/Applications/Suite.app", BundleID: "com.acme.suite", NestedIDs: []string{"COM.acme.Foo"}},
	}
	for _, c := range []struct {
		path, id string
		want     bool
	}{
		{"/Applications/Foo.app", "com.acme.foo", true},
		{"/Applications/Foo.app", "com.acme.foo.helper", false},
		{"/Applications/Suite.app", "com.acme.suite", false},
		{"/Applications/Foo.app", "", false},
	} {
		if got := sharedID(all, c.path, c.id); got != c.want {
			t.Errorf("%s %q: %v", c.path, c.id, got)
		}
	}
}
