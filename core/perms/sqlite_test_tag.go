//go:build preentest

package perms

/*
#include <stdlib.h>
#include <sqlite3.h>

static int preen_test_build(const char *path, const char *sql, char **msg) {
	sqlite3 *h = NULL;
	int rc = sqlite3_open_v2(path, &h, SQLITE_OPEN_READWRITE | SQLITE_OPEN_CREATE, NULL);
	if (rc == SQLITE_OK) {
		rc = sqlite3_exec(h, sql, NULL, NULL, msg);
	}
	sqlite3_close(h);
	return rc;
}

static int preen_test_exec(sqlite3 *h, const char *sql, char **msg) {
	return sqlite3_exec(h, sql, NULL, NULL, msg);
}
*/
import "C"

import (
	"errors"
	"unsafe"
)

// BuildDatabaseForTest creates a database file at path and runs the SQL on it.
// It exists only in test builds: a release build has no way to write one.
func BuildDatabaseForTest(path, sql string) error {
	p, s := C.CString(path), C.CString(sql)
	defer C.free(unsafe.Pointer(p))
	defer C.free(unsafe.Pointer(s))
	var msg *C.char
	rc := C.preen_test_build(p, s, &msg)
	if msg != nil {
		defer C.sqlite3_free(unsafe.Pointer(msg))
	}
	if rc != C.SQLITE_OK {
		return errors.New("sqlite: " + C.GoString(C.sqlite3_errstr(rc)))
	}
	return nil
}

// execRaw runs any SQL on an open reader handle, past the list of fixed
// statements, so that a test can prove the handle itself refuses a write.
func (d *db) execRaw(sql string) error {
	s := C.CString(sql)
	defer C.free(unsafe.Pointer(s))
	var msg *C.char
	rc := C.preen_test_exec(d.h, s, &msg)
	if msg != nil {
		defer C.sqlite3_free(unsafe.Pointer(msg))
	}
	if rc != C.SQLITE_OK {
		return &sqlError{Code: int(rc) & 0xff, What: "raw"}
	}
	return nil
}
