// Command preen-helper is the program launchd runs as root for Preen's window.
// It is the root engine behind an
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
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/firewall"
	"github.com/iRavenIO/preen/core/geo"
	"github.com/iRavenIO/preen/core/helper"
	"github.com/iRavenIO/preen/core/helper/fwlists"
	"github.com/iRavenIO/preen/core/netmon"
	"github.com/iRavenIO/preen/core/netview"
	"github.com/iRavenIO/preen/core/protect/ignore"
	"github.com/iRavenIO/preen/core/protect/scan"
	"github.com/iRavenIO/preen/core/root"
)

// build is the build number, set when the program is linked:
// -ldflags "-X main.build=00001234". It is also the CFBundleVersion of the
// embedded Info.plist.
var build = "0"

// version is the X.Y.Z version of Preen, linked like build:
// -ldflags "-X main.version=0.15.0". A data file's oldest Preen is compared
// with it.
var version = "dev"

// dataVersion is the version data files are judged by. A helper without an
// X.Y.Z takes itself for the oldest Preen, so that it never accepts a file that
// may need a newer one. make helper always links an X.Y.Z.
func dataVersion(v string) string {
	if datafile.IsVersion(v) {
		return v
	}
	return "0.0.0"
}

// shutdownWait is how long a signal waits for the job that goes on to end
// (launchd gives the program about 20 seconds).
const shutdownWait = 15 * time.Second

// flushWait is how long the program stays after the exit op was answered, so
// that the reply leaves.
const flushWait = 300 * time.Millisecond

// firewallMarker holds a choice of on or off until the Mac starts again;
// macOS clears the folder then.
const firewallMarker = "/private/var/run/io.preen.firewall-choice"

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
// root: the parent is process 1 and the effective user is 0. Run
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
	// version is the linked X.Y.Z; see dataVersion.
	version string
	build   string
	bundle  string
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
	// dataPlaces gives root's places of a kind of data file; no new data is
	// taken when nil. cities is the city table the firewall reads.
	dataPlaces func(kind string) datafile.Places
	cities     *cityWatch
}

// refreshEvery is how often the firewall takes the names seen since.
const refreshEvery = 15 * time.Second

// kickOnBlocked gives the hook that a learned address calls: when the firewall
// blocks the address, the history looks at the connections at once. It does
// nothing while the history or the firewall does not exist.
func kickOnBlocked(h *atomic.Pointer[helper.History], f *atomic.Pointer[fwService]) func(netip.Addr) {
	return func(a netip.Addr) {
		hh, ff := h.Load(), f.Load()
		if hh == nil || ff == nil {
			return
		}
		if _, blocked := (*ff).Blocked(a, 0, "", "out"); blocked {
			hh.Kick()
		}
	}
}

// fwService is the firewall of the helper: the ops it answers, its start, its
// refresh, whether it needs names, and its end.
type fwService interface {
	helper.Firewall
	EnsureDefault() (bool, error)
	Start(context.Context) error
	Refresh(context.Context) (bool, error)
	// Reapply sets pf again from the saved state.
	Reapply(context.Context) (firewall.View, error)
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

// The geo data of root's places: the country table, the map and the country
// shapes. It is loaded on the first use and again after a new file of these
// kinds was installed; the history and the firewall share it. The city table
// in use is that of rootCities.
var (
	rootGeoMu     sync.Mutex
	rootGeoLoaded bool
	rootGeoData   netview.Geo
	// rootGeoPlaces gives where the data is read. Tests replace it.
	rootGeoPlaces = func(kind string) datafile.Places { return datafile.DefaultPlaces(kind, true) }
)

func rootGeo(version string) netview.Geo {
	rootGeoMu.Lock()
	defer rootGeoMu.Unlock()
	if !rootGeoLoaded {
		rootGeoData, rootGeoLoaded = netview.LoadGeoNoCity(rootGeoPlaces, version), true
	}
	return rootGeoData
}

// reloadRootGeo makes the next rootGeo read the data files again.
func reloadRootGeo() {
	rootGeoMu.Lock()
	defer rootGeoMu.Unlock()
	rootGeoLoaded = false
}

// The watch of the city table in root's places, which loads it again when its
// file changes. The firewall and the history share it.
var (
	rootCitiesOnce  sync.Once
	rootCitiesWatch *cityWatch
)

func rootCities(version string) *cityWatch {
	rootCitiesOnce.Do(func() { rootCitiesWatch = newCityWatch(version) })
	return rootCitiesWatch
}

// withCities is g with the city table the watch holds now, so that the history
// takes a new table without a restart. A map in use is never closed.
func withCities(g netview.Geo, w *cityWatch) netview.Geo {
	if table, _ := w.get(); table != nil {
		g.City = table
	}
	return g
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
		Geo:   func() netview.Geo { return withCities(rootGeo(version), rootCities(version)) },
		Names: nr,
		Log:   func(s string) { fmt.Fprintln(os.Stderr, "preen-helper:", s) },
	})
}

// newFirewall makes the firewall service: the rule file, pf through runner, the
// country ranges, the learned addresses, the kept addresses, and the names of
// nr. When the rules need names, the reader is started; it is never stopped
// from here.
func newFirewall(nr nameReader, runner firewall.Runner, file, dir, learned, version string) *firewall.Service {
	cities := rootCities(version)
	s := &firewall.Service{Path: file, MarkerPath: firewallMarker, PF: firewall.PF{Runner: runner, Dir: dir}, Inputs: countryInputs(version, cities),
		InputsProblem: cities.Problem,
		Learned:       &firewall.Learned{Path: learned}, Keep: newKeeper().KeepAddrs,
		// The person's own lists live next to the rule file: under the
		// helper's folder, "/Library/Application Support/Preen/lists".
		ListsDir: filepath.Join(filepath.Dir(file), "lists"),
		Lists:    fwlists.Lists(func(kind string) datafile.Places { return datafile.DefaultPlaces(kind, true) }, version),
		Damaged:  fwlists.Damaged(func(kind string) datafile.Places { return datafile.DefaultPlaces(kind, true) }, version)}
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
// GeoIP table in root's places, loaded once, and the ranges and points of the
// city table, which watch loads again when its file changes. A table that is
// missing gives no ranges.
func countryInputs(version string, watch *cityWatch) func() firewall.Inputs {
	return func() firewall.Inputs {
		g := rootGeo(version)
		var in firewall.Inputs
		if g.Table != nil {
			in.Country = g.Table.Prefixes
		}
		if table, cities := watch.get(); table != nil {
			in.City = func(cc, name string) []netip.Prefix { return cities.get(table, cc, name).prefixes }
			in.CityPoint = func(cc, name string) (float64, float64, bool) {
				c := cities.get(table, cc, name)
				return c.lon, c.lat, c.hasPoint
			}
		}
		return in
	}
}

// maxCityCache is the most cities cityCache keeps; past it, the one asked
// longest ago goes. A rule set holds at most firewall.MaxRules rules.
const maxCityCache = firewall.MaxRules

// cityCache keeps the ranges and point of each city a rule names: the table
// finds the ranges of a city by reading all of it.
type cityCache struct {
	mu    sync.Mutex
	m     map[string]cityEntry
	asked uint64
}

type cityEntry struct {
	prefixes []netip.Prefix
	lon, lat float64
	hasPoint bool
	used     uint64 // when it was last asked for
}

// get gives the ranges of the city and its point. The point is the one the
// table gives for the first range of the city, when that is the same city.
func (c *cityCache) get(t *geo.Cities, cc, name string) cityEntry {
	key := cc + "/" + name
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked++
	if e, ok := c.m[key]; ok {
		e.used = c.asked
		c.m[key] = e
		return e
	}
	if c.m == nil {
		c.m = map[string]cityEntry{}
	}
	if len(c.m) >= maxCityCache {
		c.dropOldest()
	}
	e := cityEntry{prefixes: t.Prefixes(cc, name)}
	if len(e.prefixes) > 0 {
		if city, ok := t.Lookup(e.prefixes[0].Addr()); ok && city.Country == cc && city.Name == name && city.HasPoint {
			e.lon, e.lat, e.hasPoint = city.Lon, city.Lat, true
		}
	}
	e.used = c.asked
	c.m[key] = e
	return e
}

// dropOldest takes out the city that was asked for longest ago.
func (c *cityCache) dropOldest() {
	oldest, at := "", c.asked
	for k, e := range c.m {
		if e.used <= at {
			oldest, at = k, e.used
		}
	}
	delete(c.m, oldest)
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
		build:   build,
		version: version,
		bundle:  bundleOf(exe),
		team:    helper.OwnTeam,
		engine: func() (helper.Engine, string, error) {
			// NewRoot opens root's log folder at its fixed place, loads the catalogue
			// and settles a log that a dead helper left (Reconcile).
			e, err := engine.NewRoot()
			if err != nil {
				return nil, "", err
			}
			e.SetVersion(dataVersion(version))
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
			return newFirewall(nr, root.Pfctl{}, firewallFile, firewallDir, learnedFile, dataVersion(version))
		},
		history: func(nr helper.NameSource) (*helper.History, error) {
			return newHistory(nethistDir, dataVersion(version), nr)
		},
		dataPlaces: func(kind string) datafile.Places { return datafile.DefaultPlaces(kind, true) },
		cities:     rootCities(dataVersion(version)),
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

// rootHome is what lies above the log folder, which the engine names from the
// user database with links resolved (/var lies behind one, and neither the keep
// list nor the saved findings follow any).
func rootHome(logDir string) (string, error) {
	home, ok := strings.CutSuffix(logDir, "/Library/Application Support/preen")
	if !ok {
		return "", fmt.Errorf("the log folder %s is not in a home", logDir)
	}
	return filepath.EvalSymlinks(home)
}

// keepList opens root's keep list, the store the Protection scan uses. A
// failure is logged and leaves none.
func keepList(logDir string) helper.KeepList {
	home, err := rootHome(logDir)
	var store *ignore.Store
	if err == nil {
		store, err = ignore.OpenAt(home)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "preen-helper: monitor: no keep list:", err)
		return nil // an untyped nil, not a nil *ignore.Store
	}
	return store
}

// heldStore opens the saved findings, beside root's keep list.
func heldStore(logDir string) helper.HeldStore {
	home, err := rootHome(logDir)
	var store helper.HeldStore
	if err == nil {
		store, err = helper.OpenHeldStore(home)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "preen-helper: monitor: findings are not saved:", err)
		return nil
	}
	return store
}

// cutter keeps the cuts of an agent's network.
func cutter(logDir, bundle string, filter *helper.FilterHub) (*helper.Cutter, error) {
	var store helper.CutStore
	home, err := rootHome(logDir)
	if err == nil {
		store, err = helper.OpenCutStore(home)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "preen-helper: network cut: the cuts are not saved:", err)
		store = nil
	}
	return helper.NewCutter(helper.CutterConfig{System: helper.MacCutSystem(), Store: store, Filter: filter, Bundle: bundle})
}

// monitorService makes the hub of the monitor and the listener of its service.
func monitorService(d deps, team string, floor uint64, logDir, bundle string) (*helper.MonitorHub, helper.Listener, error) {
	req, err := helper.MonitorRequirement(team, floor)
	if err != nil {
		return nil, nil, err
	}
	if d.checkReq != nil {
		if err := d.checkReq(req); err != nil {
			return nil, nil, fmt.Errorf("the requirement on the monitor cannot be used: %w", err)
		}
	}
	// The rules are read when a monitor says hello, so startup does not wait
	// for them.
	hub, err := helper.NewMonitorHub(helper.MonitorConfig{Build: d.build, Team: team, Kept: keepList(logDir), Saved: heldStore(logDir),
		System: helper.MacCutSystem(), Bundle: bundle,
		Load: func() (helper.FileChecker, error) {
			c, err := scan.NewChecker(dataVersion(d.version))
			if err != nil {
				// An untyped nil, not a nil *scan.Checker.
				return nil, err
			}
			return c, nil
		}})
	if err != nil {
		return nil, nil, err
	}
	l, err := d.listen(helper.ListenConfig{Service: helper.MonitorServiceName, Requirement: req, Accept: hub})
	if err != nil {
		hub.Close()
		return nil, nil, err
	}
	return hub, l, nil
}

// networkService makes the hub of the network filter and the listener of its
// service.
func networkService(d deps, team string, floor uint64) (*helper.FilterHub, helper.Listener, error) {
	req, err := helper.NetworkRequirement(team, floor)
	if err != nil {
		return nil, nil, err
	}
	if d.checkReq != nil {
		if err := d.checkReq(req); err != nil {
			return nil, nil, fmt.Errorf("the requirement on the network filter cannot be used: %w", err)
		}
	}
	hub, err := helper.NewFilterHub(helper.FilterConfig{Team: team})
	if err != nil {
		return nil, nil, err
	}
	l, err := d.listen(helper.ListenConfig{Service: helper.NetworkServiceName, Requirement: req, Accept: hub})
	if err != nil {
		return nil, nil, err
	}
	return hub, l, nil
}

// run is the program after its checks: team, engine, floor, handler, listener,
// and the wait for the end (idle, the exit op, or the context).
func run(ctx context.Context, d deps) error {
	buildN, err := checkBuild(d.build)
	if err != nil {
		return err
	}
	// A helper with no team in its own signature exits: its requirement names the
	// team, and nothing is guessed.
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
		GeoData: func() bool { return rootGeo(dataVersion(d.version)).Table != nil },
		Clock:   d.clock, IdleTime: d.idle}
	var reader nameReader
	var hookHist atomic.Pointer[helper.History]
	var hookFW atomic.Pointer[fwService]
	if d.names != nil {
		if nr := d.names(); nr != nil {
			// The names go with the helper: the reader stops and its map is
			// dropped when run returns, after the listener has stopped.
			reader = nr
			cfg.Names = nr
			// A blocked address that is learned makes the history look at
			// the connections at once. The hook is set before the reader can
			// start; the history and the firewall may not exist yet, so it
			// reads them through atomic pointers.
			if sn, ok := nr.(interface{ SetOnName(func(netip.Addr)) }); ok {
				sn.SetOnName(kickOnBlocked(&hookHist, &hookFW))
			}
			defer nr.Stop()
		}
	}
	// The firewall loads its rules into pf again (pf forgets them at a restart
	// of the Mac). A failure does not stop the helper: the ops still answer, so
	// the window can show the state and the person can fix it. An older build
	// acts on nothing, so it does not start the firewall.
	var fw fwService
	var network helper.Listener
	var filter *helper.FilterHub
	if d.firewall != nil && !fl.Older {
		if fw = d.firewall(reader); fw != nil {
			// The filter gets the rules of this firewall, so its hub hears of
			// them from the first load on. Without it the helper still serves
			// the app.
			if s, ok := fw.(*firewall.Service); ok {
				hub, l, err := networkService(d, team, fl.Floor)
				if err != nil {
					fmt.Fprintln(os.Stderr, "preen-helper: network filter:", err)
				} else {
					s.OnRules, s.OnNames = hub.Update, hub.Names
					cfg.Filter, network, filter = hub, l, hub
				}
			}
			// The cuts are kept beside the monitor's findings.
			if cuts, err := cutter(logDir, d.bundle, filter); err != nil {
				fmt.Fprintln(os.Stderr, "preen-helper: network cut:", err)
			} else {
				cfg.Cuts = cuts
				defer cuts.Close()
			}
			// A helper that finds no rule file turns the firewall on with the
			// default lists, once; a file that exists is never changed here.
			if created, err := fw.EnsureDefault(); err != nil {
				fmt.Fprintln(os.Stderr, "preen-helper: firewall: the default rule file was not written:", err)
			} else if created {
				fmt.Fprintln(os.Stderr, "preen-helper: firewall: no rule file; wrote one from the last good copy or the default")
			}
			if err := fw.Start(ctx); err != nil {
				fmt.Fprintln(os.Stderr, "preen-helper: firewall:", err)
			}
			cfg.Firewall = fw
			hookFW.Store(&fw)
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
			hookHist.Store(hist)
			// Without a history the records are confirmed and dropped.
			if filter != nil {
				filter.SetSink(hist)
			}
			// The recorder marks the connections the firewall drops.
			if fw != nil {
				hist.SetBlocked(fw.Blocked)
			}
			// Deferred before the listener starts, so it runs after the
			// listener has stopped: the open requests are stored as ended.
			defer hist.Close()
		}
	}
	// Deferred after the firewall and the history, so it runs before their
	// closes: the name reader's hook then finds nothing to call.
	defer func() { hookHist.Store(nil); hookFW.Store(nil) }()
	// The monitor has a service of its own. Without it the helper still serves
	// the app, so no failure here ends the program. An older build serves none.
	var mon helper.Listener
	if !fl.Older {
		hub, l, err := monitorService(d, team, fl.Floor, logDir, d.bundle)
		if err != nil {
			fmt.Fprintln(os.Stderr, "preen-helper: monitor:", err)
		} else {
			cfg.Monitor, mon = hub, l
			// Deferred before the listener starts, so it runs after the
			// listener has returned.
			defer hub.Close()
		}
	}
	// New data goes into root's places. Without this the helper still serves
	// the app. An older build takes none.
	if d.dataPlaces != nil && !fl.Older {
		if data, err := dataInstall(d, eng, logDir, fw); err != nil {
			fmt.Fprintln(os.Stderr, "preen-helper: no new data is taken:", err)
		} else {
			cfg.Data = data
			// Deferred before the listener starts, so it runs after it stopped.
			defer data.Close()
		}
	}
	h, err := helper.New(cfg)
	if err != nil {
		return err
	}
	l, err := d.listen(helper.ListenConfig{Service: helper.ServiceName, Requirement: req, Accept: h})
	if err != nil {
		return err
	}
	lctx, stop := context.WithCancel(ctx)
	served := make(chan error, 1)
	go func() { served <- l.Serve(lctx) }()
	// Sessions and plans past their time are dropped every ten minutes too,
	// not only on a request.
	defer stop()
	go h.PruneLoop(lctx.Done())
	if mon != nil {
		// Deferred after stop, so it has returned before the firewall and the
		// history close.
		monitored := make(chan struct{})
		go func() {
			defer close(monitored)
			if err := mon.Serve(lctx); err != nil {
				fmt.Fprintln(os.Stderr, "preen-helper: monitor:", err)
			} else if lctx.Err() == nil {
				fmt.Fprintln(os.Stderr, "preen-helper: monitor: the listener ended")
			}
		}()
		defer func() { stop(); <-monitored }()
	}
	if network != nil {
		filtered := make(chan struct{})
		go func() {
			defer close(filtered)
			if err := network.Serve(lctx); err != nil {
				fmt.Fprintln(os.Stderr, "preen-helper: network filter:", err)
			} else if lctx.Err() == nil {
				fmt.Fprintln(os.Stderr, "preen-helper: network filter: the listener ended")
			}
		}()
		defer func() { stop(); <-filtered }()
	}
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
			// A job that goes on gets the same time to end as after a signal.
			if !h.Shutdown(wait) {
				fmt.Fprintln(os.Stderr, "preen-helper: a job did not end in time")
			}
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
