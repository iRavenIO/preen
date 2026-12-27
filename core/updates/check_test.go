package updates

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"
)

func (m *mac) sparkle(name, build, feed string) {
	m.add(name+".app", "CFBundleIdentifier", "com.example."+name, "CFBundleVersion", build, "SUFeedURL", feed)
}

func (m *mac) system() system {
	return system{euid: 501, roots: m.roots(), signer: signer{}, macOS: "14.2", arm64: true}
}

func TestCheckStates(t *testing.T) {
	var mu sync.Mutex
	asked := map[string]int{}
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked[r.URL.Path]++
		mu.Unlock()
		switch r.URL.Path {
		case "/good":
			w.Write(feedOf(plain("10", "") + `<item><enclosure url="rel.zip" sparkle:version="2"/></item>`))
		case "/newer-macos":
			w.Write(feedOf(plain("10", `<sparkle:minimumSystemVersion>15.0</sparkle:minimumSystemVersion>`)))
		case "/same-macos":
			w.Write(feedOf(plain("10", `<sparkle:minimumSystemVersion>14.2.0</sparkle:minimumSystemVersion>`)))
		case "/moved":
			http.Redirect(w, r, "/dir/feed", http.StatusFound)
		case "/dir/feed":
			w.Write(feedOf(`<item><enclosure url="a.zip" sparkle:version="10" sparkle:shortVersionString="2.0" length="7"/></item>`))
		case "/plain":
			http.Redirect(w, r, "http://"+host+"/good", http.StatusFound)
		case "/junk":
			io.WriteString(w, "<html>")
		default:
			http.NotFound(w, r)
		}
	})
	m := newMac(t)
	m.sparkle("new", "9", base+"/good")
	m.sparkle("cur", "10", base+"/good")
	m.sparkle("needs", "9", base+"/newer-macos")
	m.sparkle("same", "9", base+"/same-macos")
	m.sparkle("moved", "9", base+"/moved")
	m.sparkle("plain", "9", base+"/plain")
	m.sparkle("junk", "9", base+"/junk")
	m.sparkle("gone", "9", base+"/gone")
	m.sparkle("http", "9", "HTTP://"+host+"/never")
	m.sparkle("nobuild", "", base+"/never")
	m.sparkle("inside", "9", "https://127.0.0.1/never")
	m.add("store.app", "CFBundleIdentifier", "com.example.store")
	m.write(filepath.Join(m.apps, "store.app", "Contents", "_MASReceipt", "receipt"), "x")
	m.add("none.app", "CFBundleIdentifier", "com.example.none")

	var steps []int
	list, err := check(t.Context(), c, m.system(), func(done, total int) {
		if total != 8 {
			t.Error("total", total)
		}
		steps = append(steps, done)
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(steps, []int{1, 2, 3, 4, 5, 6, 7, 8}) {
		t.Error(steps)
	}
	want := map[string]State{"new": StateNewer, "cur": StateCurrent, "needs": StateNeedsNewerMacOS, "same": StateNewer,
		"moved": StateNewer, "plain": StateNotSecure, "junk": StateFailed, "gone": StateFailed, "http": StateNotSecure,
		"nobuild": StateCannotCheck, "inside": StateFailed, "store": StateStore, "none": StateCannotCheck}
	got := map[string]Result{}
	for _, r := range list.Apps {
		got[r.Name] = r
	}
	for name, state := range want {
		if got[name].State != state {
			t.Errorf("%s: %s, want %s", name, got[name].State, state)
		}
		if has := state == StateNewer || state == StateNeedsNewerMacOS; has != (got[name].Release != nil) {
			t.Errorf("%s: release %+v", name, got[name].Release)
		}
	}
	// A relative address is resolved against where the feed came from.
	wantRel := Release{Version: "2.0", Build: "10", Archive: base + "/dir/a.zip", Length: 7}
	if rel := got["moved"].Release; rel == nil || *rel != wantRel {
		t.Errorf("%+v", rel)
	}
	if asked["/good"] != 1 || asked["/never"] != 0 {
		t.Error(asked)
	}
}

func TestCheckFourAtOnceAndCancel(t *testing.T) {
	var mu sync.Mutex
	now, most := 0, 0
	hold := 100 * time.Millisecond
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		now++
		most = max(most, now)
		wait := hold
		mu.Unlock()
		select {
		case <-time.After(wait):
		case <-r.Context().Done():
		}
		mu.Lock()
		now--
		mu.Unlock()
		w.Write(feedOf(plain("1", "")))
	})
	m := newMac(t)
	for i := range 12 {
		n := strconv.Itoa(i)
		m.sparkle("a"+n, "1", base+"/"+n)
	}
	if _, err := check(t.Context(), c, m.system(), nil); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if most != feedsAtOnce {
		t.Error("at once:", most)
	}
	hold = 10 * time.Minute
	mu.Unlock()
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(200*time.Millisecond, cancel)
	start := time.Now()
	list, err := check(ctx, c, m.system(), nil)
	if !errors.Is(err, context.Canceled) || list.Apps != nil || time.Since(start) > time.Minute {
		t.Error(err, len(list.Apps), time.Since(start))
	}
}

func TestRootRefused(t *testing.T) {
	c, s := newTest(t, ok)
	m := newMac(t)
	m.sparkle("a", "1", base+"/a")
	sys := m.system()
	sys.euid = 0
	if list, err := check(t.Context(), c, sys, nil); !errors.Is(err, ErrRoot) || list.Apps != nil {
		t.Error(err)
	}
	if len(s.dialed) != 0 {
		t.Error(s.dialed)
	}
}

func TestThreeParts(t *testing.T) {
	for in, want := range map[string]string{"14": "14.0.0", "14.2": "14.2.0", "14.2.1": "14.2.1"} {
		if got := threeParts(in); got != want {
			t.Error(in, got)
		}
	}
}
