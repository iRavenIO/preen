//go:build preentest

package perms

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/paths"
)

// Every database of these tests is built by the test in a temporary folder
// from hand-written SQL. Nothing is read from this Mac.

const schemaV37 = `
CREATE TABLE admin (key TEXT PRIMARY KEY NOT NULL, value INTEGER NOT NULL);
INSERT INTO admin VALUES ('version', %d);
CREATE TABLE access (
  service TEXT NOT NULL, client TEXT NOT NULL, client_type INTEGER NOT NULL,
  auth_value INTEGER NOT NULL, auth_reason INTEGER NOT NULL, auth_version INTEGER NOT NULL,
  csreq BLOB, policy_id INTEGER, indirect_object_identifier_type INTEGER,
  indirect_object_identifier TEXT NOT NULL DEFAULT 'UNUSED', indirect_object_code_identity BLOB,
  flags INTEGER, last_modified INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (service, client, client_type, indirect_object_identifier));
`

const rowsV37 = `
INSERT INTO access (service, client, client_type, auth_value, auth_reason, auth_version, indirect_object_identifier, flags, last_modified)
VALUES
 ('kTCCServiceCamera', 'com.example.alpha', 0, 2, 3, 1, 'UNUSED', 0, 1700000000),
 ('kTCCServiceMicrophone', 'com.example.alpha', 0, 0, 2, 1, 'UNUSED', 0, 1700000100),
 ('kTCCServicePhotos', 'com.example.beta', 0, 3, 3, 1, 'UNUSED', 0, 0),
 ('kTCCServiceAppleEvents', 'com.example.alpha', 0, 2, 3, 1, 'com.example.beta', 0, 1700000200),
 ('kTCCServiceAccessibility', '/opt/example/tool', 1, 2, 4, 1, 'UNUSED', 0, 1700000300),
 ('kTCCServiceCamera', 'com.example.gamma', 0, 7, 3, 1, 'UNUSED', 0, 1700000400),
 ('kTCCServiceCamera', 'com.example.delta', 9, 2, 3, 1, 'UNUSED', 0, 1700000500),
 ('kTCCServiceMadeUp', 'com.example.alpha', 0, 2, 3, 1, 'UNUSED', 0, 1700000600);
`

type fixture struct {
	home, sys string
}

// newFixture points the package at two empty fake roots.
func newFixture(t *testing.T) fixture {
	t.Helper()
	f := fixture{home: t.TempDir(), sys: t.TempDir()}
	t.Cleanup(paths.SetRootForTest(f.home))
	t.Cleanup(paths.SetSystemRootForTest(f.sys))
	return f
}

func (f fixture) folder(w Which) string {
	root := f.home
	if w == SystemDB {
		root = f.sys
	}
	return filepath.Join(root, "Library", "Application Support", "com.apple.TCC")
}

func (f fixture) file(w Which) string { return filepath.Join(f.folder(w), "TCC.db") }

// build writes a database with the SQL and gives it mode 0644.
func (f fixture) build(t *testing.T, w Which, sql string) {
	t.Helper()
	if err := os.MkdirAll(f.folder(w), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := BuildDatabaseForTest(f.file(w), sql); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(f.file(w), 0o644); err != nil {
		t.Fatal(err)
	}
}

// resolved gives a path with every link of its folders resolved: the library
// refuses a link anywhere on the way, as the reader's own path never has one.
func resolved(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(filepath.Dir(p))
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(r, filepath.Base(p))
}

func v37(version int) string { return fmt.Sprintf(schemaV37, version) }

func read(w Which) TCCResult { return ReadTCC(context.Background(), w) }

func wantUnknown(t *testing.T, r TCCResult, reason string) {
	t.Helper()
	if r.State != StateUnknown || r.Reason != reason || r.Detail != ReasonText(reason) || len(r.Rows) != 0 {
		t.Fatalf("want unknown %s, got %+v", reason, r)
	}
}

// listing names every entry below a folder with its size and mode.
func listing(t *testing.T, dir string) string {
	t.Helper()
	var out []string
	filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err == nil {
			out = append(out, fmt.Sprintf("%s %d %v", strings.TrimPrefix(p, dir), fi.Size(), fi.Mode()))
		}
		return nil
	})
	sort.Strings(out)
	return strings.Join(out, "\n")
}

func TestReadsVersion37(t *testing.T) {
	f := newFixture(t)
	for _, w := range []Which{PersonDB, SystemDB} {
		f.build(t, w, v37(37)+rowsV37)
		r := read(w)
		if r.State != StateOK || r.Version != 37 || r.Which != w || r.Reason != "" || r.Skipped != 0 {
			t.Fatalf("%s: %+v", w, r)
		}
		if len(r.Rows) != 8 {
			t.Fatalf("%s: %d rows", w, len(r.Rows))
		}
		if r.MayBeBehind {
			t.Errorf("%s: no log, yet may be behind", w)
		}
	}
}

func TestRowValues(t *testing.T) {
	f := newFixture(t)
	f.build(t, PersonDB, v37(37)+rowsV37)
	r := read(PersonDB)
	byKey := func(service, client string) TCCRow {
		for _, row := range r.Rows {
			if row.Service == service && row.Client == client {
				return row
			}
		}
		t.Fatalf("no row %s %s", service, client)
		return TCCRow{}
	}
	cam := byKey("kTCCServiceCamera", "com.example.alpha")
	if cam.Kind != KindBundle || cam.State != AuthAllowed || cam.Reason != 3 || cam.Indirect != "UNUSED" || cam.Target != "" ||
		!cam.Changed.Equal(time.Unix(1700000000, 0)) {
		t.Errorf("camera: %+v", cam)
	}
	if mic := byKey("kTCCServiceMicrophone", "com.example.alpha"); mic.State != AuthDenied {
		t.Errorf("microphone: %+v", mic)
	}
	ph := byKey("kTCCServicePhotos", "com.example.beta")
	if ph.State != AuthLimited || !ph.Changed.IsZero() {
		t.Errorf("photos: %+v", ph)
	}
	ev := byKey("kTCCServiceAppleEvents", "com.example.alpha")
	if ev.Target != "com.example.beta" || ev.Indirect != "com.example.beta" {
		t.Errorf("automation: %+v", ev)
	}
	if p := byKey("kTCCServiceAccessibility", "/opt/example/tool"); p.Kind != KindPath || p.State != AuthAllowed {
		t.Errorf("path client: %+v", p)
	}
	if u := byKey("kTCCServiceCamera", "com.example.gamma"); u.State != AuthUnknown || u.Kind != KindBundle {
		t.Errorf("unknown auth_value: %+v", u)
	}
	if k := byKey("kTCCServiceCamera", "com.example.delta"); k.Kind != KindUnknown {
		t.Errorf("unknown client_type: %+v", k)
	}
	m := byKey("kTCCServiceMadeUp", "com.example.alpha")
	if _, described := PlainKey(m.Service); described {
		t.Error("an unknown service must be shown as not described")
	}
}

func TestUntestedVersionsAreUnknown(t *testing.T) {
	for _, v := range []int{36, 38, 0, 1000} {
		f := newFixture(t)
		f.build(t, PersonDB, v37(v)+rowsV37)
		wantUnknown(t, read(PersonDB), ReasonUntestedVersion)
		if ReasonText(ReasonUntestedVersion) != "macOS changed its privacy database; Preen cannot read it yet" {
			t.Error("text")
		}
	}
}

func TestMissingVersionRowIsUntested(t *testing.T) {
	f := newFixture(t)
	f.build(t, PersonDB, strings.Replace(v37(37), "INSERT INTO admin VALUES ('version', 37);", "", 1)+rowsV37)
	wantUnknown(t, read(PersonDB), ReasonUntestedVersion)
}

func TestVersionAsTextIsRead(t *testing.T) {
	f := newFixture(t)
	f.build(t, PersonDB, strings.Replace(v37(37), "value INTEGER NOT NULL", "value TEXT", 1)+rowsV37)
	if r := read(PersonDB); r.State != StateOK || r.Version != 37 {
		t.Fatalf("%+v", r)
	}
}

func TestMissingColumnIsUnknown(t *testing.T) {
	for _, col := range []string{"service", "client", "client_type", "auth_value", "auth_reason", "indirect_object_identifier", "flags", "last_modified"} {
		f := newFixture(t)
		sql := v37(37)
		// Rename the column, so the table still holds the same number.
		sql = strings.Replace(sql, "  "+col+" ", "  x_"+col+" ", 1)
		if col == "service" {
			sql = strings.Replace(v37(37), "service TEXT NOT NULL,", "x_service TEXT NOT NULL,", 1)
		}
		if !strings.Contains(sql, "x_"+col) {
			sql = strings.Replace(v37(37), " "+col+" ", " x_"+col+" ", 1)
		}
		sql = strings.ReplaceAll(sql, "PRIMARY KEY (service, client, client_type, indirect_object_identifier)", "PRIMARY KEY (rowid_dummy)")
		sql = strings.Replace(sql, "last_modified INTEGER NOT NULL DEFAULT 0,", "last_modified INTEGER NOT NULL DEFAULT 0, rowid_dummy INTEGER,", 1)
		f.build(t, PersonDB, sql)
		wantUnknown(t, read(PersonDB), ReasonWrongColumns)
	}
}

func TestColumnOfAnotherTypeIsUnknown(t *testing.T) {
	f := newFixture(t)
	f.build(t, PersonDB, strings.Replace(v37(37), "client_type INTEGER NOT NULL", "client_type TEXT NOT NULL", 1))
	wantUnknown(t, read(PersonDB), ReasonWrongColumns)
}

func TestNoAdminTableIsUnknown(t *testing.T) {
	f := newFixture(t)
	f.build(t, PersonDB, "CREATE TABLE other (a TEXT);")
	wantUnknown(t, read(PersonDB), ReasonUntestedVersion)
}

func TestAnEmptyDatabaseIsUnknown(t *testing.T) {
	f := newFixture(t)
	f.build(t, PersonDB, "CREATE TABLE x (a TEXT); DROP TABLE x;")
	wantUnknown(t, read(PersonDB), ReasonUntestedVersion)
}

func TestNotADatabase(t *testing.T) {
	f := newFixture(t)
	if err := os.MkdirAll(f.folder(PersonDB), 0o755); err != nil {
		t.Fatal(err)
	}
	junk := strings.Repeat("this is not a database file at all\n", 200)
	if err := os.WriteFile(f.file(PersonDB), []byte(junk), 0o644); err != nil {
		t.Fatal(err)
	}
	wantUnknown(t, read(PersonDB), ReasonNotDatabase)
	got, _ := os.ReadFile(f.file(PersonDB))
	if string(got) != junk {
		t.Error("the file was changed")
	}
}

func TestRowBound(t *testing.T) {
	build := func(n int) string {
		return v37(37) + fmt.Sprintf(`
WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM c WHERE i < %d)
INSERT INTO access (service, client, client_type, auth_value, auth_reason, auth_version, indirect_object_identifier, flags, last_modified)
SELECT 'kTCCServiceCamera', 'com.example.app' || i, 0, 2, 3, 1, 'UNUSED', 0, 1 FROM c;`, n)
	}
	f := newFixture(t)
	f.build(t, PersonDB, build(20000))
	if r := read(PersonDB); r.State != StateOK || len(r.Rows) != 20000 {
		t.Fatalf("at the bound: %s %s %d", r.State, r.Reason, len(r.Rows))
	}
	f.build(t, SystemDB, build(20001))
	wantUnknown(t, read(SystemDB), ReasonTooManyRows)
}

func TestLongValuesAreLeftOut(t *testing.T) {
	f := newFixture(t)
	long := strings.Repeat("a", 1025)
	edge := strings.Repeat("b", 1024)
	f.build(t, PersonDB, v37(37)+fmt.Sprintf(`
INSERT INTO access (service, client, client_type, auth_value, auth_reason, auth_version, indirect_object_identifier, flags, last_modified) VALUES
 ('kTCCServiceCamera', '%s', 0, 2, 3, 1, 'UNUSED', 0, 1),
 ('kTCCServiceCamera', '%s', 0, 2, 3, 1, 'UNUSED', 0, 1),
 ('kTCCServiceCamera', 'com.example.ok', 0, 2, 3, 1, '%s', 0, 1),
 ('kTCCServiceCamera', 'com.example.fine', 0, 2, 3, 1, 'UNUSED', 0, 1);`, long, edge, long))
	r := read(PersonDB)
	if r.State != StateOK || r.Skipped != 2 || len(r.Rows) != 2 {
		t.Fatalf("%+v", r)
	}
}

func TestEmptyClientIsLeftOut(t *testing.T) {
	f := newFixture(t)
	f.build(t, PersonDB, v37(37)+`INSERT INTO access (service, client, client_type, auth_value, auth_reason, auth_version, indirect_object_identifier, flags, last_modified) VALUES ('kTCCServiceCamera', '', 0, 2, 3, 1, 'UNUSED', 0, 1);`)
	if r := read(PersonDB); r.State != StateOK || r.Skipped != 1 || len(r.Rows) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestMissingFileAndFolder(t *testing.T) {
	f := newFixture(t)
	wantUnknown(t, read(PersonDB), ReasonNotFound)
	if err := os.MkdirAll(f.folder(PersonDB), 0o755); err != nil {
		t.Fatal(err)
	}
	wantUnknown(t, read(PersonDB), ReasonNotFound)
}

func TestNoFakeRootFailsClosed(t *testing.T) {
	// No root is set: a test build never falls back to the real folders.
	wantUnknown(t, read(PersonDB), ReasonNoHome)
	wantUnknown(t, read(SystemDB), ReasonNoHome)
	wantUnknown(t, ReadTCC(context.Background(), Which("other")), ReasonNoHome)
}

func TestLinkInsteadOfTheFile(t *testing.T) {
	f := newFixture(t)
	f.build(t, PersonDB, v37(37)+rowsV37)
	real := f.file(PersonDB) + ".real"
	if err := os.Rename(f.file(PersonDB), real); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, f.file(PersonDB)); err != nil {
		t.Fatal(err)
	}
	wantUnknown(t, read(PersonDB), ReasonLink)
}

func TestLinkInsteadOfAFolder(t *testing.T) {
	f := newFixture(t)
	f.build(t, SystemDB, v37(37)+rowsV37)
	moved := f.folder(SystemDB) + "-real"
	if err := os.Rename(f.folder(SystemDB), moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, f.folder(SystemDB)); err != nil {
		t.Fatal(err)
	}
	wantUnknown(t, read(SystemDB), ReasonLink)
}

func TestNotARegularFile(t *testing.T) {
	f := newFixture(t)
	if err := os.MkdirAll(f.file(PersonDB), 0o755); err != nil {
		t.Fatal(err)
	}
	wantUnknown(t, read(PersonDB), ReasonNotRegular)
}

func TestWrongOwner(t *testing.T) {
	f := newFixture(t)
	f.build(t, PersonDB, v37(37)+rowsV37)
	f.build(t, SystemDB, v37(37)+rowsV37)
	defer SetExpectedOwnerForTest(PersonDB, uint32(os.Getuid())+1)()
	wantUnknown(t, read(PersonDB), ReasonWrongOwner)
	// The system database is expected to belong to root. Here it is expected
	// to belong to the test user, so it reads.
	if r := read(SystemDB); r.State != StateOK {
		t.Fatalf("%+v", r)
	}
	defer SetExpectedOwnerForTest(SystemDB, 0)()
	if os.Getuid() != 0 {
		wantUnknown(t, read(SystemDB), ReasonWrongOwner)
	}
}

func TestWritableByGroupOrOthers(t *testing.T) {
	for _, mode := range []os.FileMode{0o664, 0o646, 0o666, 0o620} {
		f := newFixture(t)
		f.build(t, PersonDB, v37(37)+rowsV37)
		if err := os.Chmod(f.file(PersonDB), mode); err != nil {
			t.Fatal(err)
		}
		wantUnknown(t, read(PersonDB), ReasonWritableByOther)
	}
	f := newFixture(t)
	f.build(t, PersonDB, v37(37)+rowsV37)
	if err := os.Chmod(f.file(PersonDB), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := read(PersonDB); r.State != StateOK {
		t.Fatalf("mode 600 must read: %+v", r)
	}
}

func TestUnreadableFile(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every file")
	}
	f := newFixture(t)
	f.build(t, SystemDB, v37(37)+rowsV37)
	if err := os.Chmod(f.file(SystemDB), 0o000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(f.file(SystemDB), 0o644)
	wantUnknown(t, read(SystemDB), ReasonNoAccess)
}

func TestFileReplacedBeforeOpening(t *testing.T) {
	f := newFixture(t)
	f.build(t, PersonDB, v37(37)+rowsV37)
	other := filepath.Join(t.TempDir(), "TCC.db")
	if err := BuildDatabaseForTest(other, v37(37)); err != nil {
		t.Fatal(err)
	}
	os.Chmod(other, 0o644)
	defer SetBeforeOpenForTest(func(Which) {
		if err := os.Rename(other, f.file(PersonDB)); err != nil {
			t.Error(err)
		}
	})()
	wantUnknown(t, read(PersonDB), ReasonChanged)
}

func TestFileReplacedDuringTheRead(t *testing.T) {
	f := newFixture(t)
	f.build(t, SystemDB, v37(37)+rowsV37)
	other := filepath.Join(t.TempDir(), "TCC.db")
	if err := BuildDatabaseForTest(other, v37(37)); err != nil {
		t.Fatal(err)
	}
	os.Chmod(other, 0o644)
	defer SetAfterReadForTest(func(Which) {
		if err := os.Rename(other, f.file(SystemDB)); err != nil {
			t.Error(err)
		}
	})()
	wantUnknown(t, read(SystemDB), ReasonChanged)
}

func TestFileChangedInPlaceDuringTheRead(t *testing.T) {
	f := newFixture(t)
	f.build(t, SystemDB, v37(37)+rowsV37)
	defer SetAfterReadForTest(func(Which) {
		fh, err := os.OpenFile(f.file(SystemDB), os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			t.Error(err)
			return
		}
		fh.WriteString("x")
		fh.Close()
	})()
	wantUnknown(t, read(SystemDB), ReasonChanged)
}

func TestWriteAheadLogMeansMayBeBehind(t *testing.T) {
	f := newFixture(t)
	f.build(t, PersonDB, v37(37)+rowsV37)
	wal := filepath.Join(f.folder(PersonDB), "TCC.db-wal")
	if err := os.WriteFile(wal, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if r := read(PersonDB); r.State != StateOK || r.MayBeBehind {
		t.Fatalf("an empty log: %+v", r)
	}
	if err := os.WriteFile(wal, []byte("not empty"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := read(PersonDB)
	if r.State != StateOK || !r.MayBeBehind || len(r.Rows) != 8 {
		t.Fatalf("a log with content: %s %v %d", r.State, r.MayBeBehind, len(r.Rows))
	}
	// The log is not touched.
	if got, _ := os.ReadFile(wal); string(got) != "not empty" {
		t.Error("the log was changed")
	}
}

func TestReadingChangesNothing(t *testing.T) {
	f := newFixture(t)
	for _, w := range []Which{PersonDB, SystemDB} {
		f.build(t, w, v37(37)+rowsV37)
		os.WriteFile(filepath.Join(f.folder(w), "TCC.db-wal"), []byte("log"), 0o644)
	}
	hash := func(w Which) [32]byte {
		b, _ := os.ReadFile(f.file(w))
		return sha256.Sum256(b)
	}
	beforeP, beforeS := hash(PersonDB), hash(SystemDB)
	listP, listS := listing(t, f.home), listing(t, f.sys)
	for i := 0; i < 3; i++ {
		read(PersonDB)
		read(SystemDB)
	}
	if hash(PersonDB) != beforeP || hash(SystemDB) != beforeS {
		t.Error("a database changed")
	}
	if got := listing(t, f.home); got != listP {
		t.Errorf("a file appeared, vanished or changed beside the database:\nbefore:\n%s\nafter:\n%s", listP, got)
	}
	if got := listing(t, f.sys); got != listS {
		t.Errorf("a file appeared, vanished or changed beside the database:\nbefore:\n%s\nafter:\n%s", listS, got)
	}
}

func TestTheHandleRefusesEveryWrite(t *testing.T) {
	f := newFixture(t)
	f.build(t, PersonDB, v37(37)+rowsV37)
	for _, immutable := range []bool{true, false} {
		d, err := openReadOnly(resolved(t, f.file(PersonDB)), immutable)
		if err != nil {
			t.Fatal(err)
		}
		for _, sql := range []string{
			"INSERT INTO access (service, client, client_type, auth_value, auth_reason, auth_version) VALUES ('a','b',0,0,0,0)",
			"DELETE FROM access",
			"UPDATE admin SET value = 1",
			"CREATE TABLE evil (a)",
			"DROP TABLE access",
			"ATTACH DATABASE '/tmp/x.db' AS evil",
			"UPDATE sqlite_master SET sql = sql",
		} {
			if err := d.execRaw(sql); err == nil {
				t.Errorf("immutable=%v: %q was accepted", immutable, sql)
			}
		}
		// Even with the schema left alone, a write after query_only is refused.
		if err := d.run(stmtQueryOnly, 0, nil); err != nil {
			t.Fatal(err)
		}
		if err := d.execRaw("INSERT INTO admin VALUES ('x', 1)"); err == nil {
			t.Error("a write after query_only was accepted")
		}
		d.close()
	}
	if read(PersonDB).State != StateOK {
		t.Error("the database no longer reads")
	}
}

func TestOnlyFixedStatementsRun(t *testing.T) {
	f := newFixture(t)
	f.build(t, PersonDB, v37(37)+rowsV37)
	d, err := openReadOnly(resolved(t, f.file(PersonDB)), true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	if err := d.run(stmtID(-1), 1, nil); err == nil {
		t.Error("a statement outside the list ran")
	}
	if err := d.run(stmtCount, 1, nil); err == nil {
		t.Error("a statement outside the list ran")
	}
	for i := stmtID(0); i < stmtCount; i++ {
		text := strings.ToUpper(stmtText[i])
		if !strings.HasPrefix(text, "SELECT ") && !strings.HasPrefix(text, "PRAGMA ") {
			t.Errorf("statement %d is neither a SELECT nor a PRAGMA", i)
		}
		for _, w := range []string{"INSERT", "UPDATE", "DELETE", "CREATE", "DROP", "ALTER", "ATTACH", "VACUUM", "REPLACE"} {
			if strings.Contains(text, w) {
				t.Errorf("statement %d holds %s", i, w)
			}
		}
	}
	// The row statement names only the columns of design 5.2.
	for _, banned := range []string{"csreq", "indirect_object_code_identity", "pid", "boot_uuid", "*"} {
		if strings.Contains(stmtText[stmtRows], banned) {
			t.Errorf("the row statement selects %q", banned)
		}
	}
}

func TestOpenRefusesBadPaths(t *testing.T) {
	for _, p := range []string{"", "relative/TCC.db", "/a\x00b"} {
		if _, err := openReadOnly(p, true); err == nil {
			t.Errorf("%q was opened", p)
		}
	}
	// A link in the last component is refused by the library itself.
	dir := t.TempDir()
	real := filepath.Join(dir, "real.db")
	if err := BuildDatabaseForTest(real, "CREATE TABLE t (a);"); err != nil {
		t.Fatal(err)
	}
	real = resolved(t, real)
	link := filepath.Join(filepath.Dir(real), "link.db")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if d, err := openReadOnly(link, false); err == nil {
		d.close()
		t.Error("a link was opened")
	}
}

func TestPathWithURICharacters(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a?b#c%d")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "x.db")
	if err := BuildDatabaseForTest(p, v37(37)+rowsV37); err != nil {
		t.Fatal(err)
	}
	p = resolved(t, p)
	d, err := openReadOnly(p, true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	res, reason := readRows(d, TCCResult{State: StateOK})
	if reason != "" || len(res.Rows) != 8 {
		t.Fatalf("%q %d", reason, len(res.Rows))
	}
}

func TestSlowReadIsUnknown(t *testing.T) {
	f := newFixture(t)
	f.build(t, PersonDB, v37(37)+rowsV37)
	defer SetReadTimeoutForTest(time.Nanosecond)()
	wantUnknown(t, read(PersonDB), ReasonTooSlow)
}

func TestCancelledContext(t *testing.T) {
	f := newFixture(t)
	f.build(t, PersonDB, v37(37)+rowsV37)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	wantUnknown(t, ReadTCC(ctx, PersonDB), ReasonCancelled)
}

func TestDetailNeverHoldsDatabaseContent(t *testing.T) {
	f := newFixture(t)
	f.build(t, PersonDB, v37(36)+rowsV37)
	r := read(PersonDB)
	for _, secret := range []string{"com.example", "kTCCService", "/opt/example"} {
		if strings.Contains(r.Detail, secret) || strings.Contains(r.Reason, secret) {
			t.Errorf("the answer carries %q", secret)
		}
	}
}

func TestTestedVersionsList(t *testing.T) {
	v := TestedVersions()
	if len(v) != 1 || v[0] != 37 {
		t.Fatalf("%v", v)
	}
	v[0] = 99
	if TestedVersions()[0] != 37 {
		t.Error("the list can be changed from outside")
	}
}

func TestSystemDatabaseWithALogCreatesNoSharedIndex(t *testing.T) {
	f := newFixture(t)
	f.build(t, SystemDB, v37(37)+rowsV37)
	wal := filepath.Join(f.folder(SystemDB), "TCC.db-wal")
	if err := os.WriteFile(wal, []byte("not empty"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := listing(t, f.sys)
	r := read(SystemDB)
	if r.State != StateOK || !r.MayBeBehind || len(r.Rows) != 8 {
		t.Fatalf("%+v", r)
	}
	if listing(t, f.sys) != before {
		t.Error("a file appeared or changed beside the system database")
	}
	for _, name := range []string{"TCC.db-shm", "TCC.db-journal"} {
		if _, err := os.Lstat(filepath.Join(f.folder(SystemDB), name)); err == nil {
			t.Errorf("%s was created", name)
		}
	}
}

func TestDevFdOpeningReadsTheOpenedFile(t *testing.T) {
	// SQLite is given /dev/fd/N of a file opened through the folder handle. It
	// reads that file even after the name is gone.
	f := newFixture(t)
	f.build(t, PersonDB, v37(37)+rowsV37)
	defer SetBeforeOpenForTest(nil)()
	fh, err := os.Open(f.file(PersonDB))
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	if err := os.Remove(f.file(PersonDB)); err != nil {
		t.Fatal(err)
	}
	d, err := openReadOnly("/dev/fd/"+itoa(int(fh.Fd())), true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	res, reason := readRows(d, TCCResult{State: StateOK})
	if reason != "" || len(res.Rows) != 8 {
		t.Fatalf("%q %d", reason, len(res.Rows))
	}
}

func TestSwappedParentFolderIsNotFollowed(t *testing.T) {
	for _, w := range []Which{PersonDB, SystemDB} {
		f := newFixture(t)
		f.build(t, w, v37(37)+rowsV37)
		// An impostor folder, holding a database with no rows, is put in the
		// place of the real one between the checks and the open.
		impostor := filepath.Join(t.TempDir(), "com.apple.TCC")
		if err := os.MkdirAll(impostor, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := BuildDatabaseForTest(filepath.Join(impostor, "TCC.db"), v37(37)); err != nil {
			t.Fatal(err)
		}
		os.Chmod(filepath.Join(impostor, "TCC.db"), 0o644)
		restore := SetBeforeOpenForTest(func(Which) {
			if err := os.Rename(f.folder(w), f.folder(w)+"-old"); err != nil {
				t.Error(err)
				return
			}
			if err := os.Rename(impostor, f.folder(w)); err != nil {
				t.Error(err)
			}
		})
		r := read(w)
		restore()
		if r.State != StateOK || len(r.Rows) != 8 {
			t.Fatalf("%s: the swapped folder was read: %+v", w, r)
		}
	}
}

func TestCancelledDuringTheReadIsCancelled(t *testing.T) {
	f := newFixture(t)
	f.build(t, PersonDB, v37(37)+rowsV37)
	ctx, cancel := context.WithCancel(context.Background())
	defer SetBeforeOpenForTest(func(Which) { cancel() })()
	wantUnknown(t, ReadTCC(ctx, PersonDB), ReasonCancelled)
	cancel()
}
