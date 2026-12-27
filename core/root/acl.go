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
#include <bsm/audit.h>
#include <membership.h>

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

static int preen_acl_allows(int fd) {
	acl_t list = acl_get_fd_np(fd, ACL_TYPE_EXTENDED);
	if (list == NULL) {
		if (errno == ENOENT) {
			return 0;
		}
		return -1;
	}
	acl_entry_t entry;
	int found = 0;
	for (int id = ACL_FIRST_ENTRY; found == 0 && acl_get_entry(list, id, &entry) == 0; id = ACL_NEXT_ENTRY) {
		acl_tag_t tag;
		if (acl_get_tag_type(entry, &tag) != 0) {
			found = -1;
		} else if (tag == ACL_EXTENDED_ALLOW) {
			found = 1;
		}
	}
	int saved = errno;
	acl_free(list);
	errno = saved;
	return found;
}

static int preen_audit_uid(unsigned int *out) {
	au_id_t id = AU_DEFAUDITID;
	if (getauid(&id) != 0) {
		return -1;
	}
	if (id == AU_DEFAUDITID) {
		return 1;
	}
	*out = (unsigned int)id;
	return 0;
}

static int preen_check_membership(unsigned int uid, unsigned int gid, int *is_member) {
	uuid_t user;
	uuid_t group;
	int r = mbr_uid_to_uuid((uid_t)uid, user);
	if (r != 0) {
		return r;
	}
	r = mbr_gid_to_uuid((gid_t)gid, group);
	if (r != 0) {
		return r;
	}
	return mbr_check_membership(user, group, is_member);
}
*/
import "C"

import (
	"errors"
	"fmt"
)

// errAudit means the process has no audit user id.
var errAudit = errors.New("root: the process has no audit user id")

// auditUserID is the audit user id of the process (getauid): the user id set
// at login, which neither sudo nor the environment can change. An id that was
// never set is an error.
func auditUserID() (uint32, error) {
	var id C.uint
	r, err := C.preen_audit_uid(&id)
	switch {
	case r < 0:
		if err == nil {
			return 0, errAudit
		}
		return 0, err
	case r > 0:
		return 0, errAudit
	}
	return uint32(id), nil
}

// checkMembership says whether the user is a member of the group, directly or
// through nested groups (mbr_check_membership, which asks the directory
// service). It reads, and changes nothing.
func checkMembership(uid, gid uint32) (bool, error) {
	var is C.int
	if r := C.preen_check_membership(C.uint(uid), C.uint(gid), &is); r != 0 {
		return false, fmt.Errorf("root: the membership of user %d in group %d cannot be read (error %d)", uid, gid, int(r))
	}
	return is != 0, nil
}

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

// aclAllows says whether the access list of the open entry holds an entry that
// allows something. A list of entries that only deny is not one.
func aclAllows(fd int) (bool, error) {
	r, err := C.preen_acl_allows(C.int(fd))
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
