package owner

/*
#include <unistd.h>
#include <stdlib.h>

// preen_user_temp writes the per-user temporary folder from the system into
// buf. It returns the length, or 0 when the system does not give one.
static size_t preen_user_temp(char *buf, size_t n) {
	size_t r = confstr(_CS_DARWIN_USER_TEMP_DIR, buf, n);
	if (r == 0 || r > n) {
		return 0;
	}
	return r;
}
*/
import "C"

import (
	"errors"
	"unsafe"
)

// systemTempDir asks the system, not the environment, for the user's own
// temporary folder.
func systemTempDir() (string, error) {
	buf := (*C.char)(C.malloc(1024))
	defer C.free(unsafe.Pointer(buf))
	n := C.preen_user_temp(buf, 1024)
	if n == 0 {
		return "", errors.New("owner: the system gives no temporary folder")
	}
	return C.GoString(buf), nil
}
