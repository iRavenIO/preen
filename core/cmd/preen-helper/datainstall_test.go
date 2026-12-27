//go:build preentest

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/firewall"
	"github.com/iRavenIO/preen/core/geo"
	"github.com/iRavenIO/preen/core/helper"
	"github.com/iRavenIO/preen/core/helper/fwlists"
	"github.com/iRavenIO/preen/core/netview"
	"github.com/iRavenIO/preen/core/records"
)

// logEng is an engine with a log, as the real one.
type logEng struct {
	fakeEng
	store *records.Store
}

func (e logEng) Records() *records.Store { return e.store }

// failingPF is pfctl that refuses while fail is set.
type failingPF struct {
	pfStandIn
	fail atomic.Bool
}

func (p *failingPF) Run(ctx context.Context, args []string) (string, string, int, error) {
	if p.fail.Load() {
		return "", "pfctl: no", 1, nil
	}
	return p.pfStandIn.Run(ctx, args)
}

// updateRig is the program with the real firewall service, its data folder, its
// rules and root's log in temporary folders.
type updateRig struct {
	*rig
	key         ed25519.PrivateKey
	slot, fwDir string
	pf          *failingPF
	log         *records.Store
	cities      *cityWatch
	c           *helper.Client
}

func newUpdateRig(t *testing.T, st firewall.State) *updateRig {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(datafile.SetForTest(pub, ""))
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u := &updateRig{rig: newRig(t, "00000100"), key: key, slot: filepath.Join(base, "slot"), fwDir: filepath.Join(base, "firewall"), pf: &failingPF{}}
	if err := os.Mkdir(u.slot, 0o755); err != nil {
		t.Fatal(err)
	}
	u.dir = filepath.Join(base, "root/Library/Application Support/preen")
	if u.log, err = records.Open(u.dir); err != nil {
		t.Fatal(err)
	}
	places := func(string) datafile.Places { return datafile.Places{Slot: u.slot} }
	city := places(datafile.GeoCityKind)
	oldGeo := rootGeoPlaces
	rootGeoPlaces = places
	reloadRootGeo()
	t.Cleanup(func() { rootGeoPlaces = oldGeo; reloadRootGeo() })
	u.cities = &cityWatch{stamp: func() string { return cityStamp(city) },
		load: func() (*geo.Cities, error) { return loadCities(city, "0.15.0") }}
	u.d.engine = func() (helper.Engine, string, error) { return logEng{store: u.log}, u.dir, nil }
	u.d.dataPlaces, u.d.cities, u.d.refresh = places, u.cities, time.Hour
	u.d.names = func() nameReader { return &fakeNames{} }
	file := filepath.Join(base, "firewall.json")
	if err := firewall.Save(file, st); err != nil {
		t.Fatal(err)
	}
	u.d.firewall = func(nr nameReader) fwService {
		s := newFirewall(nr, u.pf, file, u.fwDir, filepath.Join(u.fwDir, "learned.json"), "0.15.0")
		s.Keep = nil
		s.Lists = fwlists.Lists(places, "0.15.0")
		s.Damaged = fwlists.Damaged(places, "0.15.0")
		s.Inputs, s.InputsProblem = countryInputs("0.15.0", u.cities), u.cities.Problem
		return s
	}
	return u
}

func (u *updateRig) header(kind string, version int64) datafile.Header {
	return datafile.Header{Kind: kind, Version: version, Created: time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC), MinPreen: "0.3.0"}
}

func (u *updateRig) list(version int64, domain string) []byte {
	u.t.Helper()
	b, err := datafile.EncodeRaw(u.header("blocklist-malware", version), []byte(`{"name":"M","source":"S","licence":"MIT","domains":["`+domain+`"]}`), u.key)
	if err != nil {
		u.t.Fatal(err)
	}
	return b
}

// city is a city table in which San Francisco holds the /8 of first.
func (u *updateRig) city(version int64, first uint32) []byte {
	u.t.Helper()
	pool := append([]byte{0, 2, 'C', 'A', 13}, "San Francisco"...)
	b := []byte("AVGC\x01" + "2026-12 ")
	for _, v := range []uint32{2, uint32(len(pool)), 3, 1} {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	b = append(b, 'Z', 'Z', 0, 0, 0, 0, 0, 0, 0, 0, 0x80, 0, 0, 0, 0x80, 0, 0, 0)
	b = append(b, 'U', 'S', 0, 0, 0, 1, 0, 0, 0, 4)
	lon := int32(-1224194)
	b = binary.BigEndian.AppendUint32(b, 377749)
	b = binary.BigEndian.AppendUint32(b, uint32(lon))
	b = append(b, pool...)
	for _, v := range []uint32{0, first << 24, (first + 1) << 24, 0, 1, 0} {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	b = binary.BigEndian.AppendUint64(b, 0)
	body, err := geo.BuildCity(binary.BigEndian.AppendUint32(b, 0))
	if err != nil {
		u.t.Fatal(err)
	}
	out, err := datafile.EncodePlain(u.header(datafile.GeoCityKind, version), body, u.key)
	if err != nil {
		u.t.Fatal(err)
	}
	return out
}

func (u *updateRig) put(kind string, b []byte) {
	u.t.Helper()
	if err := os.WriteFile(filepath.Join(u.slot, kind+".pdat"), b, 0o644); err != nil {
		u.t.Fatal(err)
	}
}

func (u *updateRig) install(kind string, b []byte) map[string]any {
	u.t.Helper()
	sum := sha256.Sum256(b)
	m := ask(u.t, u.c, fmt.Sprintf(`{"op":"data_begin","kind":%q,"size":%d,"sha256":%q}`, kind, len(b), hex.EncodeToString(sum[:])))
	token, ok := m["token"].(string)
	if !ok {
		u.t.Fatalf("begin: %v", m)
	}
	for i := 0; len(b) > 0; i++ {
		n := min(len(b), helper.MaxDataPart)
		if m := ask(u.t, u.c, fmt.Sprintf(`{"op":"data_part","token":%q,"index":%d,"bytes":%q}`, token, i, base64.StdEncoding.EncodeToString(b[:n]))); m["type"] != "data_part" {
			u.t.Fatalf("part: %v", m)
		}
		b = b[n:]
	}
	return ask(u.t, u.c, `{"op":"data_end","token":"`+token+`"}`)
}

func (u *updateRig) table() string {
	u.t.Helper()
	b, err := os.ReadFile(filepath.Join(u.fwDir, firewall.TableOut+".table"))
	if err != nil {
		u.t.Fatal(err)
	}
	return string(b)
}

// A new list is in pf at once, with no restart and no wait for the next refresh,
// and the install is in root's log.
func TestInstalledListIsInForceAtOnce(t *testing.T) {
	u := newUpdateRig(t, firewall.State{Version: 1, Enabled: true, Lists: map[string]bool{"malware": true}})
	u.put("blocklist-malware", u.list(5, "old.example"))
	u.start(context.Background())
	u.c = u.dial(100)
	if strings.Contains(u.table(), "93.184.216.34") {
		t.Fatal("the address is blocked before the new list")
	}
	if m := u.install("blocklist-malware", u.list(6, "example.com")); m["type"] != "data_installed" || m["loaded"] != true || m["version"] != 6.0 {
		t.Fatalf("%v", m)
	}
	if !strings.Contains(u.table(), "93.184.216.34") {
		t.Errorf("the new list is not in force: %q", u.table())
	}
	b, err := os.ReadFile(u.log.LogPath())
	if err != nil || strings.Count(string(b), `"action":"data-install"`) != 2 || !strings.Contains(string(b), `"state":"done"`) {
		t.Errorf("log %s %v", b, err)
	}
	u.exit(u.c)
}

// pf refuses the new rules: the answer says so, and the next refresh tries
// again.
func TestInstalledListThatPFRefusesIsSaid(t *testing.T) {
	u := newUpdateRig(t, firewall.State{Version: 1, Enabled: true, Lists: map[string]bool{"malware": true}})
	u.put("blocklist-malware", u.list(5, "old.example"))
	u.start(context.Background())
	u.c = u.dial(100)
	u.pf.fail.Store(true)
	m := u.install("blocklist-malware", u.list(6, "example.com"))
	if m["type"] != "data_installed" || m["loaded"] != false || m["problem"] == nil || strings.Contains(fmt.Sprint(m), u.fwDir) {
		t.Fatalf("%v", m)
	}
	if m := ask(t, u.c, `{"op":"fw_list"}`); m["error"] == nil {
		t.Errorf("the state does not say it: %v", m)
	}
	u.pf.fail.Store(false)
	u.exit(u.c)
}

// A new city table is in pf at once, also while no rule needs host names, and
// the history sees it.
func TestInstalledCityTableIsMappedAnew(t *testing.T) {
	off := map[string]bool{}
	for _, id := range firewall.ListIDs() {
		off[id] = false
	}
	rule := firewall.Rule{ID: firewall.NewID(), Action: firewall.Block, Kind: firewall.KindCity, Value: "US/San Francisco", Direction: firewall.Out}
	u := newUpdateRig(t, firewall.State{Version: 1, Enabled: true, Lists: off, Rules: []firewall.Rule{rule}})
	u.put(datafile.GeoCityKind, u.city(5, 8))
	u.start(context.Background())
	u.c = u.dial(100)
	if !strings.Contains(u.table(), "8.0.0.0/8") {
		t.Fatalf("table %q", u.table())
	}
	if m := u.install(datafile.GeoCityKind, u.city(6, 20)); m["type"] != "data_installed" || m["loaded"] != true {
		t.Fatalf("%v", m)
	}
	if got := u.table(); !strings.Contains(got, "20.0.0.0/8") || strings.Contains(got, "8.0.0.0/8\n") {
		t.Errorf("table %q", got)
	}
	if name, _, _, ok := withCities(netview.Geo{}, u.cities).CityPoint(netip.MustParseAddr("20.1.2.3")); !ok || name != "San Francisco" {
		t.Errorf("the history finds %q %v", name, ok)
	}
	u.exit(u.c)
}

// geoip is a country table in which the United States starts at 8.8.0.0.
func (u *updateRig) geoip(version int64, key ed25519.PrivateKey) []byte {
	u.t.Helper()
	b := []byte("AVGI\x01" + "2026-12 ")
	b = binary.BigEndian.AppendUint16(b, 2)
	b = append(b, "ZZUS"...)
	for _, v := range []uint32{2, 1, 0, 0x08080000} {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	b = append(b, 0, 1)
	b = binary.BigEndian.AppendUint64(b, 0)
	out, err := datafile.EncodeRaw(u.header(datafile.GeoIPKind, version), append(b, 0), key)
	if err != nil {
		u.t.Fatal(err)
	}
	return out
}

// A country rule that waits for its table is not enforced and says why. A table
// with a wrong signature changes nothing; a good one is in pf at once.
func TestCountryRuleStartsWhenTheTableIsInstalled(t *testing.T) {
	off := map[string]bool{}
	for _, id := range firewall.ListIDs() {
		off[id] = false
	}
	rule := firewall.Rule{ID: firewall.NewID(), Action: firewall.Block, Kind: firewall.KindCountry, Value: "US", Direction: firewall.Out}
	u := newUpdateRig(t, firewall.State{Version: 1, Enabled: true, Lists: off, Rules: []firewall.Rule{rule}})
	u.start(context.Background())
	u.c = u.dial(100)
	if m := ask(t, u.c, `{"op":"fw_list"}`); !strings.Contains(fmt.Sprint(m), firewall.ReasonWaitingData) {
		t.Fatalf("the rule does not wait: %v", m)
	}
	// A table that is there and cannot be used is damaged, not awaited.
	bad := filepath.Join(u.slot, "geoip.pdat")
	if err := os.MkdirAll(u.slot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if m := ask(t, u.c, `{"op":"fw_list"}`); !strings.Contains(fmt.Sprint(m), firewall.ReasonDamagedData) || strings.Contains(fmt.Sprint(m), firewall.ReasonWaitingData) {
		t.Errorf("a damaged table: %v", m)
	}
	if err := os.Remove(bad); err != nil {
		t.Fatal(err)
	}
	_, other, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if m := u.install(datafile.GeoIPKind, u.geoip(5, other)); m["type"] == "data_installed" {
		t.Fatalf("a table signed by another key was installed: %v", m)
	}
	if _, err := os.Stat(filepath.Join(u.slot, "geoip.pdat")); !os.IsNotExist(err) {
		t.Fatalf("the refused table is in place: %v", err)
	}
	if m := u.install(datafile.GeoIPKind, u.geoip(5, u.key)); m["type"] != "data_installed" || m["loaded"] != true {
		t.Fatalf("%v", m)
	}
	if got := u.table(); !strings.Contains(got, "8.8.0.0") {
		t.Errorf("table %q", got)
	}
	if m := ask(t, u.c, `{"op":"fw_list"}`); strings.Contains(fmt.Sprint(m), firewall.ReasonWaitingData) {
		t.Errorf("still waiting: %v", m)
	}
	u.exit(u.c)
}

// A file that needs a newer Preen is refused: the helper judges it by its
// version, not by its build number.
func TestInstallRefusesAFileThatNeedsANewerPreen(t *testing.T) {
	u := newUpdateRig(t, firewall.State{Version: 1})
	u.start(context.Background())
	u.c = u.dial(100)
	h := u.header("blocklist-malware", 6)
	h.MinPreen = "0.16.0"
	b, err := datafile.EncodeRaw(h, []byte(`{"name":"M","source":"S","licence":"MIT","domains":["example.com"]}`), u.key)
	if err != nil {
		t.Fatal(err)
	}
	if m := u.install("blocklist-malware", b); m["type"] == "data_installed" || !strings.Contains(fmt.Sprint(m), "too-new") {
		t.Fatalf("%v", m)
	}
	if _, err := os.Stat(filepath.Join(u.slot, "blocklist-malware.pdat")); !os.IsNotExist(err) {
		t.Errorf("the refused file is in place: %v", err)
	}
	u.exit(u.c)
}

func TestAHelperWithoutAVersionIsTheOldest(t *testing.T) {
	for _, v := range []string{"", "dev", "gcf606d86", "00000100"} {
		if got := dataVersion(v); got != "0.0.0" {
			t.Errorf("%q: %q", v, got)
		}
	}
	if got := dataVersion("v0.15.0-12-gcf606d86"); got != "v0.15.0-12-gcf606d86" {
		t.Errorf("got %q", got)
	}
}

// The next load of the malware rules reads the installed file.
func TestInstalledMalwareRulesAreRead(t *testing.T) {
	u := newUpdateRig(t, firewall.State{Version: 1})
	u.start(context.Background())
	u.c = u.dial(100)
	h := u.header(datafile.MalwareKind, 9)
	h.Count = 1
	b, err := datafile.Encode(h, []json.RawMessage{json.RawMessage(`{"id":"e1","family":"F","severity":"malware","desc":"d","hash":"` + strings.Repeat("ab", 32) + `"}`)}, u.key)
	if err != nil {
		t.Fatal(err)
	}
	if m := u.install(datafile.MalwareKind, b); m["type"] != "data_installed" || m["loaded"] != true {
		t.Fatalf("%v", m)
	}
	l, err := datafile.Load(u.d.dataPlaces(datafile.MalwareKind), datafile.MalwareKind, "", datafile.MalwareValidator)
	if err != nil || l.Header.Version != 9 {
		t.Errorf("version %d %v", l.Header.Version, err)
	}
	u.exit(u.c)
}

// An engine with no log, or a log folder that is in no home, gives no receiver:
// nothing is installed that is not recorded.
func TestNoReceiverWithoutALog(t *testing.T) {
	u := newUpdateRig(t, firewall.State{Version: 1})
	if _, err := dataInstall(u.d, fakeEng{}, u.dir, nil); err == nil {
		t.Error("a receiver without a log")
	}
	if _, err := dataInstall(u.d, logEng{store: u.log}, u.slot, nil); err == nil {
		t.Error("a receiver without a home")
	}
}
