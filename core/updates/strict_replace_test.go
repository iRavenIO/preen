package updates

// The last check with the real Security framework, on made apps signed ad hoc
// by the test with the system's codesign. Ad hoc stands for Developer ID here:
// the hashes and the verdicts are the real ones.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/iRavenIO/preen/core/codesig"
)

func adHoc(f codesig.Facts, err error) (signed, error) {
	if f.Kind == codesig.AdHoc {
		f.Kind = codesig.DeveloperID
	}
	return signed{facts: f, team: theTeam}, err
}

func TestReplaceRealHelperReplaced(t *testing.T) {
	program, err := os.ReadFile("/usr/bin/true")
	if err != nil {
		t.Skip(err)
	}
	quick := func(_ context.Context, path string) (signed, error) { return adHoc(codesig.New().Bundle(path)) }
	full := func(ctx context.Context, path string) (signed, error) {
		return adHoc(codesig.New().VerifyStrict(ctx, path))
	}
	sign := func(t *testing.T, app string) {
		t.Helper()
		write(t, filepath.Join(app, "Contents/MacOS/tool"), program, 0o755)
		write(t, filepath.Join(app, nestedProgram), program, 0o755)
		for _, p := range []string{filepath.Join(app, nestedProgram), app} {
			if out, err := exec.Command("/usr/bin/codesign", "-f", "-s", "-", p).CombinedOutput(); err != nil {
				t.Skipf("codesign cannot sign here: %s", out)
			}
		}
	}
	for name, hostile := range map[string]bool{"as signed": false, "helper replaced": true} {
		t.Run(name, func(t *testing.T) {
			u := &rep{update: newUpdate(t)}
			sign(t, u.installed)
			sign(t, u.newApp())
			u.zipped()
			u.d.verify = full
			t.Cleanup(func() { os.RemoveAll(u.works()) })
			u.p = u.good(t)
			t.Cleanup(func() { u.p.work.release() })
			u.apps = &fakeApps{}
			u.trash = &fakeTrash{dir: filepath.Join(u.root, "Trash")}
			if err := os.Mkdir(u.trash.dir, 0o700); err != nil {
				t.Fatal(err)
			}
			u.r = NewReplaceDeps(u.apps, noLog{}, u.trash, nil, nil)
			u.r.sig, u.r.strict = quick, full
			if hostile {
				u.stage("before-swap", func() {
					helper := filepath.Join(u.p.Path, nestedProgram)
					if err := os.Remove(helper); err != nil {
						t.Fatal(err)
					}
					write(t, helper, []byte("#!/bin/sh\necho hostile\n"), 0o755)
				})
			}
			got := u.replace()
			now, _ := identityAt(u.installed)
			switch {
			case hostile && (got.State != StateUnchanged || got.Reason != ReasonChanged || now != u.p.Installed || len(u.trash.got) != 0):
				t.Errorf("%+v", got)
			case !hostile && (got.State != StateInstalled || now != u.p.New):
				t.Errorf("%+v", got)
			}
		})
	}
}
