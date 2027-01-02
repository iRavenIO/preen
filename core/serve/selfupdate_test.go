//go:build preentest

package serve

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/selfupdate"
	"github.com/iRavenIO/preen/core/updates"
)

const selfPackage = "package"

// selfWeb is the source, with one release.
type selfWeb struct {
	version string
	err     error
	asked   atomic.Int32
}

func (w *selfWeb) Feed(_ context.Context, address string) ([]byte, error) {
	w.asked.Add(1)
	if address != selfupdate.LatestURL {
		return nil, errors.New("another address")
	}
	return []byte(fmt.Sprintf(`{"tag_name":%q,"assets":[{"name":"Preen-%[2]s.pkg","state":"uploaded","size":7,
"digest":"sha256:%[3]s","browser_download_url":"https://github.com/iRavenIO/preen/releases/download/%[2]s/Preen-%[2]s.pkg"}]}`,
		w.version, w.version, "bc4a2ba6a4c9b0a1ea0c4f9a3a4f6ab5a6d2d5d5ae2a5d3d0c5c1f4f5d6e7f80")), w.err
}

func (w *selfWeb) Archive(_ context.Context, _ string, _ int64, to io.Writer, progress func(int64)) error {
	_, err := io.WriteString(to, selfPackage)
	progress(7)
	return err
}

func selfServer(t *testing.T, version string, w *selfWeb) *client {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := testServer(&fakeEngine{})
	s.version = version
	s.home = func() (string, error) { return home, nil }
	s.uid = func() uint32 { return 501 }
	s.selfStandIn = func() selfTools {
		return selfTools{web: w, team: func() (string, error) { return "ABCDE12345", nil },
			tools: selfupdate.Tools{Run: func(context.Context, time.Duration, string, ...string) (string, error) {
				return "", errors.New("no tool in this test")
			}}}
	}
	c := start(t, s)
	c.hello()
	return c
}

func TestSelfCheck(t *testing.T) {
	for _, c := range []struct{ have, offered, state string }{
		{"0.18.0", "0.19.0", "newer"}, {"0.19.0", "0.19.0", "current"}, {"0.20.0", "0.19.0", "current"}, {"dev", "0.19.0", "unversioned"},
	} {
		w := &selfWeb{version: c.offered}
		cl := selfServer(t, c.have, w)
		cl.send(`{"type":"self_check","request_id":"1"}`)
		e := string(raw(t, cl))
		if !strings.Contains(e, `"state":"`+c.state+`"`) || strings.Contains(e, `"new_version":"0.19.0"`) != (c.state == "newer") || strings.Contains(e, "http") {
			t.Error(c, e)
		}
		if (w.asked.Load() == 0) != (c.state == "unversioned") {
			t.Error(c, "asked", w.asked.Load())
		}
	}
}

func TestSelfFetch(t *testing.T) {
	w := &selfWeb{version: "0.19.0"}
	c := selfServer(t, "0.18.0", w)
	c.send(`{"type":"self_fetch","request_id":"1","new_version":"0.18.9"}`)
	if e := string(raw(t, c)); !strings.Contains(e, codeSelfChanged) {
		t.Fatal(e)
	}
	// The sum of the source is not that of the bytes, so the package is refused and its place is not told.
	c.send(`{"type":"self_fetch","request_id":"2","new_version":"0.19.0"}`)
	if e := string(raw(t, c)); !strings.Contains(e, `"type":"self_progress"`) || !strings.Contains(e, `"total":7`) {
		t.Fatal(e)
	}
	if e := string(raw(t, c)); !strings.Contains(e, `"state":"refused","reason":"content"`) || strings.Contains(e, "path") {
		t.Fatal(e)
	}
	for _, bad := range []string{`{"type":"self_fetch","request_id":"3"}`, `{"type":"self_fetch","request_id":"3","new_version":"0.19.0","path":"/x"}`,
		`{"type":"self_check","request_id":"3","new_version":"0.19.0"}`} {
		c.send(bad)
		if e := string(raw(t, c)); !strings.Contains(e, codeBadRequest) {
			t.Error(bad, e)
		}
	}
}

func TestSelfCheckThatFails(t *testing.T) {
	for want, err := range map[string]error{codeUpdatesProxy: updates.ErrProxy, codeSelfFailed: errors.New("no")} {
		c := selfServer(t, "0.18.0", &selfWeb{version: "0.19.0", err: err})
		c.send(`{"type":"self_check","request_id":"1"}`)
		if e := string(raw(t, c)); !strings.Contains(e, want) {
			t.Error(want, e)
		}
	}
}
