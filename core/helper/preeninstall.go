package helper

import (
	"context"
	"path/filepath"

	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/selfupdate"
)

// A newer version of Preen itself. The package comes like a data file, as bytes
// over data_begin and data_part. data_end checks it and answers; only then is it
// installed, so that the app that asked can end before its files change. The
// package says by its signature who made it: nothing the client says is believed.

// PreenKind is the kind of the package of Preen in data_begin.
const PreenKind = "preen"

const actionSelfUpdate = "self-update"

// PreenInstaller checks and installs a package of Preen; selfupdate.Root is the
// real one.
type PreenInstaller interface {
	Check(ctx context.Context, pkg string) (version string, err error)
	Install(ctx context.Context, pkg, version string) error
	// Started waits for the new version to run; false when it did not.
	Started() bool
	Restore() error
	Open(ctx context.Context, uid uint32) error
	Clear(ctx context.Context) error
}

type preenUpdatingMsg struct {
	head
	Version string `json:"version"`
}

// kindOf gives the kind of the transfer of this connection, or "".
func (d *DataInstall) kindOf(c *Conn, token string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	t, e := d.findLocked(c, token)
	if e != nil {
		return ""
	}
	return t.kind
}

// preenEnd checks the whole package and answers with its version. The install
// runs after the answer. It holds the slot of a scan or run until the new app
// is in place, so neither goes on beside it.
func (h *Handler) preenEnd(c *Conn, p root.Person, req Request) []byte {
	d, id := h.cfg.Data, req.ID
	j, ctx, e := h.begin(c, req.Op, id)
	if e != nil {
		return errOf(id, e)
	}
	t, e := d.whole(c, req.Token)
	if e != nil {
		h.end(j)
		return errOf(id, e)
	}
	drop := func() {
		d.mu.Lock()
		d.endLocked(t)
		d.mu.Unlock()
	}
	line := func(state records.RootState, reason, detail string) error {
		err := d.cfg.Record(records.RootRecord{Action: actionSelfUpdate, State: state, Person: p.UID(), Label: PreenKind, Reason: reason, Detail: detail})
		if err != nil {
			d.cfg.Log("self-update: the record could not be written: " + err.Error())
		}
		return err
	}
	pkg := filepath.Join(d.cfg.Home, dataDirRel, t.name)
	version, err := d.cfg.Preen.Check(ctx, pkg)
	if err == nil {
		err = line(records.RootAsked, "", "version "+version+", sha256 "+t.sum)
	}
	if err != nil {
		drop()
		_ = d.cfg.Preen.Clear(context.WithoutCancel(ctx))
		h.end(j)
		if r, ok := selfupdate.ReasonOf(err); ok {
			_ = line(records.RootRefused, string(r), "")
			return errReply(id, string(r), "the package was not installed")
		}
		d.cfg.Log("self-update: " + err.Error())
		return errReply(id, CodeFailed, "the package was not installed")
	}
	// Held apart from the slot: after the install the helper still waits for
	// the new version to start.
	h.idle.Enter()
	go func() {
		defer h.idle.Leave()
		ctx := context.WithoutCancel(ctx)
		err := d.cfg.Preen.Install(ctx, pkg, version)
		drop()
		h.end(j)
		if err != nil {
			r, _ := selfupdate.ReasonOf(err)
			d.cfg.Log("self-update: " + err.Error())
			_ = line(records.RootFailed, string(r), "version "+version)
			h.reopen(ctx, p)
			return
		}
		if !d.cfg.Preen.Started() && h.atScreen(p) {
			err := d.cfg.Preen.Restore()
			if err != nil {
				d.cfg.Log("self-update: the earlier version is not back: " + err.Error())
			}
			_ = line(records.RootFailed, "not-started", "version "+version)
			if err == nil {
				h.reopen(ctx, p)
			}
			return
		}
		_ = line(records.RootDone, "", "version "+version)
		if err := d.cfg.Preen.Clear(ctx); err != nil {
			d.cfg.Log("self-update: the earlier version was not removed: " + err.Error())
		}
	}()
	return marshal(preenUpdatingMsg{head: head{ID: id, Type: "preen_updating"}, Version: version})
}

// atScreen says whether the person who asked is the one at the screen. The
// package opens Preen only for that person, so only then is a version that does
// not run one that did not start.
func (h *Handler) atScreen(p root.Person) bool {
	console := h.cfg.Console
	if console == nil {
		console = consoleUser
	}
	uid, ok := console()
	return ok && uid == p.UID()
}

func (h *Handler) reopen(ctx context.Context, p root.Person) {
	if !h.atScreen(p) {
		return
	}
	if err := h.cfg.Data.cfg.Preen.Open(ctx, p.UID()); err != nil {
		h.cfg.Data.cfg.Log("self-update: Preen was not opened again: " + err.Error())
	}
}
