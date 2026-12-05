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
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"gitlab.com/koushamad/preen/core/datafile"
	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/firewall"
	"gitlab.com/koushamad/preen/core/geo"
	"gitlab.com/koushamad/preen/core/helper"
	"gitlab.com/koushamad/preen/core/helper/fwlists"
	"gitlab.com/koushamad/preen/core/netmon"
	"gitlab.com/koushamad/preen/core/netview"
	"gitlab.com/koushamad/preen/core/root"
)

// build is the build number, set when the program is linked:
// -ldflags "-X main.build=00001234". It is also the CFBundleVersion of the
// embedded Info.plist (design 12.2).
var build = "0"

// shutdownWait is how long a signal waits for the job that goes on to end
// (launchd gives the program about 20 seconds).
const shutdownWait = 15 * time.Second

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
	// checkReq parses the requirement string as the system would.
	checkReq func(string) error
	// shutdown is how long a signal waits for a job to end; shutdownWait when
	// zero.
	shutdown time.Duration
	// clock and tick are the idle clock and how often it is looked at.
	clock func() time.Time
	tick  time.Duration
	// idle is the idle time; the default when zero.
	idle time.Duration
	// names makes the reader of host names for net_snapshot; none when nil.
	// It reads only once a request asks for names, and run stops it on exit.
	names func() nameReader
	// firewall makes the owner of the rule file and pf, given the name reader
	// (nil when there is none); no firewall when nil. run starts it before the
	// listener, refreshes it while the listener serves, and closes it after the
	// listener stopped.
	firewall func(nameReader) fwService
	// refresh is how often the firewall takes the names seen since;
	// refreshEvery when zero.
	refresh time.Duration
	// history opens the network history, given the name source (nil when
	// there is none); no recording when nil. run ticks it every historyEvery
	// (helper.HistoryTick when zero) while the listener serves and closes it
	// after the listener stopped.
	history      func(helper.NameSource) (*helper.History, error)
	historyEvery time.Duration
}

// refreshEvery is how often the firewall takes the names seen since.
const refreshEvery = 15 * time.Second

// fwService is the firewall of the helper: the ops it answers, its start, its
// refresh, whether it needs names, and its end.
type fwService interface {
	helper.Firewall
	EnsureDefault() (bool, error)
	Start(context.Context) error
	Refresh(context.Context) (bool, error)
	Blocked(addr netip.Addr, port uint16, proto, direction string) (firewall.BlockedBy, bool)
	NeedsNames() bool
	// TimerAt is the end time the timer of the timed rules is set for, 0
	// when it is not set.
	TimerAt() int64
	Close()
}

// The places of the firewall, folders only root can write.
const (
	firewallFile = "/Library/Application Support/Preen/firewall.json"
	firewallDir  = "/Library/Application Support/Preen/firewall"
	learnedFile  = "/Library/Application Support/Preen/firewall/learned.json"
	// nethistDir is the folder of the network history the helper records.
	nethistDir = "/Library/Application Support/Preen/nethist"
)

// The geo data of root's places: the country table, the map, the city table
// (through a read-only map) and the country shapes. It is loaded once, on the
// first use, and kept while the helper lives; the history and the firewall
// share it, so the city table is mapped once.
var (
	rootGeoOnce sync.Once
	rootGeoData netview.Geo
)

func rootGeo(version string) netview.Geo {
	rootGeoOnce.Do(func() { rootGeoData = netview.LoadRootGeo(version) })
	return rootGeoData
}

// newHistory opens the helper's network history in dir: the connections of
// every process, their sizes from the socket table, the countries and cities
// from root's data files (loaded once, on the first tick) and the names of nr.
func newHistory(dir, version string, nr helper.NameSource) (*helper.History, error) {
	return helper.OpenHistory(dir, helper.HistorySource{
		Flows: func(ctx context.Context) ([]netview.FlowRow, error) {
			return netview.Flows(ctx, netview.DefaultSource(), true)
		},
		Bytes: netmon.SocketBytes,
		Geo:   func() netview.Geo { return rootGeo(version) },
		Names: nr,
		Log:   func(s string) { fmt.Fprintln(os.Stderr, "preen-helper:", s) },
	})
}

// newFirewall makes the firewall service: the rule file, pf through runner, the
// country ranges, the learned addresses, the kept addresses, and the names of
// nr. When the rules need names, the reader is started; it is never stopped
// from here.
func newFirewall(nr nameReader, runner firewall.Runner, file, dir, learned, version string) *firewall.Service {
	s := &firewall.Service{Path: file, PF: firewall.PF{Runner: runner, Dir: dir}, Inputs: countryInputs(version),
		Learned: &firewall.Learned{Path: learned}, Keep: netmon.KeepAddrs,
		// The person's own lists live next to the rule file: under the
		// helper's folder, "/Library/Application Support/Preen/lists".
		ListsDir: filepath.Join(filepath.Dir(file), "lists"),
		Lists:    fwlists.Lists(func(kind string) datafile.Places { return datafile.DefaultPlaces(kind, true) }, version)}
	if nr != nil {
		s.Live = func() []firewall.Seen {
			snap := nr.Snapshot()
			out := make([]firewall.Seen, 0, len(snap))
			for _, na := range snap {
				out = append(out, firewall.Seen{Name: na.Name, Addr: na.Addr})
			}
			return out
		}
		s.WantNames = func(need bool) {
			if need {
				nr.Start()
			}
		}
	}
	return s
}

// countryInputs gives the inputs of the rule set: the country ranges of the
// GeoIP table in root's places, and the ranges and points of the city table,
// loaded once, on the first call. A table that is missing gives no ranges.
func countryInputs(version string) func() firewall.Inputs {
	cities := &cityCache{}
	return func() firewall.Inputs {
		g := rootGeo(version)
		var in firewall.Inputs
		if g.Table != nil {
			in.Country = g.Table.Prefixes
		}
		if g.City != nil {
			in.City = func(cc, name string) []netip.Prefix { return cities.get(g.City, cc, name).prefixes }
			in.CityPoint = func(cc, name string) (float64, float64, bool) {
				c := cities.get(g.City, cc, name)
				return c.lon, c.lat, c.hasPoint
			}
		}
		return in
	}
}

// maxCityCache is the most cities cityCache keeps; past it, it starts again.
// A rule set holds at most firewall.MaxRules rules.
const maxCityCache = firewall.MaxRules

// cityCache keeps the ranges and point of each city a rule names: the table
// finds the ranges of a city by reading all of it.
type cityCache struct {
	mu sync.Mutex
	m  map[string]cityEntry
}

type cityEntry struct {
	prefixes []netip.Prefix
	lon, lat float64
	hasPoint bool
}

// get gives the ranges of the city and its point. The point is the one the
// table gives for the first range of the city, when that is the same city.
func (c *cityCache) get(t *geo.Cities, cc, name string) cityEntry {
	key := cc + "/" + name
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[key]; ok {
		return e
	}
	if c.m == nil || len(c.m) >= maxCityCache {
		c.m = map[string]cityEntry{}
	}
	e := cityEntry{prefixes: t.Prefixes(cc, name)}
	if len(e.prefixes) > 0 {
		if city, ok := t.Lookup(e.prefixes[0].Addr()); ok && city.Country == cc && city.Name == name && city.HasPoint {
			e.lon, e.lat, e.hasPoint = city.Lon, city.Lat, true
		}
	}
	c.m[key] = e
	return e
}

// nameReader is the host-name source of the helper, stopped when it exits. The
// firewall takes its snapshot.
type nameReader interface {
	helper.NameSource
	Stop()
	Snapshot() []netmon.NameAddr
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
		checkReq:  helper.CheckRequirement,
		tick:      time.Second,
		names: func() nameReader {
			r := netmon.NewReader(netmon.DefaultOpener(), netmon.DefaultIfaces, time.Now)
			r.Log = func(s string) { fmt.Fprintln(os.Stderr, "preen-helper:", s) }
			return r
		},
		firewall: func(nr nameReader) fwService {
			return newFirewall(nr, root.Pfctl{}, firewallFile, firewallDir, learnedFile, build)
		},
		history: func(nr helper.NameSource) (*helper.History, error) {
			return newHistory(nethistDir, build, nr)
		},
	}
}

// checkBuild reads the build number the program was linked with. It must be the
// padded commit count: exactly 8 digits and not 0. A program built any other way
// has a floor clause that would do nothing, so it does not start.
func checkBuild(s string) (uint64, error) {
	if len(s) != 8 {
		return 0, fmt.Errorf("the build %q is not 8 digits (it is set when the program is linked)", s)
	}
	n, err := helper.ParseBuild(s)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, errors.New("the build is 0: the program was not built with a build number")
	}
	return n, nil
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

// refreshLoop calls Refresh every interval (refreshEvery when zero) until ctx
// ends, then closes done. An error is logged once per distinct text.
func refreshLoop(ctx context.Context, fw fwService, interval time.Duration, done chan<- struct{}) {
	defer close(done)
	if interval <= 0 {
		interval = refreshEvery
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	logged := map[string]bool{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if ctx.Err() != nil {
			return
		}
		_, err := fw.Refresh(ctx)
		if err == nil {
			continue
		}
		if msg := err.Error(); !logged[msg] {
			if len(logged) >= 64 {
				logged = map[string]bool{}
			}
			logged[msg] = true
			fmt.Fprintln(os.Stderr, "preen-helper: firewall refresh:", msg)
		}
	}
}

// run is the program after its checks: team, engine, floor, handler, listener,
// and the wait for the end (idle, the exit op, or the context).
func run(ctx context.Context, d deps) error {
	buildN, err := checkBuild(d.build)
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
	if d.checkReq != nil {
		if err := d.checkReq(req); err != nil {
			return fmt.Errorf("the requirement on the app cannot be used, so no peer could ever connect: %w", err)
		}
	}
	cfg := helper.Config{Engine: eng, PersonFor: d.personFor, Build: d.build, Bundle: d.bundle, Floor: fl,
		Clock: d.clock, IdleTime: d.idle}
	var reader nameReader
	if d.names != nil {
		if nr := d.names(); nr != nil {
			// The names go with the helper: the reader stops and its map is
			// dropped when run returns, after the listener has stopped.
			reader = nr
			cfg.Names = nr
			defer nr.Stop()
		}
	}
	// The firewall loads its rules into pf again (pf forgets them at a restart
	// of the Mac). A failure does not stop the helper: the ops still answer, so
	// the window can show the state and the person can fix it. An older build
	// acts on nothing, so it does not start the firewall.
	var fw fwService
	if d.firewall != nil && !fl.Older {
		if fw = d.firewall(reader); fw != nil {
			// A helper that finds no rule file turns the firewall on with the
			// malware list, once; a file that exists is never changed here.
			if created, err := fw.EnsureDefault(); err != nil {
				fmt.Fprintln(os.Stderr, "preen-helper: firewall: the default rule file was not written:", err)
			} else if created {
				fmt.Fprintln(os.Stderr, "preen-helper: firewall: no rule file; turned on with the malware list")
			}
			if err := fw.Start(ctx); err != nil {
				fmt.Fprintln(os.Stderr, "preen-helper: firewall:", err)
			}
			cfg.Firewall = fw
			// While the firewall needs names, the reader stays on whatever
			// the "Show host names" switch says.
			cfg.KeepNames = fw.NeedsNames
			// Deferred before the listener starts, so it runs after the
			// listener has stopped.
			defer fw.Close()
		}
	}
	// The network history records while the helper runs, and holds it. A
	// store that cannot be opened leaves the helper without it: net_live then
	// says it is not recording. An older build records nothing.
	if d.history != nil && !fl.Older {
		var names helper.NameSource
		if reader != nil {
			names = reader
		}
		hist, err := d.history(names)
		if err != nil {
			fmt.Fprintln(os.Stderr, "preen-helper: network history not recorded:", err)
		} else {
			cfg.History = hist
			// The recorder marks the connections the firewall drops.
			if fw != nil {
				hist.SetBlocked(fw.Blocked)
			}
			// Deferred before the listener starts, so it runs after the
			// listener has stopped: the open requests are stored as ended.
			defer hist.Close()
		}
	}
	h, err := helper.New(cfg)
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
	// Sessions and plans past their time are dropped every ten minutes too,
	// not only on a request (design phase 1, section 3.1).
	defer stop()
	go h.PruneLoop(lctx.Done())
	if fw != nil {
		// The firewall takes the names seen since, until the listener stops.
		// Deferred after stop, so it runs first: Close comes only after a
		// refresh that goes on has ended.
		refreshed := make(chan struct{})
		go refreshLoop(lctx, fw, d.refresh, refreshed)
		defer func() { stop(); <-refreshed }()
	}
	if cfg.History != nil {
		// Deferred after stop, so it runs first: Close comes only after the
		// tick that goes on has ended.
		recorded := make(chan struct{})
		go func() { cfg.History.Run(lctx, d.historyEvery); close(recorded) }()
		defer func() { stop(); <-recorded }()
	}
	// Whatever ends the program, the listener is stopped and has returned first.
	finish := func(err error) error {
		stop()
		<-served
		return err
	}
	wait := d.shutdown
	if wait <= 0 {
		wait = shutdownWait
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
			// A signal: no new job, the job that goes on is cancelled and given
			// time to end (a run stops after the item it is on).
			if !h.Shutdown(wait) {
				fmt.Fprintln(os.Stderr, "preen-helper: a job did not end in time")
			}
			return finish(nil)
		case <-h.ExitRequested():
			time.Sleep(flushWait)
			return finish(nil)
		case <-t.C:
			// Expired, then no new job, then a last look at what holds the
			// helper: a request that came in between keeps it running.
			// A timed allow that waits for its end holds the helper too: with
			// no helper, pf would keep the allow past its time.
			if h.Idle().Expired() && (fw == nil || fw.TimerAt() == 0) && h.TryClose() {
				return finish(nil)
			}
		}
	}
}
