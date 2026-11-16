package root

// The access list (ACL) of an entry the hand-over gives to the person is
// cleared, by the entry's descriptor, so that no entry of another account is
// left with rights on it, and Restore's staging folders are read for one in the
// same way. The system's own calls for it are in the C library; this file is the
// only one of the package that calls into C, and the text of its C code is fixed:
// the release guard compares it with one expected text, character by character.

/*
#include <sys/types.h>
#include <sys/acl.h>
#include <errno.h>

static int preen_clear_acl(int fd) {
	acl_t empty = acl_init(0);
	if (empty == NULL) {
		return -1;
	}
	int r = acl_set_fd_np(fd, empty, ACL_TYPE_EXTENDED);
	int saved = errno;
	acl_free(empty);
	errno = saved;
	return r;
}

static int preen_acl_entries(int fd) {
	acl_t list = acl_get_fd_np(fd, ACL_TYPE_EXTENDED);
	if (list == NULL) {
		if (errno == ENOENT) {
			return 0;
		}
		return -1;
	}
	acl_entry_t entry;
	int r = acl_get_entry(list, ACL_FIRST_ENTRY, &entry);
	int saved = errno;
	acl_free(list);
	errno = saved;
	if (r == 0) {
		return 1;
	}
	return 0;
}
*/
import "C"

// clearACL replaces the extended access list of the open entry with an empty
// one.
func clearACL(fd int) error {
	r, err := C.preen_clear_acl(C.int(fd))
	if r != 0 {
		if err == nil {
			return errACL
		}
		return err
	}
	return nil
}

// hasACL says whether the open entry has an extended access list with at least
// one entry. It reads, and changes nothing.
func hasACL(fd int) (bool, error) {
	r, err := C.preen_acl_entries(C.int(fd))
	switch {
	case r < 0:
		if err == nil {
			return false, errACL
		}
		return false, err
	case r > 0:
		return true, nil
	}
	return false, nil
}
