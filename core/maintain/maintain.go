// Package maintain holds the maintenance tasks of the Mac: the state of
// Spotlight and the local Time Machine snapshots, and the tasks that rebuild or
// remove something. It runs the system's own tools through package owner with
// fixed arguments, never a shell. It does not check that a tool is a program of
// the sealed system volume: the caller does, before it calls.
package maintain

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/owner"
)

// The programs, by their one path each.
const (
	Lsregister  = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
	Dscacheutil = "/usr/bin/dscacheutil"
	Killall     = "/usr/bin/killall"
	Mdutil      = "/usr/bin/mdutil"
	Tmutil      = "/usr/bin/tmutil"
)

// The tasks, by their names on the wire.
const (
	TaskLaunchServices = "launch-services"
	TaskDNS            = "dns"
	TaskSpotlight      = "spotlight"
)

// What came of a task. A tool may end with status 0 when it did nothing, so
// done also takes what it wrote. Unknown is a run that was cut, or whose end
// was not seen.
const (
	StateDone    = "done"
	StateFailed  = "failed"
	StateRefused = "refused"
	StateUnknown = "unknown"
	// StatePartial is a rebuild of Launch Services that could not read every
	// app. No other task has it.
	StatePartial = "partial"
)

// Whether Spotlight keeps an index of the startup disk.
const (
	SpotlightOn      = "on"
	SpotlightOff     = "off"
	SpotlightUnknown = "unknown"
)

// What became of a snapshot that was asked to be deleted. StateUnknown is the
// fourth: the list could not be read after.
const (
	SnapshotGone      = "gone"
	SnapshotStillHere = "still_there"
	SnapshotNotListed = "not_listed"
)

// SpotlightStarted is what a done reindex can promise: macOS has only begun.
const SpotlightStarted = "Spotlight is building its index again. Until it is ready, which can take hours, a search may miss files."

// MaxDelete is the most snapshots one request deletes.
const MaxDelete = 50

// ErrRefused is wrapped by every refusal before a tool that changes something.
var ErrRefused = errors.New("maintain: the task was refused")

// ErrSpotlightOff is wrapped, with ErrRefused, when indexing is off.
var ErrSpotlightOff = errors.New("maintain: Spotlight indexing is off")

// The time limits. A test shortens them. launchLimit is for both commands.
var (
	readLimit    = 30 * time.Second
	launchLimit  = 5 * time.Minute
	dnsLimit     = 30 * time.Second
	reindexLimit = time.Minute
	deleteLimit  = 2 * time.Minute
)

// euid is replaced by a test.
var euid = os.Geteuid

// run runs one program, vetted again each time. The C locale keeps the words it
// writes in English. Nothing else is passed on.
func run(ctx context.Context, path string, limit time.Duration, keep int, args ...string) (owner.Output, error) {
	b, err := owner.Resolve(catalogue.Tool{ID: "maintain", Binaries: []string{path}})
	if err != nil {
		return owner.Output{}, fmt.Errorf("%w: %w", owner.ErrNotStarted, err)
	}
	return owner.Run(ctx, b, args, []string{"LANG=C", "LC_ALL=C"}, limit, keep)
}

// step runs one program and says what came of it. The error says why it is not
// done. The output is there also when it is not.
func step(ctx context.Context, path string, limit time.Duration, keep int, args ...string) (owner.Output, string, error) {
	out, err := run(ctx, path, limit, keep, args...)
	switch {
	case errors.Is(err, owner.ErrNotStarted):
		return out, StateFailed, err
	case err != nil:
		return out, StateUnknown, err
	case out.Canceled:
		return out, StateUnknown, context.Canceled
	case out.TimedOut:
		return out, StateUnknown, errors.New("maintain: the system tool ran out of time")
	case out.StdoutCut:
		return out, StateUnknown, errors.New("maintain: the system tool wrote too much")
	case out.Signaled || out.Incomplete:
		return out, StateUnknown, errors.New("maintain: the system tool was cut off")
	case out.Exit != 0:
		return out, StateFailed, fmt.Errorf("maintain: the system tool ended with status %d", out.Exit)
	}
	return out, StateDone, nil
}

// SpotlightState says whether the startup disk is indexed. On any doubt it is
// SpotlightUnknown, with the reason.
func SpotlightState(ctx context.Context) (string, error) {
	out, _, err := step(ctx, Mdutil, readLimit, owner.LogLimit, "-s", "/")
	if err != nil {
		return SpotlightUnknown, err
	}
	return parseSpotlight(out.Stdout)
}

// Snapshots is the dates of the local Time Machine snapshots of the startup
// disk, as the tool lists them. None is not an error.
func Snapshots(ctx context.Context) ([]string, error) {
	out, _, err := step(ctx, Tmutil, readLimit, owner.LogLimit, "listlocalsnapshotdates", "/")
	if err != nil {
		return nil, err
	}
	return parseSnapshots(out.Stdout)
}

// RebuildLaunchServices drops the old entries of the list of apps and then
// registers every app again. It runs as the person only: as root it would
// rebuild the list of root. lsregister ends the first command with status 0
// also when it dropped nothing, and says so; the second ends with 2 when some
// apps could not be read and the rest were registered, which is StatePartial.
func RebuildLaunchServices(ctx context.Context) (string, error) {
	if euid() == 0 {
		return StateRefused, fmt.Errorf("%w: Launch Services is not rebuilt as root", ErrRefused)
	}
	deadline := time.Now().Add(launchLimit)
	for i, args := range [][]string{{"-gc"}, {"-r", "-f", "-all", "system,local,user"}} {
		left := time.Until(deadline)
		// The first command ran, so a stop here leaves the work half done.
		if i > 0 && (left <= 0 || ctx.Err() != nil) {
			return StateUnknown, errors.New("maintain: the time ran out or the task was cancelled")
		}
		// The second command may write a lot, and none of it is read.
		out, state, err := step(ctx, Lsregister, left, owner.ListLimit, args...)
		if i == 0 && state != StateUnknown && bytes.Contains(out.Stderr, []byte("failed to garbage collect")) {
			return StateFailed, errors.New("maintain: the old entries were not dropped")
		}
		if i == 1 && state == StateFailed && out.Exit == 2 {
			return StatePartial, err
		}
		if err != nil {
			return state, err
		}
	}
	return StateDone, nil
}

// FlushDNS empties the cache of names and tells the resolver to read again. The
// user name keeps a program of the same name of somebody else out of it. A tool
// that has started is not stopped by ctx, only by its time limit; a cancelled
// ctx starts no further tool.
func FlushDNS(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return StateRefused, fmt.Errorf("%w: %w", ErrRefused, err)
	}
	whole := context.WithoutCancel(ctx)
	if _, state, err := step(whole, Dscacheutil, dnsLimit, owner.LogLimit, "-flushcache"); err != nil {
		return state, err
	}
	if ctx.Err() != nil {
		return StateUnknown, ctx.Err()
	}
	_, state, err := step(whole, Killall, dnsLimit, owner.LogLimit, "-u", "_mdnsresponder", "-HUP", "mDNSResponder")
	return state, err
}

// ReindexSpotlight erases the index of the startup disk, which makes macOS
// build it again. It reads the state right before and goes on only when
// indexing is on: erasing while it is off would leave the Mac without an index.
// mdutil can end with status 0 and have erased nothing, so it is done only when
// its text is that of an index that is on.
// A cancelled ctx erases nothing; an erase that has started is not stopped.
func ReindexSpotlight(ctx context.Context) (string, error) {
	on, err := SpotlightState(ctx)
	if on != SpotlightOn {
		if err != nil {
			return StateRefused, fmt.Errorf("%w: the state of Spotlight is not known: %w", ErrRefused, err)
		}
		return StateRefused, fmt.Errorf("%w: %w", ErrRefused, ErrSpotlightOff)
	}
	if err := ctx.Err(); err != nil {
		return StateRefused, fmt.Errorf("%w: %w", ErrRefused, err)
	}
	out, state, err := step(context.WithoutCancel(ctx), Mdutil, reindexLimit, owner.LogLimit, "-E", "/")
	if err != nil {
		return state, err
	}
	for _, text := range [][]byte{out.Stdout, out.Stderr} {
		for _, l := range strings.Split(string(text), "\n") {
			// Not trimmed: the same word behind a tab is the state it read after
			// the erase was sent, so what became of the index is not known.
			if strings.HasPrefix(l, "Error:") {
				return StateFailed, errors.New("maintain: mdutil reported an error")
			}
		}
	}
	if after, err := parseSpotlight(out.Stdout); after != SpotlightOn {
		return StateUnknown, fmt.Errorf("maintain: mdutil did not say that the index is on: %v", err)
	}
	return StateDone, nil
}

// DeleteSnapshots deletes the snapshots of the given dates, for good, and says
// what became of each, in the order asked. A request with no date, too many, a
// doubled or a malformed one is refused before any tool runs. Only a date that
// the list read now holds is given to the tool. asked runs once before the
// first deletion, and an error from it stops all. A date whose deletion was
// started is gone only when that ended with status 0 and the list read after
// lacks it: tmutil prints an empty list when its service does not answer. A
// cancelled ctx starts no further deletion; one that has started is not stopped.
// A date that was not reached is what the list read after says: macOS may have
// deleted it itself. The tool deletes a date on every mounted disk; gone is
// checked on the startup disk only.
func DeleteSnapshots(ctx context.Context, dates []string, asked func() error) ([]string, error) {
	if len(dates) == 0 || len(dates) > MaxDelete {
		return nil, fmt.Errorf("%w: a request names 1 to %d snapshots", ErrRefused, MaxDelete)
	}
	seen := map[string]bool{}
	for _, d := range dates {
		if !ValidDate(d) || seen[d] {
			return nil, fmt.Errorf("%w: a date is not one or is named twice", ErrRefused)
		}
		seen[d] = true
	}
	listed, err := snapshotSet(context.WithoutCancel(ctx))
	if err != nil {
		return nil, err
	}
	states := make([]string, len(dates))
	var todo []int
	for i, d := range dates {
		if listed[d] {
			todo = append(todo, i)
		} else {
			states[i] = SnapshotNotListed
		}
	}
	if len(todo) == 0 {
		return states, nil
	}
	if err := asked(); err != nil {
		return nil, err
	}
	// Whether each date was reached, and whether its deletion ended well.
	reached, ended := map[int]bool{}, map[int]bool{}
	for _, i := range todo {
		if ctx.Err() != nil {
			break
		}
		// A deletion that has started is left to end.
		_, state, _ := step(context.WithoutCancel(ctx), Tmutil, deleteLimit, owner.LogLimit, "deletelocalsnapshots", dates[i])
		reached[i], ended[i] = true, state == StateDone
	}
	after, err := snapshotSet(context.WithoutCancel(ctx))
	for _, i := range todo {
		switch {
		case err != nil:
			states[i] = StateUnknown
		case after[dates[i]]:
			states[i] = SnapshotStillHere
		case ended[i], !reached[i]:
			states[i] = SnapshotGone
		default:
			states[i] = StateUnknown
		}
	}
	return states, nil
}

func snapshotSet(ctx context.Context) (map[string]bool, error) {
	dates, err := Snapshots(ctx)
	if err != nil {
		return nil, err
	}
	m := make(map[string]bool, len(dates))
	for _, d := range dates {
		m[d] = true
	}
	return m, nil
}
