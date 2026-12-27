//go:build preentest

package helper

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/maintain/maintaintest"
	"github.com/iRavenIO/preen/core/wifi/wifitest"
)

// held is a step of a tool that marks that it runs and waits to be let go.
func heldStep(dir string) string {
	return `: > "` + dir + `/held"; while [ ! -f "` + dir + `/go" ]; do /bin/sleep 0.02; done`
}

// stopDuring sends request, cancels it while the held tool runs, lets the tool
// end and gives the states of the answer.
func stopDuring(t *testing.T, r *realEnv, dir, request, id string) []any {
	t.Helper()
	c := r.dial(uint32(os.Getuid()))
	got := make(chan []byte, 1)
	go func() {
		b, _, _ := c.Call([]byte(request))
		got <- b
	}()
	waitFor(t, "the second step", func() bool {
		_, err := os.Stat(filepath.Join(dir, "held"))
		return err == nil
	})
	wantType(t, r.call(c, `{"id":"x","op":"cancel","request":"`+id+`"}`), "ok")
	if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return parse(t, <-got)["states"].([]any)
}

func TestStopBetweenSnapshots(t *testing.T) {
	const dayC = "2026-01-03-000003"
	r := newRealEnv(t)
	f := maintaintest.New(t, dayA, dayB, dayC)
	f.Set("tmutil", `case "$1" in
listlocalsnapshotdates) /bin/cat "$D/dates" ;;
*) [ "$2" = `+dayB+` ] && { `+heldStep(f.Dir)+`; }
   /usr/bin/grep -vxF -e "$2" "$D/dates" > "$D/new"; /bin/mv "$D/new" "$D/dates" ;;
esac
`)
	states := stopDuring(t, r, f.Dir, deleteRequest(dayA, dayB, dayC), "s")
	if !slices.Equal(states, []any{"gone", "gone", "still_there"}) {
		t.Fatalf("%v", states)
	}
	for _, c := range f.Calls() {
		if strings.Contains(c, "delete") && strings.Contains(c, dayC) {
			t.Fatalf("the third deletion started: %q", f.Calls())
		}
	}
}

func TestStopBetweenNetworks(t *testing.T) {
	r := newRealEnv(t)
	f := wifitest.New(t, "One", "Two", "Three")
	f.Set("remove", `[ "$1" = Two ] && { `+heldStep(f.Dir)+`; }
/usr/bin/grep -vxF -e "	$1" "$D/list" > "$D/new"; /bin/mv "$D/new" "$D/list"
`)
	states := stopDuring(t, r, f.Dir, forgetRequest("en1", "One", "Two", "Three"), "w")
	if !slices.Equal(states, []any{"gone", "gone", "still_there"}) || len(f.Removals()) != 2 {
		t.Fatalf("%v %q", states, f.Removals())
	}
}

// The helper handles each message on its own, so a cancel can come before the
// request it names. That request starts nothing. A cancel that comes after the
// answer stops nothing that follows.
func TestACancelBeforeItsRequestIsNotLost(t *testing.T) {
	r := newRealEnv(t)
	f := maintaintest.New(t, dayA, dayB)
	w := wifitest.New(t, "One", "Two")
	c := r.dial(uint32(os.Getuid()))
	for id, request := range map[string]string{"s": deleteRequest(dayA, dayB), "w": forgetRequest("en1", "One", "Two")} {
		wantType(t, r.call(c, `{"id":"x","op":"cancel","request":"`+id+`"}`), "ok")
		r.call(c, request)
	}
	for _, call := range f.Calls() {
		if strings.Contains(call, "delete") {
			t.Fatalf("a deletion started: %q", f.Calls())
		}
	}
	if len(w.Removals()) != 0 {
		t.Fatalf("a removal started: %q", w.Removals())
	}

	first := r.call(c, deleteRequest(dayA))
	wantType(t, first, "snapshots_delete_done")
	wantType(t, r.call(c, `{"id":"x","op":"cancel","request":"s"}`), "ok")
	next := r.call(c, strings.Replace(deleteRequest(dayB), `"id":"s"`, `"id":"t"`, 1))
	if first["states"].([]any)[0] != "gone" || next["states"].([]any)[0] != "gone" {
		t.Fatalf("%v %v", first, next)
	}
}
