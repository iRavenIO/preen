package perms

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/paths"
)

// Which database is read.
type Which string

const (
	// PersonDB is the database of this person.
	PersonDB Which = "person"
	// SystemDB is the database of the whole Mac.
	SystemDB Which = "system"
)

// States of a source.
const (
	StateOK      = "ok"
	StateUnknown = "unknown"
)

// Reasons a database is unknown. Each stands for a fixed sentence, see
// ReasonText; none carries anything of the database.
const (
	ReasonNoAccess        = "no-access"
	ReasonNotFound        = "not-found"
	ReasonLink            = "link"
	ReasonNotRegular      = "not-regular"
	ReasonWrongOwner      = "wrong-owner"
	ReasonWritableByOther = "writable-by-others"
	ReasonNotDatabase     = "not-database"
	ReasonUntestedVersion = "untested-version"
	ReasonWrongColumns    = "wrong-columns"
	ReasonTooManyRows     = "too-many-rows"
	ReasonTooSlow         = "too-slow"
	ReasonChanged         = "changed"
	ReasonOpenFailed      = "open-failed"
	ReasonReadFailed      = "read-failed"
	ReasonNoHome          = "no-home"
	ReasonCancelled       = "cancelled"
	ReasonMalformed       = "malformed"
	ReasonTooLarge        = "too-large"
	ReasonNoProgram       = "no-program"
	ReasonRunFailed       = "run-failed"
	ReasonAmbiguous       = "ambiguous"
	ReasonMacOSRefuses    = "macos-refuses"
	ReasonOtherDevice     = "other-device"
	ReasonMoved           = "moved"
	ReasonRootEngine      = "root-engine"
)

// ReasonVault is the old name of ReasonMacOSRefuses.
const ReasonVault = ReasonMacOSRefuses

var reasonText = map[string]string{
	ReasonNoAccess:        "Give Preen Full Disk Access to see them",
	ReasonNotFound:        "macOS keeps your privacy choices in a place Preen could not find just now.",
	ReasonLink:            "The privacy database is behind a link, so Preen does not read it",
	ReasonNotRegular:      "The privacy database is not a plain file, so Preen does not read it",
	ReasonWrongOwner:      "The privacy database belongs to another user than expected, so Preen does not read it",
	ReasonWritableByOther: "Other users can write to the privacy database, so Preen does not read it",
	ReasonNotDatabase:     "The privacy database is not in a form Preen knows",
	ReasonUntestedVersion: "macOS changed its privacy database; Preen cannot read it yet",
	ReasonWrongColumns:    "The privacy database has other columns than Preen expects",
	ReasonTooManyRows:     "The privacy database has more rows than Preen reads",
	ReasonTooSlow:         "Reading the privacy database took too long",
	ReasonChanged:         "The privacy database changed while Preen read it",
	ReasonOpenFailed:      "The privacy database could not be opened",
	ReasonReadFailed:      "The privacy database could not be read",
	ReasonNoHome:          "The folder of the privacy database could not be named",
	ReasonCancelled:       "The reading was cancelled",
	ReasonMalformed:       "The list is not in the form Preen expects",
	ReasonTooLarge:        "The list is larger than Preen reads",
	ReasonNoProgram:       "The system program that lists them could not be started safely",
	ReasonRunFailed:       "The system program that lists them failed",
	ReasonAmbiguous:       "macOS showed more than one place for your privacy choices, so Preen does not read any.",
	ReasonMacOSRefuses:    "macOS keeps this list to itself on this version.",
	ReasonOtherDevice:     "The privacy database is on another disk than expected, so Preen does not read it",
	ReasonMoved:           "macOS 27 keeps notification settings where Preen cannot read them.",
	ReasonRootEngine:      "The engine of the administrator never reads the privacy choices of a person.",
}

// ReasonText is the sentence for a reason; an unknown reason gets a general
// one.
func ReasonText(reason string) string {
	if t, ok := reasonText[reason]; ok {
		return t
	}
	return "Preen could not read it"
}

// testedVersions are the layout versions of the privacy database that were
// tested. A version that is not here is never read, even when the columns
// match (ruling 8).
var testedVersions = []int64{37}

// TestedVersions returns the layout versions that Preen reads.
func TestedVersions() []int64 { return append([]int64(nil), testedVersions...) }

// The bounds of one reading.
const (
	// readTimeout is the time one database may take.
	readTimeoutDefault = 5 * time.Second
	// MaxRows is the most rows one database may give.
	MaxRows = maxRows
)

// Kinds of the client of a row.
const (
	KindBundle  = "bundle"
	KindPath    = "path"
	KindUnknown = "unknown-kind"
)

// States of one permission.
const (
	AuthAllowed = "allowed"
	AuthDenied  = "denied"
	AuthLimited = "limited"
	AuthUnknown = "unknown"
)

// TCCRow is one decision of the privacy database: only the fields the design
// lists.
type TCCRow struct {
	// Service is the raw name, for example kTCCServiceCamera.
	Service string
	// Client is a bundle id or an absolute path, by Kind.
	Client string
	Kind   string
	// State is allowed, denied, limited or unknown.
	State string
	// Reason is auth_reason as the database holds it, for the record only.
	Reason int64
	// Indirect is indirect_object_identifier as stored.
	Indirect string
	// Target is the bundle id of the app that is controlled, for an Automation
	// row; empty for every other row.
	Target string
	// Changed is the time of the last change, zero when the row has none.
	Changed time.Time
}

// TCCResult is what one database gave.
type TCCResult struct {
	Which Which
	// State is ok or unknown. Reason and Detail say why a database is
	// unknown.
	State  string
	Reason string
	Detail string
	// Version is the layout version, 0 when it was not read.
	Version int64
	// Place says where the person's database was read: legacy or container.
	// It is empty for the system database and when no place was found.
	Place string
	// Container is the UUID of the container folder, when Place is container.
	Container string
	// Path is the file that was meant to be read, empty when no place was
	// found. It is for the doctor report only.
	Path string
	// Step names the folder, or the file, at which the read stopped, and Errno
	// the name of the system error there (for example EPERM). Both are empty
	// when the read worked, and Errno is empty when a check failed, not a call.
	Step  string
	Errno string
	// MayBeBehind is true when changes of the last minutes may be missing.
	MayBeBehind bool
	// Skipped counts rows that were left out: a value that is too long, or a
	// missing client or service.
	Skipped int
	Rows    []TCCRow
}

func unknown(w Which, reason string) TCCResult {
	return TCCResult{Which: w, State: StateUnknown, Reason: reason, Detail: ReasonText(reason)}
}

// trace records where a read went and where it stopped. Only the first stop
// counts.
type trace struct {
	place, uuid, path string
	step, errno       string
}

// note records the step at which a read stopped and, when err is a system
// error, its name. A nil trace records nothing.
func (t *trace) note(step string, err error) {
	if t == nil || t.step != "" {
		return
	}
	t.step = step
	if err != nil {
		t.errno = errnoName(err)
	}
}

// errnoName names the system error in err, for example EPERM. A link found
// where a folder was needed is named "link". Anything else has no name.
func errnoName(err error) string {
	var e unix.Errno
	switch {
	case errors.As(err, &e):
		if n := unix.ErrnoName(e); n != "" {
			return n
		}
		return "errno " + strconv.Itoa(int(e))
	case errors.Is(err, fsx.ErrLink):
		return "link"
	}
	return ""
}

// location says where a database lies: the base folder it is named below, and
// the folders from there.
type location struct {
	base  string
	parts []string
}

var tccParts = []string{"Library", "Application Support", "com.apple.TCC"}

const tccFile = "TCC.db"
const tccWAL = "TCC.db-wal"

func locate(w Which) (location, error) {
	switch w {
	case PersonDB:
		home, err := paths.Expand("~")
		if err != nil {
			return location{}, err
		}
		return location{base: home, parts: tccParts}, nil
	case SystemDB:
		root, err := paths.SystemRoot()
		if err != nil {
			return location{}, err
		}
		return location{base: root, parts: tccParts}, nil
	}
	return location{}, errors.New("perms: unknown database")
}

// mapOSError turns a file system error into a reason.
func mapOSError(err error) string {
	switch {
	case errors.Is(err, fsx.ErrLink), errors.Is(err, unix.ELOOP):
		return ReasonLink
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, unix.ENOTDIR):
		return ReasonNotFound
	case errors.Is(err, fs.ErrPermission), errors.Is(err, unix.EPERM), errors.Is(err, unix.EACCES):
		return ReasonNoAccess
	}
	return ReasonOpenFailed
}

// sameFile says whether two looks at a file saw the same, unchanged file.
func sameFile(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Size == b.Size &&
		a.Mtim == b.Mtim && a.Mode&unix.S_IFMT == b.Mode&unix.S_IFMT
}

// openLegacy opens the folder of a database that lies below a base folder:
// the person's home, or the root of the system.
//
// Every folder is opened for search only. A folder that macOS keeps closed for
// reading can still be walked, and nothing here can list one.
func openLegacy(w Which, tr *trace) (*fsx.SearchDir, string) {
	loc, err := locate(w)
	if err != nil {
		return nil, ReasonNoHome
	}
	base, err := filepath.EvalSymlinks(loc.base)
	if err != nil {
		tr.note(loc.base, err)
		return nil, mapOSError(err)
	}
	tr.path = filepath.Join(append(append([]string{base}, loc.parts...), tccFile)...)
	cur, err := fsx.OpenRootSearch(base)
	if err != nil {
		tr.note(base, err)
		return nil, mapOSError(err)
	}
	for _, p := range loc.parts {
		next, oerr := cur.OpenDirSearch(p)
		cur.Close()
		if oerr != nil {
			tr.note(p, oerr)
			return nil, mapOSError(oerr)
		}
		cur = next
	}
	return cur, ""
}

// openPlace finds and opens the folder of a database. For the person's database
// on macOS 27 and later the locator names the place first; before that the old
// place is opened as it always was.
func openPlace(w Which, tr *trace) (dir *fsx.SearchDir, place, reason string) {
	if w != PersonDB {
		d, r := openLegacy(w, tr)
		return d, "", r
	}
	// The root engine never reads the person's database (design 4.2).
	if effectiveUID() == 0 {
		return nil, "", ReasonRootEngine
	}
	if m := macOSMajor(); m != 0 && m < firstContainerMajor {
		tr.place = PlaceLegacy
		d, r := openLegacy(w, tr)
		return d, PlaceLegacy, r
	}
	f, r := locatePerson()
	if r != "" {
		return nil, "", r
	}
	if f.place == PlaceLegacy {
		tr.place = PlaceLegacy
		d, r := openLegacy(w, tr)
		return d, PlaceLegacy, r
	}
	tr.place = PlaceContainer
	d, r := openContainer(f.uuid, tr)
	return d, PlaceContainer, r
}

// ReadTCC reads one privacy database, read only. It never writes, never
// copies and never changes the database, its log or its folder. Every failure
// is an unknown result with a reason.
func ReadTCC(ctx context.Context, w Which) TCCResult {
	if err := ctx.Err(); err != nil {
		return unknown(w, ReasonCancelled)
	}
	var tr trace
	dir, place, reason := openPlace(w, &tr)
	// fail makes the result of a failure. A refusal while Full Disk Access is
	// on means the system keeps the file from every other app: the reason then
	// is not a missing grant, and the person is not sent to the settings.
	fail := func(reason string) TCCResult {
		if reason == ReasonNoAccess && fdaGranted() {
			reason = ReasonMacOSRefuses
		}
		r := unknown(w, reason)
		r.Place = place
		r.Container, r.Path, r.Step, r.Errno = tr.uuid, tr.path, tr.step, tr.errno
		return r
	}
	if reason != "" {
		return fail(reason)
	}
	defer dir.Close()

	id, st, err := dir.Lstat(tccFile)
	if err != nil {
		tr.note(tccFile, err)
		return fail(mapOSError(err))
	}
	switch id.Type {
	case unix.S_IFREG:
	case unix.S_IFLNK:
		tr.note(tccFile, nil)
		return fail(ReasonLink)
	default:
		tr.note(tccFile, nil)
		return fail(ReasonNotRegular)
	}
	if st.Uid != expectedOwner(w) {
		tr.note(tccFile, nil)
		return fail(ReasonWrongOwner)
	}
	if st.Mode&0o022 != 0 {
		tr.note(tccFile, nil)
		return fail(ReasonWritableByOther)
	}
	if st.Size > maxDatabaseBytes {
		tr.note(tccFile, nil)
		return fail(ReasonTooLarge)
	}
	if w == PersonDB && place == PlaceContainer {
		// A container folder is on the data volume; so is its file.
		if dev, derr := dataDevice(); derr != nil || uint64(uint32(st.Dev)) != dev {
			return fail(ReasonOtherDevice)
		}
	}

	res := TCCResult{Which: w, State: StateOK, Place: place, Container: tr.uuid, Path: tr.path}
	// Both databases are read as they are on disk (immutable): SQLite takes no
	// lock and creates or touches neither a -wal nor a -shm file. A log that
	// still holds changes is therefore not seen.
	if _, wst, werr := dir.Lstat(tccWAL); werr == nil {
		if wst.Size > 0 || wst.Mode&unix.S_IFMT != unix.S_IFREG {
			res.MayBeBehind = true
		}
	} else if !errors.Is(werr, fs.ErrNotExist) {
		res.MayBeBehind = true
	}

	beforeOpen(w)
	// The file is opened through the folder's handle, so a parent folder that
	// is swapped now changes nothing, and SQLite is given the open descriptor
	// as /dev/fd/N: it opens that very file, not a name.
	f, err := dir.OpenFile(tccFile)
	if err != nil {
		tr.note(tccFile, err)
		return fail(mapOSError(err))
	}
	defer f.Close()
	var fst unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &fst); err != nil || !sameFile(st, fst) {
		return fail(ReasonChanged)
	}
	d, err := openReadOnly("/dev/fd/"+strconv.Itoa(int(f.Fd())), true)
	if err != nil {
		tr.note(tccFile, nil)
		return fail(mapSQL(err, ReasonOpenFailed))
	}
	defer d.close()

	timeout := readTimeout()
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-rctx.Done():
			d.interrupt()
		case <-stop:
		}
	}()
	out, reason := readRows(d, res)
	close(stop)
	<-done
	switch {
	case ctx.Err() != nil:
		return fail(ReasonCancelled)
	case errors.Is(rctx.Err(), context.DeadlineExceeded):
		return fail(ReasonTooSlow)
	case reason != "":
		return fail(reason)
	}

	afterRead(w)
	var fst2 unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &fst2); err != nil || !sameFile(st, fst2) {
		return fail(ReasonChanged)
	}
	_, st3, err := dir.Lstat(tccFile)
	if err != nil || !sameFile(st, st3) {
		return fail(ReasonChanged)
	}
	return out
}

// mapSQL turns a library error into a reason; other is used when the code says
// nothing more.
func mapSQL(err error, other string) string {
	switch codeOf(err) {
	case sqliteAuth, sqlitePerm:
		return ReasonNoAccess
	case sqliteNotADB:
		return ReasonNotDatabase
	case sqliteInterrupt:
		return ReasonTooSlow
	case sqliteCantOpen:
		return ReasonNoAccess
	}
	return other
}

// wantColumns are the columns of the table access that Preen needs, with the
// declared type of each.
var wantColumns = map[string]string{
	"service":                    "TEXT",
	"client":                     "TEXT",
	"client_type":                "INTEGER",
	"auth_value":                 "INTEGER",
	"auth_reason":                "INTEGER",
	"indirect_object_identifier": "TEXT",
	"flags":                      "INTEGER",
	"last_modified":              "INTEGER",
}

// readRows runs the fixed statements on an open database. It returns the
// result, or a reason when the database is unknown.
func readRows(d *db, res TCCResult) (TCCResult, string) {
	if err := d.run(stmtQueryOnly, 0, nil); err != nil {
		return res, mapSQL(err, ReasonOpenFailed)
	}

	var version int64
	var haveVersion bool
	err := d.run(stmtVersion, 1, func(c []cell) bool {
		switch c[0].Kind {
		case cellInt:
			version, haveVersion = c[0].Int, true
		case cellText:
			if v, ok := parseInt(c[0].Text); ok {
				version, haveVersion = v, true
			}
		}
		return false
	})
	if err != nil {
		if codeOf(err) == sqliteErr {
			// No admin table: a layout Preen has not tested.
			return res, ReasonUntestedVersion
		}
		return res, mapSQL(err, ReasonReadFailed)
	}
	if !haveVersion || !testedVersion(version) {
		return res, ReasonUntestedVersion
	}
	res.Version = version

	have := map[string]string{}
	err = d.run(stmtColumns, 3, func(c []cell) bool {
		if c[1].Kind == cellText && c[2].Kind == cellText {
			have[c[1].Text] = strings.ToUpper(c[2].Text)
		}
		return true
	})
	if err != nil {
		return res, mapSQL(err, ReasonReadFailed)
	}
	for name, typ := range wantColumns {
		if have[name] != typ {
			return res, ReasonWrongColumns
		}
	}

	n := 0
	tooMany := false
	err = d.run(stmtRows, 7, func(c []cell) bool {
		n++
		if n > maxRows {
			tooMany = true
			return false
		}
		row, ok := rowOf(c)
		if !ok {
			res.Skipped++
			return true
		}
		res.Rows = append(res.Rows, row)
		return true
	})
	if err != nil {
		return res, mapSQL(err, ReasonReadFailed)
	}
	if tooMany {
		return res, ReasonTooManyRows
	}
	return res, ""
}

func testedVersion(v int64) bool {
	for _, t := range testedVersions {
		if t == v {
			return true
		}
	}
	return false
}

func parseInt(s string) (int64, bool) {
	if s == "" || len(s) > 18 {
		return 0, false
	}
	var v int64
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		v = v*10 + int64(s[i]-'0')
	}
	return v, true
}

// rowOf maps the seven cells of a row. ok is false for a row that cannot be
// listed: no service, no client, or a value that is too long.
func rowOf(c []cell) (TCCRow, bool) {
	svc, client, ind := c[0], c[1], c[5]
	if svc.Kind != cellText || svc.TooLong || svc.Text == "" ||
		client.Kind != cellText || client.TooLong || client.Text == "" || ind.TooLong {
		return TCCRow{}, false
	}
	r := TCCRow{Service: svc.Text, Client: client.Text, State: AuthUnknown}
	switch {
	case c[2].Kind == cellInt && c[2].Int == 0:
		r.Kind = KindBundle
	case c[2].Kind == cellInt && c[2].Int == 1:
		r.Kind = KindPath
	default:
		r.Kind = KindUnknown
	}
	if c[3].Kind == cellInt {
		switch c[3].Int {
		case 0:
			r.State = AuthDenied
		case 2:
			r.State = AuthAllowed
		case 3:
			r.State = AuthLimited
		}
	}
	if c[4].Kind == cellInt {
		r.Reason = c[4].Int
	}
	if ind.Kind == cellText {
		r.Indirect = ind.Text
		if svc.Text == KeyPrefix+"AppleEvents" && ind.Text != "UNUSED" && ind.Text != "" {
			r.Target = ind.Text
		}
	}
	if c[6].Kind == cellInt && c[6].Int > 0 {
		r.Changed = time.Unix(c[6].Int, 0).UTC()
	}
	return r, true
}
