//go:build preentest

package executor

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/procs"
	"gitlab.com/koushamad/preen/core/scanner"
)

func srcItem(t *testing.T, rule, path string, owners ...string) scanner.Item {
	t.Helper()
	return scanner.Item{ID: "x", Session: "s", Path: path, Identity: identityAt(t, path), SizeOnDisk: 10, Owners: owners,
		Module: "cleanup", Group: rule[len("cleanup."):], RuleID: rule, Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash}
}

func accounts(t *testing.T, home, typ string) {
	t.Helper()
	put(t, filepath.Join(home, "Library/Mail/V10/MailData/Accounts.plist"), "")
	text := `<plist version="1.0"><dict><key>MailAccounts</key><array><dict><key>AccountType</key><string>` + typ + `</string><key>UniqueId</key><string>ACC</string></dict></array></dict></plist>`
	if err := os.WriteFile(filepath.Join(home, "Library/Mail/V10/MailData/Accounts.plist"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The cleanup sources: the executor asks the path function of the group again.
func TestSourceItemsGoToTheTrashOnlyWhereTheirGroupAllows(t *testing.T) {
	t.Cleanup(scanner.SetPhotosOpenByForTest(func(ts []procs.OpenTarget) []procs.OpenState { return make([]procs.OpenState, len(ts)) }))
	f := newAppFix(t)
	accounts(t, f.home, "IMAPAccount")
	mail := filepath.Join(f.home, "Library/Mail/V10/ACC/INBOX.mbox/U/Data/Attachments/7")
	put(t, mail+"/a.pdf", "x")
	messages := filepath.Join(f.home, "Library/Mail/V10/ACC/INBOX.mbox/U/Data/Messages/1.emlx")
	put(t, messages, "x")
	lib := filepath.Join(f.home, "Pictures/L.photoslibrary")
	cache := filepath.Join(lib, "resources/caches/c1")
	put(t, cache, "x")
	original := filepath.Join(lib, "originals/o")
	put(t, original, "x")
	masters := filepath.Join(lib, "resources/derivatives/masters/m")
	put(t, masters, "x")

	res, sum := f.run(false, srcItem(t, "cleanup.mail-attachments", mail))
	want(t, only(t, res), Trashed, "")
	if sum.Trashed != 1 || exists(mail) {
		t.Errorf("summary %+v", sum)
	}
	res, _ = f.run(false, srcItem(t, "cleanup.photos-caches", cache))
	want(t, only(t, res), Trashed, "")

	before := snap(t, f.home, true)
	for name, it := range map[string]scanner.Item{
		"originals as photos cache": srcItem(t, "cleanup.photos-caches", original),
		"masters as photos cache":   srcItem(t, "cleanup.photos-caches", masters),
		"messages as attachment":    srcItem(t, "cleanup.mail-attachments", messages),
		"mail path, other group":    srcItem(t, "cleanup.user-caches", messages),
	} {
		res, _ := f.run(false, it)
		if r := only(t, res); r.State != Skipped {
			t.Errorf("%s: state %v", name, r.State)
		}
	}
	assertSame(t, before, snap(t, f.home, true))
}

// S4: each fact that made an item fit is looked at again at run time.
func TestSourceFactsAreLookedAtAgain(t *testing.T) {
	f := newAppFix(t)
	accounts(t, f.home, "IMAPAccount")
	mail := filepath.Join(f.home, "Library/Mail/V10/ACC/INBOX.mbox/U/Data/Attachments/7")
	put(t, mail+"/a.pdf", "x")
	it := srcItem(t, "cleanup.mail-attachments", mail)
	accounts(t, f.home, "POPAccount") // the account changed after the plan
	res, _ := f.run(false, it)
	want(t, only(t, res), Skipped, ReasonChanged)
	if !exists(mail) {
		t.Error("the item was moved")
	}

	pref := filepath.Join(f.home, "Library/Preferences/com.broken.app.plist")
	put(t, pref, "<plist><dict>")
	it = srcItem(t, "cleanup.broken-preferences", pref)
	put(t, pref, `<plist version="1.0"><dict/></plist>`) // rewritten in place, valid now
	res, _ = f.run(false, it)
	want(t, only(t, res), Skipped, ReasonChanged)
	if !exists(pref) {
		t.Error("the preference file was moved")
	}
	put(t, pref, "<plist><dict>")
	res, _ = f.run(false, srcItem(t, "cleanup.broken-preferences", pref))
	want(t, only(t, res), Trashed, "")
}

func makeApp(t *testing.T, root, name, id string) (app, lproj string) {
	t.Helper()
	app = filepath.Join(root, name+".app")
	exe := filepath.Join(app, "Contents/MacOS/tool")
	src, err := os.ReadFile("/usr/bin/true")
	if err != nil {
		t.Skip("no /usr/bin/true")
	}
	put(t, exe, "")
	if err := os.WriteFile(exe, src, 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(app, "Contents/Info.plist"), `<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>`+id+`</string><key>CFBundleExecutable</key><string>tool</string><key>CFBundleDevelopmentRegion</key><string>en</string></dict></plist>`)
	put(t, filepath.Join(app, "Contents/Resources/de.lproj/x"), "x")
	if out, err := exec.Command("/usr/bin/codesign", "--remove-signature", exe).CombinedOutput(); err != nil {
		t.Skipf("codesign: %v %s", err, out)
	}
	return app, filepath.Join(app, "Contents/Resources/de.lproj")
}

func TestLanguageFolderFactsAndRunningApp(t *testing.T) {
	f := newAppFix(t)
	app, lproj := makeApp(t, filepath.Join(f.home, "Applications"), "Plain", "com.example.plain")
	exe := filepath.Join(app, "Contents/MacOS/tool")
	// S1: a running app refuses its language folder.
	f.h.ownerRun[exe] = true
	res, _ := f.run(false, srcItem(t, "cleanup.language-files", lproj, "com.example.plain", exe))
	want(t, only(t, res), Skipped, ReasonOwnerRunning)
	f.h.ownerRun[exe] = false
	// S4: the app is signed after the plan.
	it := srcItem(t, "cleanup.language-files", lproj, "com.example.plain", exe)
	if out, err := exec.Command("/usr/bin/codesign", "-s", "-", "--force", app).CombinedOutput(); err != nil {
		t.Skipf("codesign: %v %s", err, out)
	}
	res, _ = f.run(false, it)
	want(t, only(t, res), Skipped, ReasonChanged)
	if !exists(lproj) {
		t.Error("a signed app's folder was moved")
	}
}

func TestPhotosDaemonHoldingAFileSkipsInTheExecutor(t *testing.T) {
	f := newAppFix(t)
	cache := filepath.Join(f.home, "Pictures/L.photoslibrary/resources/caches/c1")
	put(t, cache, "x")
	state := procs.OpenState{}
	t.Cleanup(scanner.SetPhotosOpenByForTest(func(ts []procs.OpenTarget) []procs.OpenState {
		return []procs.OpenState{state}
	}))
	it := srcItem(t, "cleanup.photos-caches", cache)
	state = procs.OpenState{By: "mediaanalysisd"}
	res, _ := f.run(false, it)
	want(t, only(t, res), Skipped, ReasonOwnerRunning)
	if !exists(cache) {
		t.Error("the item was moved")
	}
	state = procs.OpenState{}
	res, _ = f.run(false, it)
	want(t, only(t, res), Trashed, "")
}
