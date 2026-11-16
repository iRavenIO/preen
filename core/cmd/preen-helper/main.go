// Command preen-helper is the program launchd runs as root for Preen's window
// (root helper design sections 3, 4 and 12). It is the root engine behind an
// XPC service: it answers only the signed app, for an administrator, and acts
// only on ids of its own scans. It starts only when launchd started it as root
// and exits when nobody has used it for a few seconds.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/helper"
	"gitlab.com/koushamad/preen/core/root"
)

// build is the build number, set when the program is linked:
// -ldflags "-X main.build=00001234". It is also the CFBundleVersion of the
// embedded Info.plist (design 12.2).
var build = "0"

// flushWait is how long the program stays after the exit op was answered, so
// that the reply leaves.
const flushWait = 300 * time.Millisecond

func main() {
	if err := startedByLaunchd(os.Getppid(), os.Geteuid()); err != nil {
		fmt.Fprintln(os.Stderr, "preen-helper:", err)
		os.Exit(2)
	}
	harden()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := run(ctx, realDeps()); err != nil {
		fmt.Fprintln(os.Stderr, "preen-helper:", err)
		os.Exit(1)
	}
}

// startedByLaunchd refuses to run unless launchd started this process as
// root: the parent is process 1 and the effective user is 0 (design 6.1). Run
// from a shell by anyone, the program does nothing.
func startedByLaunchd(ppid, euid int) error {
	if euid != 0 {
		return errors.New("this program runs only as root, started by launchd")
	}
	if ppid != 1 {
		return errors.New("this program runs only when launchd starts it")
	}
	return nil
}

// harden sets what a root program must not inherit: files it makes are closed
// to the group and others (umask 077), and its environment is empty.
func harden() {
	syscall.Umask(0o077)
	os.Clearenv()
}

// deps are the parts run needs; a test replaces them.
type deps struct {
	build  string
	bundle string
	// team reads the team id from the program's own signature.
	team func() (string, error)
	// engine opens the root engine and says which folder is root's log folder.
	engine func() (helper.Engine, string, error)
	// personFor makes the person of a peer's user id.
	personFor func(uint32) (root.Person, error)
	listen    func(helper.ListenConfig) (helper.Listener, error)
	// clock and tick are the idle clock and how often it is looked at.
	clock func() time.Time
	tick  time.Duration
	// idle is the idle time; the default when zero.
	idle time.Duration
}

func realDeps() deps {
	exe, _ := os.Executable()
	return deps{
		build:  build,
		bundle: bundleOf(exe),
		team:   helper.OwnTeam,
		engine: func() (helper.Engine, string, error) {
			// NewRoot opens root's log folder at its fixed place, loads the catalogue
			// and settles a log that a dead helper left (Reconcile).
			e, err := engine.NewRoot()
			if err != nil {
				return nil, "", err
			}
			return helper.Adapt(e), e.Records().Dir(), nil
		},
		personFor: personFor,
		listen:    helper.NewListener,
		tick:      time.Second,
	}
}

// bundleOf is the .app folder the executable is in, or "" when it is not in one.
func bundleOf(exe string) string {
	const marker = ".app/"
	for i := 0; i+len(marker) <= len(exe); i++ {
		if exe[i:i+len(marker)] == marker {
			return exe[:i+len(".app")]
		}
	}
	return ""
}

// run is the program after its checks: team, engine, floor, handler, listener,
// and the wait for the end (idle, the exit op, or the context).
func run(ctx context.Context, d deps) error {
	buildN, err := helper.ParseBuild(d.build)
	if err != nil {
		return err
	}
	// A helper with no team in its own signature exits: its requirement names the
	// team, and nothing is guessed (design 13.1).
	team, err := d.team()
	if err != nil {
		return fmt.Errorf("no team: %w", err)
	}
	eng, logDir, err := d.engine()
	if err != nil {
		return err
	}
	fl, err := helper.ApplyFloor(logDir, buildN)
	if err != nil {
		return err
	}
	req, err := helper.AppRequirement(team, fl.Floor)
	if err != nil {
		return err
	}
	h, err := helper.New(helper.Config{Engine: eng, PersonFor: d.personFor, Build: d.build, Bundle: d.bundle, Floor: fl,
		Clock: d.clock, IdleTime: d.idle})
	if err != nil {
		return err
	}
	l, err := d.listen(helper.ListenConfig{Service: helper.ServiceName, Requirement: req, Handler: h})
	if err != nil {
		return err
	}
	lctx, stop := context.WithCancel(ctx)
	served := make(chan error, 1)
	go func() { served <- l.Serve(lctx) }()
	// Whatever ends the program, the listener is stopped and has returned first.
	finish := func(err error) error {
		stop()
		<-served
		return err
	}
	tick := d.tick
	if tick <= 0 {
		tick = time.Second
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case err := <-served:
			stop()
			return err
		case <-ctx.Done():
			return finish(nil)
		case <-h.ExitRequested():
			time.Sleep(flushWait)
			return finish(nil)
		case <-t.C:
			if h.Idle().Expired() {
				return finish(nil)
			}
		}
	}
}
