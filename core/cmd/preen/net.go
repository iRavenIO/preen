package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gitlab.com/koushamad/preen/core/datafile"
	"gitlab.com/koushamad/preen/core/geo"
	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/netmon"
)

func init() { commands = append(commands, newNetCmd) }

const (
	netLicenceLine = "IP geolocation by DB-IP (db-ip.com), CC BY 4.0."
	netHelperLine  = "Install the helper to see every app and the names of the hosts."
	netNoGeoLine   = "No IP geolocation data is installed, so countries are not shown."
	netInterval    = 2 * time.Second
)

// Seams. Tests replace them; nothing else does.
var (
	// netProcesses names the person's processes and their apps, as the Memory
	// screen does.
	netProcesses = func(ctx context.Context) (*memory.Snapshot, error) { return memory.Take(ctx) }
	// netSnapshot lists the sockets of the given processes.
	netSnapshot = netmon.SnapshotInfo
	// netGeoLoad loads the country table and the map, either may be nil.
	netGeoLoad = loadNetGeo
	// netWait waits for the next round and reports false when the run ended.
	netWait = func(ctx context.Context, d time.Duration) bool {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			return true
		}
	}
	// netMaxRounds ends --watch after that many rounds; 0 means no limit.
	netMaxRounds = 0
	// netUID is the user whose processes are shown.
	netUID = func() uint32 { return uint32(os.Getuid()) }
)

type netGeoData struct {
	table *geo.Table
	world *geo.Map
}

func loadNetGeo(version string) netGeoData {
	var g netGeoData
	if l, err := datafile.LoadSpec(datafile.DefaultPlaces(datafile.GeoIPKind, false), datafile.GeoIPKind, version); err == nil {
		g.table, _ = geo.ParseGeoIP(l.Raw)
	}
	if l, err := datafile.LoadSpec(datafile.DefaultPlaces(datafile.GeoMapKind, false), datafile.GeoMapKind, version); err == nil {
		g.world, _ = geo.ParseGeoMap(l.Raw)
	}
	return g
}

// netRow is one connection of one app.
type netRow struct {
	App      string `json:"app"`
	BundleID string `json:"bundle_id,omitempty"`
	PID      int    `json:"pid"`
	// Host is empty until the helper supplies names.
	Host        string `json:"host,omitempty"`
	IP          string `json:"ip"`
	Country     string `json:"country,omitempty"`
	CountryName string `json:"country_name,omitempty"`
	Port        uint16 `json:"port"`
	Service     string `json:"service,omitempty"`
	Proto       string `json:"proto"`
	Direction   string `json:"direction"`
	State       string `json:"state,omitempty"`
}

type netReport struct {
	Rows      []netRow `json:"rows"`
	GeoData   bool     `json:"geo_data"`
	Helper    bool     `json:"helper"`
	Unread    int      `json:"unread"`
	Truncated bool     `json:"truncated,omitempty"`
	// Partial counts processes that hold more open files than are read.
	Partial int      `json:"partial,omitempty"`
	Notes   []string `json:"notes"`
}

func newNetCmd(a *app) *cobra.Command {
	var asJSON, watch bool
	cmd := &cobra.Command{
		Use:   "net",
		Short: "Show which apps are connected to which addresses and countries",
		Long: "Lists the network connections of your own apps, grouped by app: address, country, remote port\n" +
			"with its service name, TCP or UDP, outgoing or listening, and state. --watch repeats every 2 seconds\n" +
			"until you stop it. Nothing is stored. Host names need the helper and are not shown here yet.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := a.context()
			g := netGeoLoad(a.version)
			for round := 1; ; round++ {
				rep, err := takeNet(ctx, g)
				if err != nil {
					if ctx.Err() != nil {
						return nil // interrupted: a clean stop
					}
					return err
				}
				if asJSON {
					if watch {
						err = json.NewEncoder(a.stdout).Encode(rep)
					} else {
						err = writeJSON(a.stdout, rep)
					}
					if err != nil {
						return err
					}
				} else {
					if round > 1 {
						fmt.Fprintln(a.stdout)
					}
					printNet(a, rep)
				}
				if !watch || (netMaxRounds > 0 && round >= netMaxRounds) {
					return nil
				}
				if !netWait(ctx, netInterval) {
					return nil
				}
			}
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON (with --watch, one line per round)")
	cmd.Flags().BoolVar(&watch, "watch", false, "repeat every 2 seconds until interrupted")
	return cmd
}

// takeNet reads the processes and their sockets and builds the report.
func takeNet(ctx context.Context, g netGeoData) (netReport, error) {
	snap, err := netProcesses(ctx)
	if err != nil {
		return netReport{}, fmt.Errorf("cannot read the process list: %w", err)
	}
	byPID := map[int]*memory.Row{}
	var pids []int
	uid := netUID()
	for i := range snap.Rows {
		for _, p := range snap.Rows[i].PIDs {
			if p.UID != uid {
				continue // only the caller's own processes, also under sudo
			}
			if _, dup := byPID[p.PID]; !dup {
				byPID[p.PID] = &snap.Rows[i]
				pids = append(pids, p.PID)
			}
		}
	}
	res, err := netSnapshot(pids)
	if err != nil {
		return netReport{}, fmt.Errorf("cannot read the connections: %w", err)
	}
	rep := netReport{Rows: []netRow{}, GeoData: g.table != nil, Unread: res.Unread, Truncated: res.Truncated, Partial: res.PartialPIDs, Notes: []string{}}
	listeners := map[int][]netmon.Conn{}
	for _, c := range res.Conns {
		if c.Proto == "tcp" && c.State == "listen" {
			listeners[c.PID] = append(listeners[c.PID], c)
		}
	}
	for _, c := range res.Conns {
		row, ok := byPID[c.PID]
		if !ok {
			continue
		}
		rep.Rows = append(rep.Rows, makeNetRow(c, row, g, isIncoming(c, listeners[c.PID])))
	}
	sortNetRows(rep.Rows)
	if g.table != nil {
		rep.Notes = append(rep.Notes, netLicenceLine)
	} else {
		rep.Notes = append(rep.Notes, netNoGeoLine)
	}
	rep.Notes = append(rep.Notes, netHelperLine)
	return rep, nil
}

// isIncoming reports whether a TCP connection was accepted by a listener of
// the same process: it is not listening itself and shares a local port with a
// listener on the same local address or a wildcard one.
func isIncoming(c netmon.Conn, listeners []netmon.Conn) bool {
	if c.Proto != "tcp" || c.State == "listen" || c.State == "" {
		return false
	}
	for _, l := range listeners {
		if l.LocalPort == c.LocalPort && (l.LocalIP.IsUnspecified() || l.LocalIP.Unmap() == c.LocalIP.Unmap()) {
			return true
		}
	}
	return false
}

func makeNetRow(c netmon.Conn, owner *memory.Row, g netGeoData, incoming bool) netRow {
	r := netRow{App: owner.Name, BundleID: owner.BundleID, PID: c.PID, Proto: strings.ToUpper(c.Proto), State: c.State}
	ip, port := c.RemoteIP, c.RemotePort
	switch {
	case c.State == "listen":
		r.Direction = "listening"
		ip, port = c.LocalIP, c.LocalPort
	case incoming:
		// The visitor's address, and the port of the service it reached.
		r.Direction = "incoming"
		port = c.LocalPort
	default:
		r.Direction = "outgoing"
	}
	if ip.IsValid() {
		r.IP = ip.Unmap().String()
	}
	r.Port = port
	r.Service = netmon.ServiceName(c.Proto, port)
	if r.Direction != "listening" && g.table != nil {
		if code, ok := g.table.Lookup(ip); ok {
			r.Country = code
			if g.world != nil {
				if country, ok := g.world.Country(code); ok {
					r.CountryName = country.Name
				}
			}
		}
	}
	return r
}

// sortNetRows orders by app, then address, port, protocol and process. No
// time is known for a connection, so "most recent" cannot apply yet.
func sortNetRows(rows []netRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if x, y := strings.ToLower(a.App), strings.ToLower(b.App); x != y {
			return x < y
		}
		if a.App != b.App {
			return a.App < b.App
		}
		if a.BundleID != b.BundleID {
			return a.BundleID < b.BundleID
		}
		if c := compareIP(a.IP, b.IP); c != 0 {
			return c < 0
		}
		if a.Port != b.Port {
			return a.Port < b.Port
		}
		if a.Proto != b.Proto {
			return a.Proto < b.Proto
		}
		if a.Direction != b.Direction {
			return a.Direction < b.Direction
		}
		return a.PID < b.PID
	})
}

func compareIP(a, b string) int {
	x, ex := netip.ParseAddr(a)
	y, ey := netip.ParseAddr(b)
	if ex != nil || ey != nil {
		return strings.Compare(a, b)
	}
	return x.Compare(y)
}

func printNet(a *app, rep netReport) {
	w := a.stdout
	if len(rep.Rows) == 0 {
		fmt.Fprintln(w, "No connections were found.")
	}
	var last string
	for i, r := range rep.Rows {
		key := r.App + "\x00" + r.BundleID
		if i == 0 || key != last {
			n := 0
			for _, o := range rep.Rows[i:] {
				if o.App+"\x00"+o.BundleID != key {
					break
				}
				n++
			}
			if i > 0 {
				fmt.Fprintln(w)
			}
			fmt.Fprintf(w, "%s (%s)\n", visible(r.App), plural(n, "connection"))
			last = key
		}
		host := "no name"
		if r.Host != "" {
			host = visible(r.Host)
		}
		country := ""
		if r.Country != "" {
			country = r.Country
			if r.CountryName != "" {
				country += " " + visible(r.CountryName)
			}
		}
		port := fmt.Sprintf("%d", r.Port)
		if r.Service != "" {
			port += " " + r.Service
		}
		fmt.Fprintf(w, "  %-8s  %-39s  %-22s  %-18s  %-3s %-9s  %s\n", host, r.IP, country, port, r.Proto, r.Direction, r.State)
	}
	if rep.Unread == 1 {
		fmt.Fprintln(w, "\n1 process could not be read, so its sockets are not listed.")
	} else if rep.Unread > 1 {
		fmt.Fprintf(w, "\n%d processes could not be read, so their sockets are not listed.\n", rep.Unread)
	}
	if rep.Partial > 0 {
		fmt.Fprintf(w, "\n%s more open files than are read, so some of their connections may be missing.\n",
			map[bool]string{true: "1 process has", false: fmt.Sprintf("%d processes have", rep.Partial)}[rep.Partial == 1])
	} else if rep.Truncated {
		fmt.Fprintln(w, "\nThe list stopped at its limit, so some connections are missing.")
	}
	fmt.Fprintln(w)
	for _, n := range rep.Notes {
		fmt.Fprintln(w, n)
	}
}
