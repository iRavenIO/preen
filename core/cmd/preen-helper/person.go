package main

import (
	"errors"

	"gitlab.com/koushamad/preen/core/root"
)

// personFor makes the person of a peer from its user id, with the same checks
// as root.FromSudo (a user id of 501 or more, in the user database, a home
// directly under /Users that is a folder of that user). core/root has no such
// constructor yet: a Person has no exported fields, so this program cannot
// build one itself. When root.FromPeer(uid) exists, this function is its call
// and nothing else. Until then every request that needs a person is refused
// as no-person.
func personFor(uid uint32) (root.Person, error) {
	return root.Person{}, errors.New("core/root has no constructor of a person from a peer yet")
}
