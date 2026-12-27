package engine

import (
	"context"

	"github.com/iRavenIO/preen/core/memory"
)

var reopenApp = memory.ReopenApp

// OpenOwed opens the apps that an earlier clean quit and never opened again,
// each at most once, and returns their names. As root it opens nothing.
func (e *Engine) OpenOwed(ctx context.Context) []string {
	if isRoot() || e.execOwners == nil {
		return nil
	}
	list, err := e.owed.Take(e.now(), func(id string) (bool, error) {
		on, _, err := e.execOwners([]string{id})
		return on, err
	})
	if err != nil {
		return nil
	}
	var names []string
	for _, x := range list {
		if reopenApp(ctx, x.BundlePath, x.BundleID) == nil {
			names = append(names, x.Name)
		}
	}
	return names
}

// Owe notes a reopen before an app is quit.
func (e *Engine) Owe(name, bundlePath, bundleID string) error {
	return e.owed.Add(name, bundlePath, bundleID, e.now())
}

// Settle takes the note of a reopen out.
func (e *Engine) Settle(bundlePath, bundleID string) error {
	return e.owed.Done(bundlePath, bundleID)
}
