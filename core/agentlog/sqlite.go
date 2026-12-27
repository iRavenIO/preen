package agentlog

// The SQLite binding of the opencode reader. It is not shared with core/perms:
// a common package would have to take statement texts from its callers, and
// this reader needs bound values, a busy timeout and reading a value in pieces.

/*
#cgo LDFLAGS: -lsqlite3
#include <stdlib.h>
#include <sqlite3.h>

// preen_log_open opens a database read only, with no link followed, and lets no
// schema and no statement write.
static int preen_log_open(const char *uri, sqlite3 **db, int busy) {
	int rc = sqlite3_open_v2(uri, db,
		SQLITE_OPEN_READONLY | SQLITE_OPEN_URI | SQLITE_OPEN_NOFOLLOW | SQLITE_OPEN_FULLMUTEX, NULL);
	if (rc != SQLITE_OK) {
		return rc;
	}
	int off = 0, on = 0;
	sqlite3_db_config(*db, SQLITE_DBCONFIG_DEFENSIVE, 1, &on);
	sqlite3_db_config(*db, SQLITE_DBCONFIG_TRUSTED_SCHEMA, 0, &off);
	return sqlite3_busy_timeout(*db, busy);
}

static int preen_log_bind_text(sqlite3_stmt *st, int i, const char *s, int n) {
	return sqlite3_bind_text(st, i, s, n, SQLITE_TRANSIENT);
}

static int preen_log_moved(sqlite3 *db) {
	int moved = 0;
	if (sqlite3_file_control(db, "main", SQLITE_FCNTL_HAS_MOVED, &moved) != SQLITE_OK) {
		return 1;
	}
	return moved;
}
*/
import "C"

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unsafe"
)

// busyTimeout is how long a statement waits for a lock of the writer.
const busyTimeout = 200 * time.Millisecond

var (
	// ErrBusy says that the database could not be read now: try again later.
	ErrBusy = errors.New("agentlog: the database is busy, try again later")
	// ErrSchema says that the database has not the tables that are known.
	ErrSchema = errors.New("agentlog: the database is not in a known form")
)

// stmtID names one of the statements that are ever prepared. Their texts are
// fixed here; values are bound.
type stmtID int

const (
	stmtQueryOnly stmtID = iota
	stmtBegin
	stmtCommit
	stmtColumnsSessionNew
	stmtColumnsMessageNew
	stmtColumnsSessionOld
	stmtColumnsMessageOld
	stmtColumnsPart
	stmtChangedNew
	stmtChangedOld
	stmtSessionNew
	stmtSessionOld
	stmtHasNew
	stmtListNew
	stmtLaterNew
	stmtListOld
	stmtMessageOld
	stmtLaterOld
	stmtCount
)

var stmtText = [stmtCount]string{
	stmtQueryOnly:         "PRAGMA query_only = 1",
	stmtBegin:             "BEGIN",
	stmtCommit:            "COMMIT",
	stmtColumnsSessionNew: "PRAGMA table_info(session_v2)",
	stmtColumnsMessageNew: "PRAGMA table_info(session_message)",
	stmtColumnsSessionOld: "PRAGMA table_info(session)",
	stmtColumnsMessageOld: "PRAGMA table_info(message)",
	stmtColumnsPart:       "PRAGMA table_info(part)",
	// A session changed when its row did, or when it got a message.
	stmtChangedNew: "SELECT id, changed FROM (SELECT substr(id, 1, 129) AS id, max(time_updated, " +
		"coalesce((SELECT max(time_created) FROM session_message WHERE session_message.session_id = session_v2.id), 0)) " +
		"AS changed FROM session_v2) WHERE changed >= ?1 ORDER BY changed DESC, id LIMIT 4097",
	stmtChangedOld: "SELECT substr(id, 1, 129), time_updated FROM session WHERE time_updated >= ?1 " +
		"ORDER BY time_updated DESC, id LIMIT 4097",
	stmtSessionNew: "SELECT substr(parent_id, 1, 129), substr(directory, 1, 4097), substr(version, 1, 257) " +
		"FROM session_v2 WHERE id = ?1",
	stmtSessionOld: "SELECT substr(parent_id, 1, 129), substr(directory, 1, 4097), substr(version, 1, 257) " +
		"FROM session WHERE id = ?1",
	stmtHasNew: "SELECT 1 FROM session_message WHERE session_id = ?1 LIMIT 1",
	stmtListNew: "SELECT rowid, substr(id, 1, 1025), substr(type, 1, 32), time_created FROM session_message " +
		"WHERE session_id = ?1 AND (time_created, id) > (?2, ?3) ORDER BY time_created, id LIMIT 64",
	stmtLaterNew: "SELECT 1 FROM session_message WHERE session_id = ?1 AND type = 'assistant' " +
		"AND time_created > ?2 LIMIT 1",
	stmtListOld: "SELECT rowid, substr(id, 1, 1025), substr(message_id, 1, 1025), time_created FROM part " +
		"WHERE session_id = ?1 AND (time_created, id) > (?2, ?3) ORDER BY time_created, id LIMIT 64",
	// The index of message by session is not counted on: a message is found by its id.
	stmtMessageOld: "SELECT rowid FROM message WHERE id = ?1",
	stmtLaterOld: "SELECT substr(message_id, 1, 1025) FROM part WHERE session_id = ?1 AND time_created > ?2 " +
		"AND message_id <> ?3 LIMIT 64",
}

// column is one value of a row: a number or a text.
type column struct {
	Int  int64
	Text string
}

type sqlDB struct{ h *C.sqlite3 }

// openSQL opens the file at an absolute path read only.
func openSQL(path string) (*sqlDB, error) {
	var b strings.Builder
	for i := 0; i < len(path); i++ {
		switch c := path[i]; c {
		case '%', '?', '#':
			fmt.Fprintf(&b, "%%%02X", c)
		default:
			b.WriteByte(c)
		}
	}
	uri := C.CString("file:" + b.String() + "?mode=ro")
	defer C.free(unsafe.Pointer(uri))
	var h *C.sqlite3
	if rc := C.preen_log_open(uri, &h, C.int(busyTimeout/time.Millisecond)); rc != C.SQLITE_OK {
		if h != nil {
			C.sqlite3_close(h)
		}
		return nil, sqlError(int(rc), "cannot open")
	}
	d := &sqlDB{h: h}
	if err := d.run(stmtQueryOnly, nil); err != nil {
		d.close()
		return nil, err
	}
	return d, nil
}

// sqlError tells a lock, which passes, from the other failures. A reader that
// may not write cannot recover a log either: the writer will.
func sqlError(code int, what string) error {
	switch code & 0xff {
	case C.SQLITE_BUSY, C.SQLITE_LOCKED, C.SQLITE_PROTOCOL, C.SQLITE_READONLY:
		return ErrBusy
	}
	return fmt.Errorf("agentlog: sqlite: %s (code %d)", what, code&0xff)
}

// errNoLog says that a database in the log mode has no log beside it. SQLite
// reads it only by writing one; opencode does that when it runs.
var errNoLog = fmt.Errorf("%w: it has no log beside it, which only opencode writes", ErrBusy)

func (d *sqlDB) fail(what string) error {
	// The database itself was opened, so what cannot be opened is its log.
	if C.sqlite3_errcode(d.h) == C.SQLITE_CANTOPEN {
		return errNoLog
	}
	return sqlError(int(C.sqlite3_extended_errcode(d.h)), what)
}

func (d *sqlDB) close() { C.sqlite3_close(d.h) }
func (d *sqlDB) readOnly() bool {
	m := C.CString("main")
	defer C.free(unsafe.Pointer(m))
	return C.sqlite3_db_readonly(d.h, m) == 1
}
func (d *sqlDB) moved() bool { return C.preen_log_moved(d.h) != 0 }

func (d *sqlDB) prepare(text string, args []any) (*C.sqlite3_stmt, error) {
	c := C.CString(text)
	defer C.free(unsafe.Pointer(c))
	var st *C.sqlite3_stmt
	if C.sqlite3_prepare_v2(d.h, c, -1, &st, nil) != C.SQLITE_OK {
		return nil, d.fail("cannot prepare")
	}
	for i, a := range args {
		var rc C.int
		switch v := a.(type) {
		case int64:
			rc = C.sqlite3_bind_int64(st, C.int(i+1), C.sqlite3_int64(v))
		case string:
			s := C.CString(v)
			rc = C.preen_log_bind_text(st, C.int(i+1), s, C.int(len(v)))
			C.free(unsafe.Pointer(s))
		}
		if rc != C.SQLITE_OK {
			C.sqlite3_finalize(st)
			return nil, d.fail("cannot bind")
		}
	}
	return st, nil
}

// rows gives the rows of a prepared statement and ends it.
func (d *sqlDB) rows(st *C.sqlite3_stmt, row func([]column)) error {
	defer C.sqlite3_finalize(st)
	n := int(C.sqlite3_column_count(st))
	for {
		switch C.sqlite3_step(st) {
		case C.SQLITE_ROW:
			if row == nil {
				continue
			}
			cells := make([]column, n)
			for i := range cells {
				switch C.sqlite3_column_type(st, C.int(i)) {
				case C.SQLITE_INTEGER, C.SQLITE_FLOAT:
					cells[i].Int = int64(C.sqlite3_column_int64(st, C.int(i)))
				case C.SQLITE_TEXT:
					p := C.sqlite3_column_text(st, C.int(i))
					m := C.sqlite3_column_bytes(st, C.int(i))
					cells[i].Text = C.GoStringN((*C.char)(unsafe.Pointer(p)), m)
				}
			}
			row(cells)
		case C.SQLITE_DONE:
			return nil
		default:
			return d.fail("cannot read")
		}
	}
}

// run runs one fixed statement with its values.
func (d *sqlDB) run(id stmtID, row func([]column), args ...any) error {
	st, err := d.prepare(stmtText[id], args)
	if err != nil {
		return err
	}
	return d.rows(st, row)
}

// plan gives how one fixed statement would be run, for the tests.
func (d *sqlDB) plan(id stmtID) (steps []string, err error) {
	st, err := d.prepare("EXPLAIN QUERY PLAN "+stmtText[id], nil)
	if err != nil {
		return nil, err
	}
	return steps, d.rows(st, func(v []column) { steps = append(steps, v[len(v)-1].Text) })
}

// The tables whose data column is read in pieces.
const (
	tableMessageNew = "session_message"
	tableMessageOld = "message"
	tablePart       = "part"
)

// piece is how much of a value is read at a time, and maxValueBytes the most
// of one value that is read at all.
const (
	piece         = 64 << 10
	maxValueBytes = 256 << 20
)

// data feeds the data column of one row to to, piece by piece. A value that
// cannot be read this way, or is past the limit, gives false.
func (d *sqlDB) data(table string, rowid int64, to func([]byte)) (bool, error) {
	db, t, col := C.CString("main"), C.CString(table), C.CString("data")
	defer C.free(unsafe.Pointer(db))
	defer C.free(unsafe.Pointer(t))
	defer C.free(unsafe.Pointer(col))
	var b *C.sqlite3_blob
	if rc := C.sqlite3_blob_open(d.h, db, t, col, C.sqlite3_int64(rowid), 0, &b); rc != C.SQLITE_OK {
		if rc == C.SQLITE_ERROR {
			return false, nil // the value is no text
		}
		return false, d.fail("cannot open a value")
	}
	defer C.sqlite3_blob_close(b)
	size := int(C.sqlite3_blob_bytes(b))
	if size > maxValueBytes {
		return false, nil
	}
	buf := make([]byte, piece)
	for at := 0; at < size; at += piece {
		n := min(piece, size-at)
		if rc := C.sqlite3_blob_read(b, unsafe.Pointer(&buf[0]), C.int(n), C.int(at)); rc != C.SQLITE_OK {
			return false, sqlError(int(rc), "cannot read a value")
		}
		to(buf[:n])
	}
	return true, nil
}
