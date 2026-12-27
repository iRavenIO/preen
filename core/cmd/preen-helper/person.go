package main

import "github.com/iRavenIO/preen/core/root"

// personFor makes the person of a peer from its user id: a call of
// root.FromPeer and nothing else.
func personFor(uid uint32) (root.Person, error) { return root.FromPeer(uid) }
