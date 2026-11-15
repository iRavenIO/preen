package perms

/*
#cgo LDFLAGS: -lsqlite3
#include <stdlib.h>
#include <sqlite3.h>

// preen_open opens a database read only through a URI. A link in the last
// component is refused by the library itself.
static int preen_open(const char *uri, sqlite3 **db) {
	return sqlite3_open_v2(uri, db,
		SQLITE_OPEN_READONLY | SQLITE_OPEN_URI | SQLITE_OPEN_NOFOLLOW | SQLITE_OPEN_FULLMUTEX, NULL);
}

// preen_defend turns on the defensive setting: no write to the schema or to a
// shadow table, whatever the SQL says.
static void preen_defend(sqlite3 *db) {
	int on = 0;
	sqlite3_db_config(db, SQLITE_DBCONFIG_DEFENSIVE, 1, &on);
}
*/
import "C"

import (
	"errors"
	"fmt"
	"strings"
	"unsafe"
)

// stmtID names one of the statements this package ever prepares. The text of
// each is fixed here; a caller cannot hand a statement in.
type stmtID int

const (
	stmtQueryOnly stmtID = iota
	stmtVersion
	stmtColumns
	stmtRows
	stmtCount
)

// maxRows is the most rows one database may give. The statement asks for one
// more, so that a database over the bound is told from one at the bound.
const maxRows = 20000

var stmtText = [stmtCount]string{
	stmtQueryOnly: "PRAGMA query_only = 1",
	stmtVersion:   "SELECT value FROM admin WHERE key = 'version'",
	stmtColumns:   "PRAGMA table_info(access)",
	stmtRows: "SELECT service, client, client_type, auth_value, auth_reason, " +
		"indirect_object_identifier, last_modified FROM access LIMIT 20001",
}

// maxValue is the longest text or blob that is kept; a longer one is marked
// and its bytes are never copied.
const maxValue = 1024

// Kinds of a cell.
const (
	cellNull = iota
	cellInt
	cellFloat
	cellText
	cellBlob
)

// cell is one value of a row.
type cell struct {
	Kind    int
	Int     int64
	Text    string
	TooLong bool
}

// Result codes of the library that the reader tells apart.
const (
	sqliteErr       = 1
	sqlitePerm      = 3
	sqliteInterrupt = 9
	sqliteCantOpen  = 14
	sqliteAuth      = 23
	sqliteNotADB    = 26
)

// sqlError carries the primary result code and no text of the database.
type sqlError struct {
	Code int
	What string
}

func (e *sqlError) Error() string { return fmt.Sprintf("sqlite: %s (code %d)", e.What, e.Code) }

func codeOf(err error) int {
	var se *sqlError
	if errors.As(err, &se) {
		return se.Code
	}
	return 0
}

// db is an open, read only database.
type db struct{ h *C.sqlite3 }

// escapeURIPath escapes the characters of a path that a SQLite URI reads as
// something else.
func escapeURIPath(p string) string {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		switch c := p[i]; c {
		case '%', '?', '#':
			fmt.Fprintf(&b, "%%%02X", c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// openReadOnly opens the file at an absolute path read only. immutable asks
// the library to take no lock and touch no log: the file is then read as it
// is on disk.
func openReadOnly(path string, immutable bool) (*db, error) {
	if !strings.HasPrefix(path, "/") || strings.IndexByte(path, 0) >= 0 {
		return nil, errors.New("perms: not an absolute path")
	}
	query := "mode=ro"
	if immutable {
		query = "immutable=1"
	}
	uri := C.CString("file:" + escapeURIPath(path) + "?" + query)
	defer C.free(unsafe.Pointer(uri))
	var h *C.sqlite3
	rc := C.preen_open(uri, &h)
	if rc != C.SQLITE_OK {
		code := int(rc) & 0xff
		if h != nil {
			C.sqlite3_close(h)
		}
		return nil, &sqlError{Code: code, What: "cannot open"}
	}
	C.preen_defend(h)
	return &db{h: h}, nil
}

// close releases the handle.
func (d *db) close() {
	if d != nil && d.h != nil {
		C.sqlite3_close(d.h)
		d.h = nil
	}
}

// interrupt asks a running statement to stop. It is safe from another
// goroutine.
func (d *db) interrupt() {
	if d != nil && d.h != nil {
		C.sqlite3_interrupt(d.h)
	}
}

func (d *db) fail(what string) error {
	return &sqlError{Code: int(C.sqlite3_extended_errcode(d.h)) & 0xff, What: what}
}

// run prepares one fixed statement and calls row with each row's cells; a
// statement without columns is only stepped. row returns false to stop. At
// most cols columns are read from each row.
func (d *db) run(id stmtID, cols int, row func(cells []cell) bool) error {
	if id < 0 || id >= stmtCount {
		return errors.New("perms: not a statement of this package")
	}
	text := C.CString(stmtText[id])
	defer C.free(unsafe.Pointer(text))
	var st *C.sqlite3_stmt
	if C.sqlite3_prepare_v2(d.h, text, -1, &st, nil) != C.SQLITE_OK {
		return d.fail("cannot prepare")
	}
	defer C.sqlite3_finalize(st)
	n := int(C.sqlite3_column_count(st))
	if cols > n {
		cols = n
	}
	for {
		switch rc := C.sqlite3_step(st); rc {
		case C.SQLITE_ROW:
			if row == nil {
				continue
			}
			cells := make([]cell, cols)
			for i := 0; i < cols; i++ {
				cells[i] = readCell(st, C.int(i))
			}
			if !row(cells) {
				return nil
			}
		case C.SQLITE_DONE:
			return nil
		default:
			return d.fail("cannot read")
		}
	}
}

func readCell(st *C.sqlite3_stmt, i C.int) cell {
	switch C.sqlite3_column_type(st, i) {
	case C.SQLITE_INTEGER:
		return cell{Kind: cellInt, Int: int64(C.sqlite3_column_int64(st, i))}
	case C.SQLITE_FLOAT:
		return cell{Kind: cellFloat}
	case C.SQLITE_TEXT:
		n := int(C.sqlite3_column_bytes(st, i))
		if n > maxValue {
			return cell{Kind: cellText, TooLong: true}
		}
		p := C.sqlite3_column_text(st, i)
		return cell{Kind: cellText, Text: C.GoStringN((*C.char)(unsafe.Pointer(p)), C.int(n))}
	case C.SQLITE_BLOB:
		return cell{Kind: cellBlob, TooLong: int(C.sqlite3_column_bytes(st, i)) > maxValue}
	}
	return cell{Kind: cellNull}
}
