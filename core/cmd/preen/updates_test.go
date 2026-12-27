//go:build preentest

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/updates"
)

func standIn(t *testing.T, list updates.List, err error) *int {
	t.Helper()
	calls := 0
	updatesStandIn = func(context.Context, string) (updates.List, error) {
		calls++
		l := list
		l.Apps = slices.Clone(l.Apps)
		return l, err
	}
	t.Cleanup(func() { updatesStandIn = nil })
	return &calls
}

func updatesRun(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	fakeHome(t)
	var out, errw bytes.Buffer
	a := newApp(strings.NewReader(""), &out, &errw)
	a.isRoot = func() bool { return false }
	a.clock = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	code := a.execute(append([]string{"updates"}, args...))
	return code, out.String(), errw.String()
}

func updRow(name string, state updates.State, rel *updates.Release) updates.Result {
	return updates.Result{State: state, Release: rel, App: updates.App{Name: name, Path: "/Applications/" + name + ".app",
		Version: "1.0", Build: "100", Source: updates.SourceSparkle, Feed: "https://secret.example/feed", PublicKey: "SECRET"}}
}

func everyState() updates.List {
	rel := func(v, b string, n int64) *updates.Release {
		return &updates.Release{Version: v, Build: b, Length: n, Archive: "https://secret.example/a.zip", Signature: "SECRET"}
	}
	return updates.List{Apps: []updates.Result{
		updRow("Store", updates.StateStore, nil),
		updRow("None", updates.StateCannotCheck, nil),
		updRow("Cur", updates.StateCurrent, nil),
		updRow("Cur two", updates.StateCurrent, nil),
		updRow("Plain", updates.StateNotSecure, nil),
		updRow("Bad", updates.StateFailed, nil),
		updRow("Later", updates.StateNeedsNewerMacOS, rel("3.0", "300", 0)),
		updRow("Inside", updates.StateNewerInApp, rel("4.0", "400", 0)),
		updRow("Far", updates.StateNotForThisMac, rel("5.0", "500", 0)),
		updRow("Zed", updates.StateNewer, rel("2.0", "200", 12_300_000)),
		updRow("evil\u202ename\x1b[31m", updates.StateNewer, rel("1.0", "101", 0)),
	}}
}

// recorded compares got with testdata/name.
func recorded(t *testing.T, name, got string) {
	t.Helper()
	if *update {
		if err := os.WriteFile("testdata/"+name, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile("testdata/" + name)
	if err != nil || got != string(want) {
		t.Errorf("%s: %v\n%s", name, err, got)
	}
}

func TestUpdatesCommandStates(t *testing.T) {
	standIn(t, everyState(), nil)
	code, out, errw := updatesRun(t)
	if code != exitOK || errw != updatesNotice+"\n" {
		t.Fatal(code, errw)
	}
	recorded(t, "updates.txt", out)
	_, all, _ := updatesRun(t, "--all")
	recorded(t, "updates-all.txt", all)
	for _, s := range []string{out, all} {
		if strings.Contains(s, "All apps") || strings.ContainsAny(s, "\u202e\x1b") || strings.Contains(s, "secret") {
			t.Error(s)
		}
	}
}

func TestUpdatesCommandNeverClaimsTooMuch(t *testing.T) {
	for _, state := range []updates.State{updates.StateNewerInApp, updates.StateNotForThisMac, updates.StateNeedsNewerMacOS, updates.StateFailed, updates.StateNotSecure, updates.StateStore, updates.StateCannotCheck} {
		standIn(t, updates.List{Apps: []updates.Result{updRow("a", updates.StateCurrent, nil), updRow("b", state, nil)}}, nil)
		_, out, _ := updatesRun(t)
		if strings.Contains(out, "All apps") || !strings.Contains(out, "1 app: up to date\n") || strings.Count(out, "up to date") != 1 {
			t.Errorf("%s: %s", state, out)
		}
		// A newer version that a line below names is not denied above it.
		named := state == updates.StateNewerInApp || state == updates.StateNotForThisMac || state == updates.StateNeedsNewerMacOS
		if named == strings.Contains(out, "No newer version was found.") {
			t.Errorf("%s: %s", state, out)
		}
	}
	current := []updates.Result{updRow("a", updates.StateCurrent, nil)}
	standIn(t, updates.List{Apps: current}, nil)
	if _, out, _ := updatesRun(t); !strings.HasPrefix(out, "All apps are up to date.\n") {
		t.Error(out)
	}
	standIn(t, updates.List{Apps: current, Cut: true}, nil)
	if _, out, _ := updatesRun(t); strings.Contains(out, "All apps") || !strings.Contains(out, "There are more than 500 apps. The rest were not checked.\n") {
		t.Error(out)
	}
	standIn(t, updates.List{}, nil)
	if code, out, _ := updatesRun(t); code != exitOK || out != "Preen found no app to check.\n" {
		t.Error(code, out)
	}
}

func TestUpdatesCommandJSON(t *testing.T) {
	standIn(t, everyState(), nil)
	code, out, errw := updatesRun(t, "--json")
	var got jsonUpdates
	if err := json.Unmarshal([]byte(out), &got); err != nil || code != exitOK || errw != updatesNotice+"\n" {
		t.Fatal(err, code, errw)
	}
	if len(got.Apps) != 11 || got.Apps[0].State != "newer" || got.CheckedAt != "2026-01-02T03:04:05Z" || strings.Contains(out, "secret") || strings.Contains(out, "SECRET") {
		t.Error(out)
	}
}

func TestUpdatesCommandFailsAndRefuses(t *testing.T) {
	standIn(t, updates.List{}, errors.New("cannot read /Users/someone"))
	code, out, errw := updatesRun(t)
	if code != exitError || out != "" || strings.Contains(errw, "someone") {
		t.Error(code, out, errw)
	}

	calls := standIn(t, everyState(), nil)
	var o, e bytes.Buffer
	a := newApp(strings.NewReader(""), &o, &e)
	a.isRoot = func() bool { return true }
	if code := a.execute([]string{"updates"}); code != exitError || *calls != 0 || o.Len() != 0 || !strings.Contains(e.String(), "as root") {
		t.Error(code, *calls, o.String(), e.String())
	}

	ctx, cancel := context.WithCancel(context.Background())
	updatesStandIn = func(ctx context.Context, _ string) (updates.List, error) {
		cancel() // Ctrl-C while the servers are asked
		<-ctx.Done()
		return updates.List{}, ctx.Err()
	}
	o.Reset()
	e.Reset()
	a = newApp(strings.NewReader(""), &o, &e)
	a.isRoot = func() bool { return false }
	a.ctx = ctx
	if code := a.execute([]string{"updates"}); code != exitError || o.Len() != 0 || !strings.Contains(e.String(), "stopped") {
		t.Error(code, o.String(), e.String())
	}
}

func TestUpdatesCommandProxy(t *testing.T) {
	standIn(t, updates.List{}, updates.ErrProxy)
	code, out, errw := updatesRun(t)
	if code != exitError || out != "" || !strings.Contains(errw, updatesProxy) {
		t.Error(code, out, errw)
	}
}

func TestUpdatesHelp(t *testing.T) {
	calls := standIn(t, updates.List{}, nil)
	code, out, _ := updatesRun(t, "--help")
	if code != exitOK || *calls != 0 {
		t.Fatal(code, *calls)
	}
	recorded(t, "updates-help.txt", out)
}
