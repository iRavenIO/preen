//go:build preentest

package root

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The helper's person. It is made from the peer's user id alone: the tests
// below run with SUDO_UID, SUDO_USER and the audit user id unset or wrong, and
// the person is still made, or still refused for the reason of the user id.
func peerWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	t.Cleanup(SetSudoUIDForTest("", false))
	t.Cleanup(SetSudoUserForTest("", false))
	t.Cleanup(SetAuditUIDForTest(0, false))
	t.Cleanup(SetPersonLookupForTest(func(u uint32) (UserEntry, error) {
		return UserEntry{UID: u, GID: w.gid, Name: "person", Home: personHome}, nil
	}))
	return w
}

func TestFromPeerMakesTheCheckedPerson(t *testing.T) {
	w := peerWorld(t)
	p, err := FromPeer(w.uid)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Valid() || p.UID() != w.uid || p.GID() != w.gid || p.Name() != "person" || p.Home() != personHome || p.Source() != SourceHelper {
		t.Errorf("person %+v", p)
	}
	// What sudo says is not read: another SUDO_UID changes nothing.
	t.Cleanup(SetSudoUIDForTest("9999", true))
	t.Cleanup(SetAuditUIDForTest(9999, true))
	t.Cleanup(SetSudoUserForTest("someone", true))
	q, err := FromPeer(w.uid)
	if err != nil || q.UID() != w.uid || q.Source() != SourceHelper {
		t.Errorf("with the sudo variables set: %+v %v", q, err)
	}
	// The person works for the mover and the admin check like a sudo person.
	if _, err := NewMoverFor(&faultStore{}, p); err != nil {
		t.Errorf("mover: %v", err)
	}
	t.Cleanup(SetAdminForTest(func(uid uint32) (bool, error) { return uid == p.UID(), nil }))
	if ok, err := IsAdmin(p); !ok || err != nil {
		t.Errorf("admin: %v %v", ok, err)
	}
}

// Mutation caught: the peer's user id is trusted without the checks of the user
// database or the home folder, or the helper is let run as a person it is not.
func TestFromPeerRefusesWhatIsNotAPerson(t *testing.T) {
	cases := map[string]struct {
		uid   func(w *world) uint32
		setup func(t *testing.T, w *world)
	}{
		"root":       {uid: func(*world) uint32 { return 0 }},
		"just below": {uid: func(*world) uint32 { return 500 }},
		"system":     {uid: func(*world) uint32 { return 200 }},
		"unknown to the user database": {setup: func(t *testing.T, w *world) {
			t.Cleanup(SetPersonLookupForTest(func(uint32) (UserEntry, error) { return UserEntry{}, errors.New("no such user") }))
		}},
		"database answers for another user": {setup: func(t *testing.T, w *world) {
			t.Cleanup(SetPersonLookupForTest(func(u uint32) (UserEntry, error) { return UserEntry{UID: u + 1, Home: personHome}, nil }))
		}},
		"home outside /Users": {setup: func(t *testing.T, w *world) {
			t.Cleanup(SetPersonLookupForTest(func(u uint32) (UserEntry, error) { return UserEntry{UID: u, GID: w.gid, Home: "/tmp/person"}, nil }))
		}},
		"home not clean": {setup: func(t *testing.T, w *world) {
			t.Cleanup(SetPersonLookupForTest(func(u uint32) (UserEntry, error) {
				return UserEntry{UID: u, GID: w.gid, Home: "/Users/../Users/person"}, nil
			}))
		}},
		"home is a link": {setup: func(t *testing.T, w *world) {
			os.Remove(filepath.Join(w.home, ".Trash"))
			os.Remove(w.home)
			os.Symlink(w.eng, w.home)
		}},
		"home owned by another user": {
			uid: func(w *world) uint32 { return w.uid + 1 },
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := peerWorld(t)
			uid := w.uid
			if c.uid != nil {
				uid = c.uid(w)
			}
			if c.setup != nil {
				c.setup(t, w)
			}
			p, err := FromPeer(uid)
			if !errors.Is(err, ErrNoPerson) || p.Valid() || p.UID() != 0 {
				t.Errorf("person %+v, err %v", p, err)
			}
		})
	}
}

func TestFromPeerNeedsRoot(t *testing.T) {
	w := peerWorld(t)
	t.Cleanup(SetEffectiveUIDForTest(501))
	p, err := FromPeer(w.uid)
	if !errors.Is(err, ErrNeedsRoot) || p.Valid() {
		t.Errorf("person %+v, err %v", p, err)
	}
}

// free for the helper's person: nothing is read from SUDO_UID.
func TestFreeForTheHelpersPerson(t *testing.T) {
	w := peerWorld(t)
	ran := 0
	freeWorld(t, w, &ran)
	p, err := FromPeer(w.uid)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// Free, as the command line has it, finds no person here.
	if res, _ := Free(ctx, w.log, Options{}); res.State != StateRefused || res.Reason != ReasonNoPerson || ran != 0 {
		t.Errorf("sudo path: %+v ran %d", res, ran)
	}
	w.log.lines = nil
	res, err := FreeFor(ctx, w.log, p, Options{})
	if err != nil || res.State != StateDone || res.Free == nil || ran != 1 || res.Person != w.uid {
		t.Fatalf("res %+v err %v ran %d", res, err, ran)
	}
	if got := w.log.states(); got != "free:asked,free:done" {
		t.Errorf("lines = %s", got)
	}
	for _, l := range w.log.lines {
		if l.Person != w.uid {
			t.Errorf("a line for person %d: %+v", l.Person, l)
		}
	}
	// A person nobody made is refused and nothing runs.
	ran = 0
	res, _ = FreeFor(ctx, w.log, Person{}, Options{})
	if res.State != StateRefused || res.Reason != ReasonNoPerson || ran != 0 {
		t.Errorf("hand-made person: %+v ran %d", res, ran)
	}
	// Not root: refused.
	t.Cleanup(SetEffectiveUIDForTest(501))
	res, _ = FreeFor(ctx, w.log, p, Options{})
	if res.State != StateRefused || res.Reason != ReasonNeedsRoot || ran != 0 {
		t.Errorf("not root: %+v ran %d", res, ran)
	}
	// A dry run acts on nothing and needs no log.
	res, err = FreeFor(ctx, nil, p, Options{DryRun: true})
	if err != nil || res.State != StateWould || ran != 0 {
		t.Errorf("dry run: %+v %v ran %d", res, err, ran)
	}
}
