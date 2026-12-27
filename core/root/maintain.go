package root

import (
	"context"
	"errors"
	"strings"

	"github.com/iRavenIO/preen/core/maintain"
)

// The lines of the maintenance tasks that run as root.
const (
	ActionMaintenance     = "maintenance-run"
	ActionSnapshotsDelete = "snapshots-delete"
)

// ReasonSpotlightOff is the reason of a reindex that was refused because
// Spotlight is off.
const ReasonSpotlightOff = "spotlight-off"

// MaintenanceResult is the result of one task. Task is one of the states of
// package maintain; it is empty when the task never came to be considered.
type MaintenanceResult struct {
	Result
	Task string
}

// SnapshotsResult is the result of one deletion. States holds one state of
// package maintain for each date asked for, in the order asked.
type SnapshotsResult struct {
	Result
	States []string
}

// MaintenanceFor runs the task dns or spotlight for the person p. Every tool of
// the task is checked before the first one runs, so that a task does not stop
// half way for that reason. Launch Services is not run here: as root it would
// rebuild the list of root.
func MaintenanceFor(ctx context.Context, log Logger, p Person, task string) (MaintenanceResult, error) {
	return maintenance(ctx, log, task, func(r *run) (Person, bool, error) { r.fixed = &p; return r.gate() })
}

func maintenance(ctx context.Context, log Logger, task string, gate func(*run) (Person, bool, error)) (MaintenanceResult, error) {
	if log == nil {
		return MaintenanceResult{}, errors.New("root: no log to write to")
	}
	if err := ctx.Err(); err != nil {
		return MaintenanceResult{}, err
	}
	r := newRun(log, ActionMaintenance, "", "", "")
	if _, ok, err := gate(r); !ok {
		return MaintenanceResult{Result: r.res}, err
	}
	var tools []string
	var do func(context.Context) (string, error)
	switch task {
	case maintain.TaskDNS:
		tools, do = []string{maintain.Dscacheutil, maintain.Killall}, maintain.FlushDNS
	case maintain.TaskSpotlight:
		tools, do = []string{maintain.Mdutil}, maintain.ReindexSpotlight
	default:
		res, err := r.refuse("request-refused", "this is not a task that runs as root")
		return MaintenanceResult{Result: res}, err
	}
	for _, path := range tools {
		if err := maintainVet(path); err != nil {
			res, err := r.refuse(ReasonNotSealed, task+": "+err.Error())
			return MaintenanceResult{Result: res, Task: maintain.StateRefused}, err
		}
	}
	r.res.Detail = task
	if ok, err := r.asked(); !ok {
		return MaintenanceResult{Result: r.res}, err
	}
	state, err := do(ctx)
	detail := task
	if err != nil {
		detail += ": " + err.Error()
	}
	var res Result
	var logErr error
	switch {
	case state == maintain.StateDone:
		res, logErr = r.end(StateDone, "", detail)
	case errors.Is(err, maintain.ErrSpotlightOff):
		res, logErr = r.refuse(ReasonSpotlightOff, detail)
	case state == maintain.StateRefused:
		res, logErr = r.refuse("request-refused", detail)
	case state == maintain.StateUnknown:
		res, logErr = r.fail(ReasonOutcomeUnknown, detail)
	default:
		res, logErr = r.fail(ReasonRunError, detail)
	}
	return MaintenanceResult{Result: res, Task: state}, logErr
}

// SnapshotsDeleteFor deletes local Time Machine snapshots for the person p
// (maintain.DeleteSnapshots), for good. The lines of the log hold the dates,
// which are no secret.
func SnapshotsDeleteFor(ctx context.Context, log Logger, p Person, dates []string) (SnapshotsResult, error) {
	return snapshotsDelete(ctx, log, dates, func(r *run) (Person, bool, error) { r.fixed = &p; return r.gate() })
}

func snapshotsDelete(ctx context.Context, log Logger, dates []string, gate func(*run) (Person, bool, error)) (SnapshotsResult, error) {
	if log == nil {
		return SnapshotsResult{}, errors.New("root: no log to write to")
	}
	if err := ctx.Err(); err != nil {
		return SnapshotsResult{}, err
	}
	r := newRun(log, ActionSnapshotsDelete, "", "", "")
	if _, ok, err := gate(r); !ok {
		return SnapshotsResult{Result: r.res}, err
	}
	if err := maintainVet(maintain.Tmutil); err != nil {
		res, err := r.refuse(ReasonNotSealed, err.Error())
		return SnapshotsResult{Result: res}, err
	}
	asked := false
	states, err := maintain.DeleteSnapshots(ctx, dates, func() error {
		r.res.Detail = "asked to delete " + strings.Join(dates, ", ")
		ok, err := r.asked()
		asked = ok
		return err
	})
	if err != nil {
		var res Result
		var logErr error
		switch {
		case errors.Is(err, ErrLog):
			res, logErr = r.res, err
		case errors.Is(err, maintain.ErrRefused):
			res, logErr = r.refuse("request-refused", err.Error())
		default:
			res, logErr = r.fail(ReasonRunError, err.Error())
		}
		return SnapshotsResult{Result: res}, logErr
	}
	gone, unknown := 0, false
	parts := make([]string, len(states))
	for i, s := range states {
		parts[i] = dates[i] + " " + s
		switch s {
		case maintain.SnapshotGone:
			gone++
		case maintain.StateUnknown:
			unknown = true
		}
	}
	detail := strings.Join(parts, ", ")
	var res Result
	switch {
	case gone == len(dates):
		res, err = r.end(StateDone, "", detail)
	case !asked:
		res, err = r.refuse("nothing-to-delete", detail)
	case unknown:
		res, err = r.fail(ReasonOutcomeUnknown, detail)
	default:
		res, err = r.fail("not-all-gone", detail)
	}
	return SnapshotsResult{Result: res, States: states}, err
}
