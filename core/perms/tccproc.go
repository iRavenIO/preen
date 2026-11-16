package perms

/*
#include <stdlib.h>
#include <string.h>
#include <libproc.h>
#include <sys/proc_info.h>

// preen_pids lists the ids of the processes of one user. It returns how many
// ids it wrote to out, or -1.
static int preen_pids(unsigned int uid, int *out, int cap) {
	int bytes = proc_listpids(PROC_UID_ONLY, uid, out, cap * (int)sizeof(int));
	if (bytes <= 0) {
		return -1;
	}
	return bytes / (int)sizeof(int);
}

// preen_proc reads the user, the parent and the executable path of one
// process. It returns 0, or 1 when the process cannot be looked at, or 2 when
// its path cannot be read.
static int preen_proc(int pid, unsigned int *uid, int *ppid, char *path, int pathcap) {
	struct proc_bsdinfo bsd;
	if (proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &bsd, (int)sizeof(bsd)) != (int)sizeof(bsd)) {
		return 1;
	}
	*uid = (unsigned int)bsd.pbi_uid;
	*ppid = (int)bsd.pbi_ppid;
	memset(path, 0, (size_t)pathcap);
	if (proc_pidpath(pid, path, (unsigned int)pathcap) <= 0) {
		return 2;
	}
	return 0;
}

// preen_fds writes the paths of the files that a process holds open, each one
// ended by a zero byte, into buf. Only files (not sockets or pipes) count. It
// returns how many paths it wrote, -1 when the process cannot be looked at,
// or -2 when buf is too small.
static int preen_fds(int pid, char *buf, int cap) {
	int bytes = proc_pidinfo(pid, PROC_PIDLISTFDS, 0, NULL, 0);
	if (bytes <= 0) {
		return -1;
	}
	int room = bytes * 2 + 64 * (int)sizeof(struct proc_fdinfo);
	struct proc_fdinfo *fds = malloc((size_t)room);
	if (fds == NULL) {
		return -1;
	}
	bytes = proc_pidinfo(pid, PROC_PIDLISTFDS, 0, fds, room);
	if (bytes <= 0) {
		free(fds);
		return -1;
	}
	int count = bytes / (int)sizeof(struct proc_fdinfo);
	int used = 0;
	int n = 0;
	for (int i = 0; i < count; i++) {
		if (fds[i].proc_fdtype != PROX_FDTYPE_VNODE) {
			continue;
		}
		struct vnode_fdinfowithpath vp;
		if (proc_pidfdinfo(pid, fds[i].proc_fd, PROC_PIDFDVNODEPATHINFO, &vp, (int)sizeof(vp)) != (int)sizeof(vp)) {
			continue;
		}
		size_t len = strnlen(vp.pvip.vip_path, MAXPATHLEN);
		if (len == 0 || len >= MAXPATHLEN) {
			continue;
		}
		if (used + (int)len + 1 > cap) {
			free(fds);
			return -2;
		}
		memcpy(buf + used, vp.pvip.vip_path, len);
		buf[used + (int)len] = 0;
		used += (int)len + 1;
		n++;
	}
	free(fds);
	return n;
}
*/
import "C"

import (
	"bytes"
	"errors"
	"os"
	"unsafe"
)

// procInfo is what the locator needs of one process.
type procInfo struct {
	PID  int
	UID  uint32
	PPID int
	Path string
}

const (
	maxProcs     = 16384
	maxPathBytes = 4096
	maxFDBytes   = 1 << 20
)

// realProcesses lists the processes of the engine's own user, with the
// executable path and the parent of each. Nothing else of a process is read.
func realProcesses() ([]procInfo, error) {
	ids := make([]C.int, maxProcs)
	n := int(C.preen_pids(C.uint(os.Getuid()), &ids[0], C.int(maxProcs)))
	if n < 0 || n >= maxProcs {
		return nil, errors.New("perms: the process list cannot be read")
	}
	path := make([]byte, maxPathBytes)
	var out []procInfo
	for _, id := range ids[:n] {
		if id <= 0 {
			continue
		}
		var uid C.uint
		var ppid C.int
		if C.preen_proc(id, &uid, &ppid, (*C.char)(unsafe.Pointer(&path[0])), C.int(len(path))) != 0 {
			continue
		}
		e := bytes.IndexByte(path, 0)
		if e < 0 {
			continue
		}
		out = append(out, procInfo{PID: int(id), UID: uint32(uid), PPID: int(ppid), Path: string(path[:e])})
	}
	return out, nil
}

// realOpenFiles lists the paths of the files one process holds open.
func realOpenFiles(pid int) ([]string, error) {
	buf := make([]byte, maxFDBytes)
	n := int(C.preen_fds(C.int(pid), (*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf))))
	if n < 0 {
		return nil, errors.New("perms: the open files cannot be read")
	}
	var out []string
	rest := buf
	for i := 0; i < n; i++ {
		e := bytes.IndexByte(rest, 0)
		if e < 0 {
			break
		}
		out = append(out, string(rest[:e]))
		rest = rest[e+1:]
	}
	return out, nil
}
