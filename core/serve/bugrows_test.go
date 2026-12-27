package serve

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/geo"
	"github.com/iRavenIO/preen/core/protect/ignore"
	"github.com/iRavenIO/preen/core/vitals"
)

func TestProtectIgnoreRemoveReadFailureSaysRead(t *testing.T) {
	home := protectHome(t)
	dir := filepath.Join(home, "Library", "Application Support", "Preen")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ignore.FileName), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := start(t, protectServer(t, nil, home))
	c.hello()
	c.send(`{"type":"protect_ignore","request_id":"b","op":"remove","entry":{"key":"k"}}`)
	if e := c.expectError("b", "protect-failed"); e.str("message") != protectListReadText {
		t.Errorf("message = %q", e.str("message"))
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectIgnoreRemoveWriteFailureSaysWritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a folder that is closed to others")
	}
	home := protectHome(t)
	keepStore(t, home, ignore.Entry{Key: "k"})
	dir := filepath.Join(home, "Library", "Application Support", "Preen")
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	c := start(t, protectServer(t, nil, home))
	c.hello()
	c.send(`{"type":"protect_ignore","request_id":"b","op":"remove","entry":{"key":"k"}}`)
	if e := c.expectError("b", "protect-failed"); e.str("message") != protectListWriteText {
		t.Errorf("message = %q", e.str("message"))
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// A cancel is answered while the reader is busy, and the reading that ends
// later sends nothing more for that id.
func TestVitalsCancelAnswersWhileTheReaderWaits(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	f := &fakeVitals{read: func(context.Context, vitals.Options) (vitals.Reading, error) {
		once.Do(func() { close(started) })
		<-release
		return vitals.Reading{}, nil
	}}
	c := start(t, vitalsServer(t, f))
	c.hello()
	c.send(`{"type":"vitals","request_id":"v"}`)
	<-started
	c.send(`{"type":"cancel","request_id":"x","target":"v"}`)
	c.expectError("v", "cancelled")
	close(release)
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	for _, e := range c.rest() {
		if e.str("request_id") == "v" {
			t.Errorf("event after the cancel: %v", e)
		}
	}
}

// blockedNet is a fake whose map load waits for release.
type blockedNet struct {
	*fakeNet
	entered chan struct{}
	release chan struct{}
}

func (b *blockedNet) Map() *geo.Map {
	close(b.entered)
	<-b.release
	return nil
}

func TestNetMapFirstLoadDoesNotHoldTheLoop(t *testing.T) {
	b := &blockedNet{fakeNet: &fakeNet{}, entered: make(chan struct{}), release: make(chan struct{})}
	s := netServer(t, b.fakeNet)
	s.net = b
	c := start(t, s)
	c.hello()
	c.send(`{"type":"net_map","request_id":"m"}`)
	select {
	case <-b.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the load did not start")
	}
	c.send(`{"type":"hello","request_id":"h2","protocol":1}`)
	if e := c.next(); e.str("type") != "hello" || e.str("request_id") != "h2" {
		t.Fatalf("event during the load = %v", e)
	}
	close(b.release)
	if e := c.next(); e.str("type") != "net_map" || e.str("request_id") != "m" {
		t.Fatalf("event after the load = %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
