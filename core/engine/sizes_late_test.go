//go:build preentest

package engine

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/sizes"
)

// What a sync folder, a cloud-only file or another volume would say comes in
// after the scan: the plan and the run both refuse.
func TestSizeFolderRefusesWhatCameInAfterTheScan(t *testing.T) {
	marks := map[string]func(*fsx.Detail){
		"a synced folder":   func(d *fsx.Detail) { d.ExtFlags |= 0x4 },
		"a cloud-only file": func(d *fsx.Detail) { d.Flags, d.HaveFlags = d.Flags|unix.SF_DATALESS, true },
		"a mounted volume":  func(d *fsx.Detail) { d.Dev++ },
	}
	names := map[string]string{"a synced folder": "shared", "a cloud-only file": "far.bin", "a mounted volume": "disk"}
	for what, mark := range marks {
		name := names[what]
		put := func(t *testing.T, s sizeTree) {
			p := filepath.Join(s.home, "Work", "old", name)
			if name == "far.bin" {
				bigFile(t, p)
			} else if err := os.Mkdir(p, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(sizes.SetListForTest(func(d *fsx.Detail) {
				if d.Name == name {
					mark(d)
				}
			}))
		}
		t.Run(what+" before the plan", func(t *testing.T) {
			s := sizesOf(t, plainFolder(t))
			put(t, s)
			if p := s.plan(t, "Work/old"); len(p.Accepted) != 0 || len(p.Rejected) != 1 {
				t.Fatalf("accepted %+v", p.Accepted)
			}
		})
		t.Run(what+" before the run", func(t *testing.T) {
			s := sizesOf(t, plainFolder(t))
			p := s.plan(t, "Work/old")
			put(t, s)
			got := s.run(t, p)
			if len(got) != 1 || got[0].State == executor.Trashed || !exists(filepath.Join(s.home, "Work", "old")) {
				t.Fatalf("%+v", got)
			}
		})
	}
}

// A file put in while the question waits: the yes was for less.
func TestSizeFolderThatGrewUnderTheQuestionStays(t *testing.T) {
	s := sizesOf(t, plainFolder(t))
	first := s.plan(t, "Work/old")
	it := first.Accepted[0].Item
	bigFile(t, filepath.Join(s.home, "Work", "old", "new.bin"))
	req := plan.Request{Session: s.sess.ID(), Items: []string{it.ID}, Confirmed: map[string]bool{it.ID: true},
		Shown: map[string]plan.Shown{it.ID: plan.ShownOf(it)}}
	p, err := s.e.Plan(req)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Accepted) != 0 || len(p.Rejected) != 1 || p.Rejected[0].Detail != plan.ChangedWhileAsked {
		t.Fatalf("accepted %+v, rejected %+v", p.Accepted, p.Rejected)
	}
}
