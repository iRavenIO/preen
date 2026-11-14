package memory

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"
)

// Snapshot is one reading of the figures and the consumers. Nothing in it is
// refreshed later: a later action names a row of a snapshot.
type Snapshot struct {
	ID    string    `json:"id"`
	Taken time.Time `json:"taken"`
	Stats Stats     `json:"stats"`
	Rows  []Row     `json:"rows"`
	// Unread counts processes whose memory could not be read, for example
	// those of root. They are counted and never guessed.
	Unread int `json:"unread"`
}

// Take reads the memory figures and the process list. It needs no special
// rights and changes nothing. An error means no usable snapshot.
func Take(ctx context.Context) (*Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	raw, err := readKernel()
	if err != nil {
		return nil, err
	}
	stats, err := statsFrom(raw)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	procs, unread, err := listProcesses()
	if err != nil {
		return nil, err
	}
	if unread < 0 {
		return nil, errors.New("memory: bad unread count")
	}
	pid, ppid, exe, err := selfIdentity()
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ids := map[string]string{}
	e := env{
		bundleID: func(p string) string {
			id, ok := ids[p]
			if !ok {
				id = bundleID(p)
				ids[p] = id
			}
			return id
		},
		appKind: appKind,
		self:    self{PID: pid, PPID: ppid, Exe: exe},
	}
	rows := buildRows(procs, stats.Installed, e)
	if rows == nil {
		rows = []Row{}
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	return &Snapshot{
		ID:     hex.EncodeToString(b[:]),
		Taken:  time.Now(),
		Stats:  stats,
		Rows:   rows,
		Unread: unread,
	}, nil
}
