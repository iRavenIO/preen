//go:build preentest

package scanner

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
)

func TestPythonEnvironmentWithOwnFilesIsNotOffered(t *testing.T) {
	home := fakeHome(t)
	site := func(rel string) string { return filepath.Join(home, "Sites", rel) }
	// Made by venv and by uv, untouched.
	for _, p := range []string{"pyvenv.cfg", "bin/python", "include/x", "lib/x.py", ".gitignore"} {
		mkfile(t, site("venv1/venv/"+p), 10)
	}
	for _, p := range []string{"pyvenv.cfg", "bin/python", "lib/x.py", ".gitignore", ".lock", "CACHEDIR.TAG", ".DS_Store"} {
		mkfile(t, site("uv/.venv/"+p), 10)
	}
	// Work written inside the environment, and a source checkout in src.
	mkfile(t, site("own/venv/pyvenv.cfg"), 10)
	mkfile(t, site("own/venv/homework.py"), 10)
	mkfile(t, site("edit/.venv/pyvenv.cfg"), 10)
	mkfile(t, site("edit/.venv/src/mylib/.git/HEAD"), 10)
	s := scanDeveloper(t, rootsScanner(t, filepath.Join(home, "Sites")))
	got := keys(buildItems(home, s))
	if want := []string{"Sites/uv/.venv", "Sites/venv1/venv"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("found %v, want %v", got, want)
	}
	var noted []string
	for _, n := range notesOf(s, "developer.build.python-venv", ReasonProtected) {
		if n.Detail == "it holds files that are not part of the environment" {
			noted = append(noted, n.Path)
		}
	}
	slices.Sort(noted)
	if want := []string{site("edit/.venv"), site("own/venv")}; !reflect.DeepEqual(noted, want) {
		t.Errorf("notes for %v, want %v", noted, want)
	}
}

func TestBuildFolderWalkStopsAtTheNameCap(t *testing.T) {
	home := fakeHome(t)
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		mkfile(t, filepath.Join(home, "Sites", n), 1)
	}
	prev := maxRootEntries
	maxRootEntries = 4
	t.Cleanup(func() { maxRootEntries = prev })
	s := scanDeveloper(t, rootsScanner(t, filepath.Join(home, "Sites")))
	n := notesOf(s, "developer.build.cargo-target", ReasonWalkCap)
	if len(n) != 1 || n[0].Detail != "stopped after 4 entries" {
		t.Fatalf("walk-cap notes: %+v", n)
	}
}

func TestOwnerThatCannotBeAskedIsNotQuittable(t *testing.T) {
	r := &run{ownersOn: true, owners: OwnerCheck{
		Running: func(o []string) (bool, string, error) {
			if len(o) == 1 && o[0] == "com.example.B" {
				return false, "", os.ErrPermission
			}
			return true, o[0], nil
		},
		App: okApp,
	}}
	it := Item{Owners: []string{"com.example.A", "com.example.B"}}
	r.markBlocked(&it)
	if it.OwnerQuittable || it.OwnerKind != OwnerKindOther {
		t.Errorf("%+v", it)
	}
}

func TestFolderWithUnknownSyncStateIsNotCleared(t *testing.T) {
	home := filesTest(t)
	mkfile(t, filepath.Join(home, "Downloads/proj/inner/a"), 10)
	override(t, map[string]func(*fsx.Detail){"inner": func(d *fsx.Detail) { d.HaveExt, d.ExtFlags = false, 0 }})
	s := scanFiles(t, filesScanner(t))
	it, ok := fileItems(home, s)["Downloads/proj"]
	if ok && it.Blocked == "" && it.Risk != "never-auto" {
		t.Errorf("a folder that could not be checked is offered: %+v", it)
	}
}

func TestDownloadsKeepsFilesThatDifferOnlyInCase(t *testing.T) {
	item := func(p string, ino uint64) Item {
		return Item{Path: p, Identity: fsx.Identity{Dev: 1, Ino: ino}}
	}
	w := &filesWalk{dl: &dlState{items: []Item{item("/h/Downloads/A.zip", 1)}}}
	w.cands = []Item{item("/h/Downloads/a.zip", 2), item("/h/downloads/A.zip", 1)}
	var got []string
	for _, it := range w.settleDownloads() {
		got = append(got, it.Path)
	}
	if want := []string{"/h/Downloads/A.zip", "/h/Downloads/a.zip"}; !reflect.DeepEqual(got, want) {
		t.Errorf("items %v, want %v", got, want)
	}
}

func TestShortenKeepsCharactersWholeAndClean(t *testing.T) {
	got := shorten("a\u202eb " + strings.Repeat("\u0633", maxDetail))
	if !strings.HasPrefix(got, "a?b ") || !strings.HasSuffix(got, "\u0633...") || strings.ContainsRune(got, '\ufffd') {
		t.Errorf("%q", got)
	}
	if n := len([]rune(got)); n != maxDetail+3 {
		t.Errorf("%d characters", n)
	}
}

func TestMailMailboxesTheAccountNamesAsUnsentAreKept(t *testing.T) {
	home := fakeHome(t)
	xmlPlist(t, filepath.Join(home, "Library/Mail/V10/MailData/Accounts.plist"), `<dict><key>MailAccounts</key><array>
<dict><key>AccountType</key><string>IMAPAccount</string><key>UniqueId</key><string>AAAA</string>
<key>DraftsMailboxName</key><string>Entw`+"\u00fc"+`rfe</string><key>OutboxMailboxName</key><string>INBOX/Ausgang</string>
<key>SentMessagesMailboxName</key><string>Gesendet</string></dict></array></dict>`)
	base := filepath.Join(home, "Library/Mail/V10/AAAA")
	// The disk stores this name with the two dots apart from the letter.
	boxes := []string{"Entwu\u0308rfe.mbox", "ausgang.mbox", "Gesendet.mbox", "Archiv.mbox"}
	for _, b := range boxes {
		fileOf(t, filepath.Join(base, b, "U1/Data/Attachments/7/a.pdf"), 10)
	}
	items := sourceItems(t, scanCleanup(t, nil), "cleanup.mail-attachments")
	want := filepath.Join(base, "Archiv.mbox/U1/Data/Attachments/7")
	if got := srcKeys(items); len(got) != 1 || got[0] != want {
		t.Errorf("items %v, want only %s", got, want)
	}
	resolved, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	inHome := func(p string) string { return resolved + strings.TrimPrefix(p, home) }
	if MailAccountOnServer(resolved, inHome(want)) == false {
		t.Error("an archive item does not pass the second look")
	}
	if MailAccountOnServer(resolved, inHome(filepath.Join(base, "Gesendet.mbox/U1/Data/Attachments/7"))) {
		t.Error("an item of an unsent mailbox passes the second look")
	}
}

func TestMailDepthLimitIsNamed(t *testing.T) {
	home := fakeHome(t)
	mailTree(t, home, mailAccountsXML, false)
	mkdir(t, filepath.Join(home, "Library/Mail/V10/AAAA/"+strings.Repeat("d/", maxMailDepth+2)))
	s := scanCleanup(t, nil)
	if n := notesOf(s, "cleanup.mail-attachments", ReasonDepthLimit); len(n) != 1 {
		t.Errorf("notes %+v", s.Notes())
	}
}

func TestAppWhoseReceiptCannotBeAskedKeepsItsFiles(t *testing.T) {
	app := filepath.Join(t.TempDir(), "X.app")
	mkfile(t, filepath.Join(app, "Contents/Info.plist"), 1)
	contents := filepath.Join(app, "Contents")
	if err := os.Chmod(contents, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(contents, 0o755) })
	if got := AppKeepsItsSignature(app); got != "the app cannot be read" {
		t.Errorf("reason %q", got)
	}
}

func TestPreferenceFilesThatCannotBeJudgedAreCounted(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Library/Preferences/com.acme.huge.plist"), maxPlistRead+1)
	s := scanCleanup(t, nil)
	n := notesOf(s, "cleanup.broken-preferences", ReasonCheckIncomplete)
	if len(n) != 1 || n[0].Detail != "1 preference files could not be checked" {
		t.Errorf("notes %+v", s.Notes())
	}
}

func TestUnlistedDisksAreNamed(t *testing.T) {
	fakeHome(t)
	volumesError = os.ErrPermission
	t.Cleanup(func() { volumesError = nil })
	s := scanCleanup(t, nil)
	n := notesOf(s, "cleanup.trash", ReasonOtherVolume)
	if len(n) != 1 || n[0].Path != "/Volumes" || n[0].Detail != "the other disks could not be listed" {
		t.Errorf("notes %+v", n)
	}
}

func TestSystemFolderThatCannotBeResolvedIsNamed(t *testing.T) {
	fakeHome(t)
	sys := filepath.Join(t.TempDir(), "sys")
	mkdir(t, sys)
	t.Cleanup(paths.SetSystemRootForTest(sys))
	if err := os.Remove(sys); err != nil {
		t.Fatal(err)
	}
	r := &run{ctx: context.Background(), sess: &Session{}, notes: map[RuleNote]bool{}}
	_, closeAll, err := r.openSystemFolders()
	closeAll()
	if err != nil || len(r.sess.notes) == 0 || r.sess.notes[0].Reason != ReasonUnreadable || r.sess.notes[0].RuleID != RulePart {
		t.Errorf("err %v, notes %+v", err, r.sess.notes)
	}
}

func TestOllamaDamagedManifestMarksTheOtherSizes(t *testing.T) {
	home := fakeHome(t)
	ollamaTool(t, home, ollamaTable("a:latest", "b:latest"))
	o := ollamaFS{home}
	o.manifest(t, "library/a/latest", hex64("c"), hex64("1"))
	bad := o.manifest(t, "library/b/latest", hex64("c"), hex64("2"))
	if err := os.WriteFile(bad, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	o.blob(t, hex64("c"), 100)
	o.blob(t, hex64("1"), 100)
	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "ai-models")
	for _, it := range itemsOf(s, "ai.ollama.models") {
		if !it.Partial {
			t.Errorf("%s: size not marked", it.Value)
		}
	}
	found := false
	for _, n := range notesOf(s, "ai.ollama.models", ReasonUnreadable) {
		found = found || strings.Contains(n.Detail, "sizes may be too large")
	}
	if !found {
		t.Errorf("notes %+v", s.Notes())
	}
}

func TestStoredTwiceNamesAnotherPlace(t *testing.T) {
	home := fakeHome(t)
	shared := hex64("d")
	ollamaTool(t, home, ollamaTable("a:latest", "b:latest"))
	o := ollamaFS{home}
	o.manifest(t, "library/a/latest", shared)
	o.manifest(t, "library/b/latest", shared)
	o.blob(t, shared, 100)
	hub := filepath.Join(home, ".cache/huggingface/hub/models--x--y")
	mkfile(t, filepath.Join(hub, "blobs", shared), 100)
	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "ai-models")
	n := notesOf(s, "ai.ollama.models", ReasonStoredTwice)
	if len(n) != 2 {
		t.Fatalf("notes %+v", s.Notes())
	}
	for _, x := range n {
		if x.Detail != "the same content is also in "+hub {
			t.Errorf("%s: %q", x.Path, x.Detail)
		}
	}
}
