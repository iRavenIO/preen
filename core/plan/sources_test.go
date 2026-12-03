//go:build preentest

package plan

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/procs"
	"gitlab.com/koushamad/preen/core/scanner"
)

func srcFile(t *testing.T, p, text string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func srcItem(rule, path string) scanner.Item {
	group := rule[len("cleanup."):]
	return scanner.Item{ID: "x", Path: path, Module: "cleanup", Group: group, RuleID: rule,
		Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash}
}

func sourceMake(t *testing.T, e *env, it scanner.Item) *Plan {
	t.Helper()
	e.p.session = func(string) (source, bool) {
		return fakeSession{items: map[string]scanner.Item{"x": it}, state: scanner.Finished, ended: t0}, true
	}
	pl, err := e.p.Make(Request{Session: "s", Items: []string{"x"}})
	if err != nil {
		t.Fatal(err)
	}
	return pl
}

func mustAccept(t *testing.T, e *env, it scanner.Item) {
	t.Helper()
	if pl := sourceMake(t, e, it); len(pl.Accepted) != 1 {
		t.Fatalf("rejected: %+v", pl.Rejected)
	}
}

func srcEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t, spec{name: "a"})
	t.Cleanup(paths.SetSystemRootForTest(t.TempDir()))
	return e
}

const accountsXML = `<?xml version="1.0"?><plist version="1.0"><dict><key>MailAccounts</key><array>
<dict><key>AccountType</key><string>IMAPAccount</string><key>UniqueId</key><string>IMAP1</string></dict>
<dict><key>AccountType</key><string>POPAccount</string><key>UniqueId</key><string>POP1</string></dict>
</array></dict></plist>`

func TestMailAttachmentPlan(t *testing.T) {
	e := srcEnv(t)
	m := e.home + "/Library/Mail/V10"
	srcFile(t, m+"/MailData/Accounts.plist", accountsXML)
	imap := srcFile(t, m+"/IMAP1/INBOX.mbox/U/Data/Attachments/7/a.pdf", "x")
	srcFile(t, m+"/POP1/INBOX.mbox/U/Data/Attachments/7/a.pdf", "x")
	srcFile(t, m+"/IMAP1/INBOX.mbox/U/Data/Messages/1.emlx", "x")
	mustAccept(t, e, srcItem(RuleMailAttachments, filepath.Dir(imap)))
	wantRejected(t, sourceMake(t, e, srcItem(RuleMailAttachments, m+"/POP1/INBOX.mbox/U/Data/Attachments/7")), ReasonBlocked)
	wantRejected(t, sourceMake(t, e, srcItem(RuleMailAttachments, m+"/IMAP1/INBOX.mbox/U/Data/Messages/1.emlx")), ReasonProtected)
	// Accounts.plist is unreadable now: every account is refused.
	if err := os.WriteFile(m+"/MailData/Accounts.plist", []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	wantRejected(t, sourceMake(t, e, srcItem(RuleMailAttachments, filepath.Dir(imap))), ReasonBlocked)
}

func TestMailPathIsRefusedForAnotherGroup(t *testing.T) {
	e := srcEnv(t)
	p := srcFile(t, e.home+"/Library/Mail/V10/IMAP1/INBOX.mbox/U/Data/Attachments/7/a", "x")
	srcFile(t, e.home+"/Library/Mail/V10/MailData/Accounts.plist", accountsXML)
	it := srcItem(RuleMailAttachments, filepath.Dir(p))
	for name, edit := range map[string]func(*scanner.Item){
		"user caches rule":    func(i *scanner.Item) { i.RuleID, i.Group = "cleanup.user-caches", "user-caches" },
		"photos rule":         func(i *scanner.Item) { i.RuleID, i.Group = RulePhotosCaches, "photos-caches" },
		"other module":        func(i *scanner.Item) { i.Module = "developer" },
		"group not its own":   func(i *scanner.Item) { i.Group = "user-caches" },
		"another rule, group": func(i *scanner.Item) { i.RuleID = "cleanup.user-caches" },
		"delete":              func(i *scanner.Item) { i.Remove = catalogue.RemoveDelete },
		"safe risk":           func(i *scanner.Item) { i.Risk = catalogue.RiskSafe },
	} {
		t.Run(name, func(t *testing.T) {
			c := it
			edit(&c)
			if pl := sourceMake(t, e, c); len(pl.Accepted) != 0 {
				t.Fatal("accepted")
			}
		})
	}
}

func TestBrokenPreferencePlan(t *testing.T) {
	e := srcEnv(t)
	pref := e.home + "/Library/Preferences"
	broken := srcFile(t, pref+"/com.broken.app.plist", "<plist><dict>")
	srcFile(t, pref+"/com.good.app.plist", `<plist version="1.0"><dict/></plist>`)
	srcFile(t, pref+"/com.Apple.thing.plist", "junk")
	srcFile(t, pref+"/com.apple.thing2.plist", "")
	mustAccept(t, e, srcItem(RuleBrokenPrefs, broken))
	wantRejected(t, sourceMake(t, e, srcItem(RuleBrokenPrefs, pref+"/com.good.app.plist")), ReasonPolicy)
	for _, n := range []string{"com.Apple.thing.plist", "com.apple.thing2.plist"} {
		if pl := sourceMake(t, e, srcItem(RuleBrokenPrefs, pref+"/"+n)); len(pl.Accepted) != 0 {
			t.Errorf("%s accepted", n)
		}
	}
	// The same file named by another group is not a preference of the source.
	it := srcItem(RuleBrokenPrefs, broken)
	it.RuleID, it.Group = "cleanup.user-logs", "user-logs"
	if pl := sourceMake(t, e, it); len(pl.Accepted) != 0 {
		t.Error("another group reached the allowance")
	}
}

func TestPhotosCachePlan(t *testing.T) {
	t.Cleanup(scanner.SetPhotosOpenByForTest(func(ts []procs.OpenTarget) []procs.OpenState { return make([]procs.OpenState, len(ts)) }))
	e := srcEnv(t)
	lib := e.home + "/Pictures/L.photoslibrary"
	srcFile(t, lib+"/resources/caches/c1", "x")
	srcFile(t, lib+"/resources/derivatives/masters/m", "x")
	srcFile(t, lib+"/resources/derivatives/thumbs/t", "x")
	srcFile(t, lib+"/originals/o", "x")
	srcFile(t, lib+"/database/d", "x")
	srcFile(t, lib+"/private/p", "x")
	mustAccept(t, e, srcItem(RulePhotosCaches, lib+"/resources/caches/c1"))
	wantRejected(t, sourceMake(t, e, srcItem(RulePhotosCaches, lib+"/resources/derivatives/masters/m")), ReasonProtected)
	for _, rel := range []string{"/resources/derivatives/thumbs/t", "/originals/o", "/database/d", "/private/p"} {
		wantRejected(t, sourceMake(t, e, srcItem(RulePhotosCaches, lib+rel)), ReasonProtected)
	}
	// Another group may not use the allowance.
	it := srcItem(RulePhotosCaches, lib+"/resources/caches/c1")
	it.RuleID, it.Group = "cleanup.user-caches", "user-caches"
	if pl := sourceMake(t, e, it); len(pl.Accepted) != 0 {
		t.Error("another group reached the allowance")
	}
}

// makeApp writes a tiny app: "" unsigned, "adhoc" signed, "mas" with a receipt.
func makeApp(t *testing.T, root, name, id, kind string) string {
	t.Helper()
	app := filepath.Join(root, name+".app")
	exe := srcFile(t, app+"/Contents/MacOS/tool", "")
	src, err := os.ReadFile("/usr/bin/true")
	if err != nil {
		t.Skip("no /usr/bin/true")
	}
	if err := os.WriteFile(exe, src, 0o755); err != nil {
		t.Fatal(err)
	}
	srcFile(t, app+"/Contents/Info.plist", `<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>`+id+`</string><key>CFBundleExecutable</key><string>tool</string></dict></plist>`)
	srcFile(t, app+"/Contents/Resources/de.lproj/x", "x")
	if kind == "mas" {
		srcFile(t, app+"/Contents/_MASReceipt/receipt", "x")
	}
	cs := func(args ...string) {
		if out, err := exec.Command("/usr/bin/codesign", args...).CombinedOutput(); err != nil {
			t.Skipf("codesign: %v %s", err, out)
		}
	}
	cs("--remove-signature", exe)
	if kind == "adhoc" {
		cs("-s", "-", "--force", app)
	}
	return app + "/Contents/Resources/de.lproj"
}

func TestLanguageFilesPlan(t *testing.T) {
	e := srcEnv(t)
	sys, err := paths.SystemPath("/Applications")
	if err != nil {
		t.Fatal(err)
	}
	mustAccept(t, e, srcItem(RuleLanguageFiles, makeApp(t, e.home+"/Applications", "Plain", "com.example.plain", "")))
	mustAccept(t, e, srcItem(RuleLanguageFiles, makeApp(t, sys, "SysPlain", "com.example.sys", "")))
	for name, p := range map[string]string{
		"signed":     makeApp(t, e.home+"/Applications", "Sealed", "com.example.sealed", "adhoc"),
		"signed sys": makeApp(t, sys, "SealedSys", "com.example.sealedsys", "adhoc"),
		"app store":  makeApp(t, sys, "Store", "com.example.store", "mas"),
		"apple":      makeApp(t, sys, "AppleThing", "com.apple.thing", ""),
	} {
		t.Run(name, func(t *testing.T) {
			wantRejected(t, sourceMake(t, e, srcItem(RuleLanguageFiles, p)), ReasonBlocked)
		})
	}
	// The scan's marks are refused even for an unsigned app.
	for _, b := range []string{scanner.BlockedKept, scanner.BlockedServerCopy, scanner.BlockedPathRule} {
		it := srcItem(RuleLanguageFiles, e.home+"/Applications/Plain.app/Contents/Resources/de.lproj")
		it.Blocked, it.BlockedBy = b, "why"
		wantRejected(t, sourceMake(t, e, it), ReasonBlocked)
	}
	// Shape: Base, en, the wrong folder.
	for _, rel := range []string{"Base.lproj", "en.lproj"} {
		p := srcFile(t, e.home+"/Applications/Plain.app/Contents/Resources/"+rel+"/x", "x")
		if pl := sourceMake(t, e, srcItem(RuleLanguageFiles, filepath.Dir(p))); len(pl.Accepted) != 0 {
			t.Errorf("%s accepted", rel)
		}
	}
	// Another group's item at the same path.
	it := srcItem(RuleLanguageFiles, sys+"/SysPlain.app/Contents/Resources/de.lproj")
	it.RuleID, it.Group = "cleanup.user-caches", "user-caches"
	if pl := sourceMake(t, e, it); len(pl.Accepted) != 0 {
		t.Error("another group reached the allowance")
	}
}

// S1, S3: a running app refuses its language folder, and the development
// region is never allowed.
func TestLanguageFilesRunningAndRegion(t *testing.T) {
	e := srcEnv(t)
	p := makeApp(t, e.home+"/Applications", "Plain", "com.example.plain", "")
	it := srcItem(RuleLanguageFiles, p)
	it.Owners = []string{"com.example.plain"}
	mustAccept(t, e, it)
	e.owner = func(o []string) (bool, string, error) { return true, o[0], nil }
	wantRejected(t, sourceMake(t, e, it), ReasonOwnerRunning)
	e.owner = func(o []string) (bool, string, error) { return false, "", nil }

	info := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(p))), "Contents/Info.plist")
	srcFile(t, info, `<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.example.plain</string><key>CFBundleExecutable</key><string>tool</string><key>CFBundleDevelopmentRegion</key><string>de</string></dict></plist>`)
	wantRejected(t, sourceMake(t, e, srcItem(RuleLanguageFiles, p)), ReasonProtected)
	if err := os.Remove(info); err != nil {
		t.Fatal(err)
	}
	wantRejected(t, sourceMake(t, e, srcItem(RuleLanguageFiles, p)), ReasonProtected)
}

// C: a Photos daemon that holds a file of the item refuses it in the plan.
func TestPhotosDaemonHoldingAFileRefusesInThePlan(t *testing.T) {
	e := srcEnv(t)
	lib := e.home + "/Pictures/L.photoslibrary"
	srcFile(t, lib+"/resources/caches/c1", "x")
	state := procs.OpenState{}
	t.Cleanup(scanner.SetPhotosOpenByForTest(func(ts []procs.OpenTarget) []procs.OpenState {
		return []procs.OpenState{state}
	}))
	it := srcItem(RulePhotosCaches, lib+"/resources/caches/c1")
	mustAccept(t, e, it)
	state = procs.OpenState{By: "cloudphotod"}
	r := wantRejected(t, sourceMake(t, e, it), ReasonOwnerRunning)
	if r.Detail != "This may be in use now. Try again later." {
		t.Errorf("detail %q", r.Detail)
	}
	state = procs.OpenState{Unknown: true}
	wantRejected(t, sourceMake(t, e, it), ReasonOwnerRunning)
}
