//go:build preentest

package maintain

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/maintain/maintaintest"
)

// slow is a tool that takes a moment and leaves a mark when it was let end.
const slow = `/bin/sleep 1; : > "$D/ended"` + "\n"

// cancelDuring cancels once the fake has run the given number of tools.
func cancelDuring(f *maintaintest.Fake, calls int) context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		defer cancel()
		for i := 0; i < 500 && len(f.Calls()) < calls; i++ {
			time.Sleep(10 * time.Millisecond)
		}
	}()
	return ctx
}

func ended(f *maintaintest.Fake) bool {
	_, err := os.Stat(filepath.Join(f.Dir, "ended"))
	return err == nil
}

func TestACancelDoesNotKillAToolThatRuns(t *testing.T) {
	f := maintaintest.New(t)
	f.Set("dscacheutil", slow)
	state, _ := FlushDNS(cancelDuring(f, 1))
	if state != StateUnknown || !ended(f) || len(f.Calls()) != 1 {
		t.Fatalf("dns: %s, ended %v, %q", state, ended(f), f.Calls())
	}

	f = maintaintest.New(t)
	f.Set("mdutil", `[ "$1" = -s ] && { /bin/cat "$D/spotlight"; exit 0; }`+"\n"+slow+`/bin/cat "$D/spotlight"`+"\n")
	state, err := ReindexSpotlight(cancelDuring(f, 2))
	if state != StateDone || err != nil || !ended(f) {
		t.Fatalf("spotlight: %s %v, ended %v", state, err, ended(f))
	}
}

func TestACancelStartsNoFurtherDeletion(t *testing.T) {
	const a, b = "2026-01-01-000001", "2026-01-02-000002"
	f := maintaintest.New(t, a, b)
	f.Set("tmutil", `case "$1" in
listlocalsnapshotdates) /bin/cat "$D/dates" ;;
*) `+slow+` /usr/bin/grep -vxF -e "$2" "$D/dates" > "$D/new"; /bin/mv "$D/new" "$D/dates" ;;
esac
`)
	states, err := DeleteSnapshots(cancelDuring(f, 2), []string{a, b}, func() error { return nil })
	if err != nil || !slices.Equal(states, []string{SnapshotGone, SnapshotStillHere}) || !ended(f) {
		t.Fatalf("%q %v, ended %v, %q", states, err, ended(f), f.Calls())
	}
}

func TestSpotlightOffIsToldApartFromUnknown(t *testing.T) {
	f := maintaintest.New(t)
	f.Set("spotlight", "/:\n\tIndexing disabled. \n")
	if _, err := ReindexSpotlight(context.Background()); !errors.Is(err, ErrSpotlightOff) || !errors.Is(err, ErrRefused) {
		t.Fatal(err)
	}
	f.Set("spotlight", "what\n")
	if _, err := ReindexSpotlight(context.Background()); errors.Is(err, ErrSpotlightOff) || !errors.Is(err, ErrRefused) {
		t.Fatal(err)
	}
}

// tmutil can fail and then list nothing, when its service does not answer.
func TestAFailedDeletionAndAnEmptyListIsUnknown(t *testing.T) {
	const a = "2026-01-01-000001"
	f := maintaintest.New(t, a)
	f.Set("tmutil", `case "$1" in
listlocalsnapshotdates) /bin/cat "$D/dates" ;;
*) echo "Snapshot dates for disk /:" > "$D/dates"; exit 70 ;;
esac
`)
	states, err := DeleteSnapshots(context.Background(), []string{a}, func() error { return nil })
	if err != nil || !slices.Equal(states, []string{StateUnknown}) {
		t.Fatal(states, err)
	}
}

func TestBothHeadingsOfTheListAreRead(t *testing.T) {
	const a = "2026-01-01-000001"
	got, err := parseSnapshots([]byte("Snapshot dates for volume group containing disk /:\n" + a + "\n"))
	if err != nil || !slices.Equal(got, []string{a}) {
		t.Fatal(got, err)
	}
}

func TestSpotlightIsDoneOnlyWhenItSaysSo(t *testing.T) {
	for name, tc := range map[string]struct{ text, want string }{
		"an error":     {"/:\n\tIndexing enabled. \nError: Index is already changing state.  Please try again in a moment.\n", StateFailed},
		"only error":   {"/:\nError: Index is already changing state.\n", StateFailed},
		"after erase":  {"/:\n\tError: unexpected indexing state.\n", StateUnknown},
		"foreign":      {"/:\n\tSomething else.\n", StateUnknown},
		"nothing":      {"", StateUnknown},
		"the expected": {"/:\n\tIndexing enabled. \n", StateDone},
	} {
		f := maintaintest.New(t)
		f.Set("answer", tc.text)
		f.Set("mdutil", `case "$1" in -s) /bin/cat "$D/spotlight" ;; *) /bin/cat "$D/answer" ;; esac`+"\n")
		if state, err := ReindexSpotlight(context.Background()); state != tc.want || (err == nil) != (tc.want == StateDone) {
			t.Errorf("%s: %s %v", name, state, err)
		}
	}
}

func TestLaunchServicesPartialAndFailedFirstStep(t *testing.T) {
	defer func(old func() int) { euid = old }(euid)
	euid = func() int { return 501 }
	f := maintaintest.New(t)
	f.Set("lsregister", `[ "$1" = -r ] && exit 2; exit 0`+"\n")
	if state, _ := RebuildLaunchServices(context.Background()); state != StatePartial {
		t.Fatal(state)
	}
	f = maintaintest.New(t)
	f.Set("lsregister", `[ "$1" = -gc ] && echo "lsregister: failed to garbage collect" >&2; exit 0`+"\n")
	if state, err := RebuildLaunchServices(context.Background()); state != StateFailed || err == nil || len(f.Calls()) != 1 {
		t.Fatal(state, err, f.Calls())
	}
}
