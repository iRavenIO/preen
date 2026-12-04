package scan

import (
	"os"
	"os/user"
	"strconv"
	"sync"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/codesig"
	"gitlab.com/koushamad/preen/core/procs"
)

// Proc is one running process, as the scan needs it.
type Proc struct {
	PID      int
	PPID     int
	UID      uint32
	User     string
	Exe      string
	BundleID string
}

// ProcessSource lists the running processes. unreadable counts the ones whose
// program could not be read.
type ProcessSource func() (list []Proc, unreadable int, err error)

// Sig is what the scan keeps of a signature.
type Sig struct {
	Kind     codesig.Kind
	Team     string
	CDHash   string
	Valid    bool
	Identity string
}

// Signer reads the signature of a program, or of a whole bundle.
type Signer func(path string, bundle bool) (Sig, error)

// realSigner reads signatures with the codesig package. A new Checker is made
// for each batch, as that package bounds the reads of one Checker.
func realSigner() Signer {
	var mu sync.Mutex
	c := codesig.New()
	n := 0
	return func(path string, bundle bool) (Sig, error) {
		mu.Lock()
		defer mu.Unlock()
		if n >= codesig.MaxPerSnapshot {
			c, n = codesig.New(), 0
		}
		n++
		var f codesig.Facts
		var err error
		if bundle {
			f, err = c.Bundle(path)
		} else {
			f, err = c.Program(path)
		}
		if err != nil {
			return Sig{Kind: codesig.Unknown}, err
		}
		return Sig{Kind: f.Kind, Team: f.Team(), CDHash: f.CDHash, Valid: f.Valid, Identity: f.Identifier}, nil
	}
}

// realProcesses lists processes with the procs package: every user's when this
// program runs as root, else the person's own.
func realProcesses() ([]Proc, int, error) {
	var snap procs.Snap
	var err error
	if os.Geteuid() == 0 {
		snap, err = procs.SnapshotAll()
	} else {
		snap, err = procs.Snapshot()
	}
	if err != nil && len(snap.Procs) == 0 {
		return nil, snap.Unreadable, err
	}
	names := map[uint32]string{}
	out := make([]Proc, 0, len(snap.Procs))
	for _, p := range snap.Procs {
		q := Proc{PID: p.PID, Exe: p.Exe}
		if len(p.BundleIDs) > 0 {
			q.BundleID = p.BundleIDs[0]
		}
		if ki, kerr := unix.SysctlKinfoProc("kern.proc.pid", p.PID); kerr == nil {
			q.PPID = int(ki.Eproc.Ppid)
			q.UID = ki.Eproc.Ucred.Uid
			n, ok := names[q.UID]
			if !ok {
				if u, uerr := user.LookupId(strconv.Itoa(int(q.UID))); uerr == nil {
					n = u.Username
				}
				names[q.UID] = n
			}
			q.User = n
		}
		out = append(out, q)
	}
	return out, snap.Unreadable, nil
}
