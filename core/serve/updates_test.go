//go:build preentest

package serve

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/updates"
)

type updatesStandIn = func(context.Context, string, func(int, int)) (updates.List, error)

func updServer(t *testing.T, f updatesStandIn) (*client, *server) {
	t.Helper()
	s := testServer(&fakeEngine{})
	s.updatesStandIn = f
	s.now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	c := start(t, s)
	c.hello()
	return c, s
}

func gives(list updates.List) updatesStandIn {
	return func(context.Context, string, func(int, int)) (updates.List, error) {
		list.Apps = slices.Clone(list.Apps)
		return list, nil
	}
}

// row is an app with words that must never reach the window.
func row(name string, state updates.State, rel *updates.Release) updates.Result {
	return updates.Result{State: state, Release: rel, App: updates.App{
		Name: name, Path: "/Applications/" + name + ".app", BundleID: "com.example." + name,
		Version: "1.0", Build: "100", Source: updates.SourceSparkle,
		Feed: "https://secret-feed.example/appcast", PublicKey: "SECRETKEY",
	}}
}

func newRelease(version, build string) *updates.Release {
	return &updates.Release{Version: version, Build: build, Archive: "https://secret-archive.example/a.zip",
		Length: 1234, Signature: "SECRETSIGNATURE"}
}

// raw gives the next line as the bytes that were written.
func raw(t *testing.T, c *client) []byte {
	t.Helper()
	select {
	case l := <-c.sink.lines:
		return l
	case <-time.After(90 * time.Second):
		t.Fatal("no line")
		return nil
	}
}

func check(c *client, req string) { c.send(`{"type":"updates_check","request_id":"` + req + `"}`) }

// updList asks for a check and gives its answer and the bytes of it.
func updList(t *testing.T, c *client, req string) (updatesEvent, string) {
	t.Helper()
	check(c, req)
	l := raw(t, c)
	var ev updatesEvent
	if err := json.Unmarshal(l, &ev); err != nil || ev.Type != "updates" || ev.RequestID != req {
		t.Fatalf("%s %v", l, err)
	}
	return ev, string(l)
}

// The developer and a major upgrade go with the rows that can be updated, and a
// proxy has its own code.
func TestUpdatesDeveloperMajorAndProxy(t *testing.T) {
	newer := row("Tool", updates.StateNewer, newRelease("3.0", "300"))
	newer.Release.Major, newer.Developer = true, "Example Ltd"
	inApp := row("Other", updates.StateNewerInApp, &updates.Release{Version: "2.0", Build: "200"})
	c, _ := updServer(t, gives(updates.List{Apps: []updates.Result{
		row("Far", updates.StateNotForThisMac, &updates.Release{Version: "4.0", Build: "400"}), inApp, newer,
	}}))
	ev, line := updList(t, c, "u1")
	var got []string
	for _, a := range ev.Apps {
		got = append(got, a.State+" "+a.NewVersion+" "+a.Developer+" "+strconv.FormatBool(a.Major))
	}
	want := []string{"newer 3.0 Example Ltd true", "newer-in-app 2.0  false", "not-for-this-mac 4.0  false"}
	if !slices.Equal(got, want) || strings.Count(line, `"major"`) != 1 || strings.Count(line, `"developer"`) != 1 {
		t.Error(got, line)
	}

	c, _ = updServer(t, func(context.Context, string, func(int, int)) (updates.List, error) {
		return updates.List{}, updates.ErrProxy
	})
	check(c, "p")
	if l := string(raw(t, c)); !strings.Contains(l, `"code":"updates-proxy"`) {
		t.Error(l)
	}
}

func TestUpdatesOrderStatesAndSecrets(t *testing.T) {
	store := row("Store", updates.StateStore, nil)
	store.Source = updates.SourceStore
	c, s := updServer(t, gives(updates.List{Cut: true, Apps: []updates.Result{
		row("None", updates.StateCannotCheck, nil),
		store,
		row("Cur", updates.StateCurrent, nil),
		row("Plain", updates.StateNotSecure, nil),
		row("Bad", updates.StateFailed, nil),
		row("Later", updates.StateNeedsNewerMacOS, newRelease("3.0", "300")),
		row("zebra", updates.StateNewer, newRelease("2.0", "200")),
		row("Apple", updates.StateNewer, newRelease("1.0", "101")),
	}}))
	ev, line := updList(t, c, "u1")
	var got []string
	for _, a := range ev.Apps {
		got = append(got, a.Name+" "+a.State)
	}
	want := []string{"Apple newer", "zebra newer", "Later needs-newer-macos", "Bad failed", "Plain not-secure",
		"Cur current", "Store store", "None cannot-check"}
	if !slices.Equal(got, want) || !ev.Cut || ev.CheckedAt != "2026-01-02T03:04:05Z" {
		t.Error(got, ev.Cut, ev.CheckedAt)
	}
	// The same version with another build names both builds.
	same := ev.Apps[0]
	if same.Version != "1.0 (100)" || same.NewVersion != "1.0 (101)" || same.Size != 1234 || same.Source != "sparkle" ||
		same.Path != "/Applications/Apple.app" || same.BundleID != "com.example.Apple" {
		t.Errorf("%+v", same)
	}
	if other := ev.Apps[1]; other.Version != "1.0" || other.NewVersion != "2.0" {
		t.Errorf("%+v", other)
	}
	if strings.Count(line, `"new_version"`) != 3 || strings.Count(line, `"size"`) != 3 {
		t.Error("only a release has a new version and a size:", line)
	}
	for _, secret := range []string{"secret-feed", "secret-archive", "SECRET", "https://", "signature", "feed", "archive", "key"} {
		if strings.Contains(line, secret) {
			t.Errorf("the window got %q: %s", secret, line)
		}
	}
	p, ok := s.updatePickOf(same.ID)
	if !ok || p.path != "/Applications/Apple.app" || p.bundleID != "com.example.Apple" || p.build != "100" ||
		p.release == nil || *p.release != *newRelease("1.0", "101") {
		t.Errorf("%v %+v", ok, p)
	}
	if _, ok := s.updatePickOf("u0000-0"); ok {
		t.Error("an unknown id is known")
	}
}

func TestUpdatesEmptyAndHostile(t *testing.T) {
	list := updates.List{}
	c, s := updServer(t, func(ctx context.Context, home string, _ func(int, int)) (updates.List, error) {
		if home != "/fake/home" {
			t.Error("home", home)
		}
		return list, nil
	})
	if _, line := updList(t, c, "u1"); !strings.Contains(line, `"apps":[]`) {
		t.Error(line)
	}
	long := strings.Repeat("é", 2000)
	a := row("x", updates.StateNewer, newRelease("9\x07"+long, "9"))
	a.Name, a.BundleID, a.Version, a.Path = "a\nb\u202e"+long, long, long, "/Applications/a\u202eb.app"
	b := row("y", updates.StateCurrent, nil)
	b.Name = "\x00"
	list = updates.List{Apps: []updates.Result{a, b}}
	ev, _ := updList(t, c, "u2")
	h := ev.Apps[0]
	for _, text := range []string{h.Name, h.BundleID, h.Version, h.NewVersion} {
		if strings.ContainsAny(text, "\n\x07\u202e") || len(text) > maxExtensionBytes {
			t.Errorf("%d bytes: %q", len(text), text)
		}
	}
	if h.Path != "" || ev.Apps[1].Name == "" {
		t.Errorf("%q %q", h.Path, ev.Apps[1].Name)
	}
	// The path that is kept is the real one.
	if p, _ := s.updatePickOf(h.ID); p.path != a.Path {
		t.Errorf("%q", p.path)
	}
}

func TestUpdatesIDsOfOldAndNewList(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	var calls atomic.Int32
	c, s := updServer(t, func(ctx context.Context, _ string, _ func(int, int)) (updates.List, error) {
		switch calls.Add(1) {
		case 1:
		case 3:
			return updates.List{}, errors.New("cannot read /Users/someone/Applications")
		default:
			entered <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				return updates.List{}, ctx.Err()
			}
		}
		return updates.List{Apps: []updates.Result{row("a", updates.StateCurrent, nil)}}, nil
	})
	first, _ := updList(t, c, "u1")
	old := first.Apps[0].ID
	known := func(id string, want bool, when string) {
		t.Helper()
		if _, ok := s.updatePickOf(id); ok != want {
			t.Errorf("%s: id known = %t", when, ok)
		}
	}

	check(c, "u2")
	<-entered
	known(old, true, "while the next check runs")
	check(c, "u3")
	if e := c.next(); e.str("code") != codeUpdatesBusy || e.str("request_id") != "u3" {
		t.Fatal(e)
	}
	c.send(`{"type":"cancel","request_id":"k","target":"u2"}`)
	if e := c.next(); e.str("code") != codeCancelled || e.str("request_id") != "u2" {
		t.Fatal(e)
	}
	known(old, true, "after a cancel")

	check(c, "u4")
	line := string(raw(t, c))
	if !strings.Contains(line, codeUpdatesFailed) || strings.Contains(line, "/") {
		t.Fatal(line)
	}
	known(old, true, "after a failure")

	check(c, "u5")
	<-entered
	close(release)
	var second updatesEvent
	if err := json.Unmarshal(raw(t, c), &second); err != nil || len(second.Apps) != 1 {
		t.Fatal(second, err)
	}
	known(old, false, "after a new list")
	known(second.Apps[0].ID, true, "the new one")
	_ = c.finish()
	if log := c.errw.String(); strings.Contains(log, "someone") || strings.Contains(log, "/Applications") {
		t.Error("the log names a path:", log)
	}
}

func TestUpdatesProgress(t *testing.T) {
	c, _ := updServer(t, func(_ context.Context, _ string, progress func(int, int)) (updates.List, error) {
		progress(1, 3)
		progress(2, 3) // too soon after the first
		time.Sleep(updatesProgressEvery + 20*time.Millisecond)
		progress(3, 3)
		return updates.List{}, nil
	})
	check(c, "u1")
	for _, done := range []int{1, 3} {
		want := `{"type":"updates_progress","request_id":"u1","done":` + strconv.Itoa(done) + `,"total":3}`
		if got := strings.TrimSpace(string(raw(t, c))); got != want {
			t.Error(got)
		}
	}
	if e := c.next(); e.str("type") != "updates" {
		t.Error(e)
	}
}

func TestUpdatesRefused(t *testing.T) {
	var calls atomic.Int32
	c, s := updServer(t, func(context.Context, string, func(int, int)) (updates.List, error) {
		calls.Add(1)
		return updates.List{}, nil
	})
	c.send(`{"type":"updates_check","request_id":"u1","item":"x"}`)
	if e := c.next(); e.str("code") != codeBadRequest {
		t.Error(e)
	}
	s.uid = func() uint32 { return 0 }
	check(c, "u2")
	if e := c.next(); e.str("code") != codeUpdatesAsRoot {
		t.Error(e)
	}
	if calls.Load() != 0 {
		t.Error("the servers were asked", calls.Load())
	}
}

// Nothing but updates_check asks a server.
func TestNoOtherRequestChecksUpdates(t *testing.T) {
	var calls atomic.Int32
	s := testServer(&fakeEngine{scan: func(context.Context, []string, func(scanner.Item)) (*scanner.Session, error) {
		return nil, errors.New("no scan in this test")
	}})
	s.updatesStandIn = func(context.Context, string, func(int, int)) (updates.List, error) {
		calls.Add(1)
		return updates.List{}, nil
	}
	c := start(t, s)
	c.hello()
	for i, typ := range []string{"status", "scan", "startup", "memory", "vitals", "roots", "helper_state", "wifi_list", "permissions"} {
		c.send(`{"type":"` + typ + `","request_id":"r` + strconv.Itoa(i) + `"}`)
	}
	c.send(`{"type":"scan","request_id":"o","overview":true}`)
	time.Sleep(500 * time.Millisecond)
	_ = c.finish()
	if calls.Load() != 0 {
		t.Error("asked", calls.Load())
	}
	// And in the source: one file calls the check, one line makes the client.
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), ".checkUpdates(") && f != "updates.go" ||
			strings.Contains(string(b), "updates.New(") && f != "updates_release.go" ||
			strings.Contains(string(b), "s.updatesCheck(") && f != "serve.go" {
			t.Error(f, "can ask a server")
		}
	}
}

func TestUpdatesCapability(t *testing.T) {
	c := start(t, testServer(&fakeEngine{}))
	c.send(`{"type":"hello","request_id":"h","protocol":1}`)
	if line := string(raw(t, c)); !strings.Contains(line, `"updates-check"`) {
		t.Error(line)
	}
}
