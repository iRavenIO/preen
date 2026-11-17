//go:build !preentest

package serve

import "gitlab.com/koushamad/preen/core/startup"

// findStartup finds a startup list by its id.
func findStartup(id string) (*startup.Snapshot, bool) { return startup.Find(id) }
