//go:build preentest

package engine

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/iRavenIO/preen/core/protect/scan"
)

// fakeScans makes both root scans answer with one finding at path, and tells
// which path ScanFile was asked.
func fakeScans(t *testing.T, path string) *string {
	t.Helper()
	res := scan.Result{Findings: []scan.Finding{{ID: "0123456789abcdef", Path: path, Group: scan.GroupMalware, Family: "Fam", RuleID: "r1", SHA256: payloadSum}}}
	asked := new(string)
	wasScan, wasFile := protectScan, protectScanFile
	protectScan = func(context.Context, scan.Options) (scan.Result, error) { return res, nil }
	protectScanFile = func(_ context.Context, _ scan.Options, p string) (scan.Result, error) {
		*asked = p
		return res, nil
	}
	t.Cleanup(func() { protectScan, protectScanFile = wasScan, wasFile })
	return asked
}

func TestRootProtectFilePlansAndRunsLikeAScan(t *testing.T) {
	w, f := protectWorld(t)
	asked := fakeScans(t, f)
	ctx := context.Background()
	session, _, err := w.e.ProtectFile(ctx, w.person, f)
	if err != nil || *asked != f {
		t.Fatal(err, *asked)
	}
	p, err := w.e.ProtectPlan(ctx, w.person, session, []string{"0123456789abcdef"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.ProtectExecute(ctx, w.person, p.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	// The same limit as for whole scans: the third session drops the first.
	for range maxProtectSessions {
		if _, _, err := w.e.ProtectFile(ctx, w.person, f); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.e.ProtectPlan(ctx, w.person, session, []string{"0123456789abcdef"}); err == nil {
		t.Fatal("the oldest session is still there")
	}
}

// The plan of a ScanFile session refuses what the plan of a scan refuses.
func TestRootProtectFileIsRefusedLikeAScan(t *testing.T) {
	w, _ := protectWorld(t)
	ctx := context.Background()
	for name, path := range map[string]string{
		"the person's file": filepath.Join(w.person.Home(), "evil"),
		"a sealed path":     "/System/Library/evil",
		"Preen's folder":    "/Library/Application Support/dev.koushamad.preen.helper/evil",
	} {
		t.Run(name, func(t *testing.T) {
			fakeScans(t, path)
			var got [2][]any
			for i, file := range []bool{false, true} {
				session, _, err := w.e.ProtectScan(ctx, w.person, nil, nil)
				if file {
					session, _, err = w.e.ProtectFile(ctx, w.person, path)
				}
				if err != nil {
					t.Fatal(err)
				}
				p, err := w.e.ProtectPlan(ctx, w.person, session, []string{"0123456789abcdef"})
				if err != nil {
					t.Fatal(err)
				}
				for _, it := range p.Items {
					if it.Refused == "" {
						t.Errorf("not refused: %+v", it)
					}
					got[i] = append(got[i], it.Refused, it.Line)
				}
			}
			if !reflect.DeepEqual(got[0], got[1]) {
				t.Errorf("scan %v, file %v", got[0], got[1])
			}
		})
	}
}
