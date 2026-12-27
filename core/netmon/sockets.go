package netmon

/*
#include <errno.h>
#include <libproc.h>
#include <string.h>
#include <sys/proc_info.h>
#include <sys/socket.h>
#include <netinet/in.h>

typedef struct {
	int proto;              // 6 tcp, 17 udp
	int state;              // TSI_S_* for tcp
	int v6;                 // 1 when the addresses are IPv6
	unsigned short lport;   // host order
	unsigned short fport;   // host order
	unsigned char laddr[16];
	unsigned char faddr[16];
} preen_sock;

// preen_pids stores up to count pids in pids and returns how many, or -1.
static int preen_pids(int *pids, int count) {
	int n = proc_listallpids(pids, count * (int)sizeof(int));
	if (n < 0) {
		return -1;
	}
	return n;
}

// preen_fd_bytes returns the room the descriptors of pid need, or -1 with
// errno in *err.
static int preen_fd_bytes(int pid, int *err) {
	errno = 0;
	int n = proc_pidinfo(pid, PROC_PIDLISTFDS, 0, NULL, 0);
	if (n < 0 || (n == 0 && errno != 0)) {
		*err = errno != 0 ? errno : ESRCH;
		return -1;
	}
	*err = 0;
	return n;
}

// preen_fds fills buf with the descriptors of pid and returns how many, or -1.
static int preen_fds(int pid, void *buf, int size, int *err) {
	errno = 0;
	int n = proc_pidinfo(pid, PROC_PIDLISTFDS, 0, buf, size);
	if (n < 0 || (n == 0 && errno != 0)) {
		*err = errno != 0 ? errno : ESRCH;
		return -1;
	}
	*err = 0;
	return n / (int)sizeof(struct proc_fdinfo);
}

static int preen_fd_number(void *buf, int i) { return ((struct proc_fdinfo *)buf)[i].proc_fd; }
static int preen_fd_is_socket(void *buf, int i) { return ((struct proc_fdinfo *)buf)[i].proc_fdtype == PROX_FDTYPE_SOCKET; }

// preen_sock_read reads descriptor fd of pid. It returns 1 and fills out for an
// IPv4 or IPv6 TCP or UDP socket, 0 for any other descriptor, and -1 when the
// descriptor could not be read.
static int preen_sock_read(int pid, int fd, preen_sock *out) {
	struct socket_fdinfo si;
	memset(&si, 0, sizeof si);
	int n = proc_pidfdinfo(pid, fd, PROC_PIDFDSOCKETINFO, &si, sizeof si);
	if (n < (int)sizeof si) {
		return -1;
	}
	int fam = si.psi.soi_family;
	if (fam != AF_INET && fam != AF_INET6) {
		return 0;
	}
	struct in_sockinfo *in;
	if (si.psi.soi_kind == SOCKINFO_TCP) {
		in = &si.psi.soi_proto.pri_tcp.tcpsi_ini;
		out->proto = 6;
		out->state = si.psi.soi_proto.pri_tcp.tcpsi_state;
	} else if (si.psi.soi_kind == SOCKINFO_IN && si.psi.soi_protocol == 17) {
		in = &si.psi.soi_proto.pri_in;
		out->proto = 17;
		out->state = 0;
	} else {
		return 0;
	}
	out->lport = (unsigned short)ntohs((unsigned short)in->insi_lport);
	out->fport = (unsigned short)ntohs((unsigned short)in->insi_fport);
	if (in->insi_vflag & INI_IPV6) {
		out->v6 = 1;
		memcpy(out->laddr, &in->insi_laddr.ina_6, 16);
		memcpy(out->faddr, &in->insi_faddr.ina_6, 16);
	} else if (in->insi_vflag & INI_IPV4) {
		out->v6 = 0;
		memcpy(out->laddr, &in->insi_laddr.ina_46.i46a_addr4, 4);
		memcpy(out->faddr, &in->insi_faddr.ina_46.i46a_addr4, 4);
	} else {
		return 0;
	}
	return 1;
}
*/
import "C"

import (
	"errors"
	"net/netip"
	"unsafe"
)

const (
	maxSockets = 20000
	maxPIDs    = 1 << 16
	fdInfoSize = int(C.sizeof_struct_proc_fdinfo)
)

// maxFDsPerProc is how many descriptors of one process are read. A variable so
// that a test can lower it; nothing else changes it.
var maxFDsPerProc = 4096

// Conn is one socket of one process that has a remote address, or is a TCP
// socket in LISTEN.
type Conn struct {
	PID                   int
	Proto                 string // "tcp" or "udp"
	Family                int    // 4 or 6
	LocalIP, RemoteIP     netip.Addr
	LocalPort, RemotePort uint16
	State                 string // "" for udp
}

// Result is a snapshot with what it could not cover.
type Result struct {
	Conns []Conn
	// Unread counts the processes whose descriptors could not be read.
	Unread int
	// PartialPIDs counts the processes that hold more descriptors than are
	// read, so some of their sockets may be missing. Each also sets Truncated.
	PartialPIDs int
	// Truncated is set when the snapshot stopped at its socket limit, or a
	// process has more descriptors than are read.
	Truncated bool
	// LeftOut counts the sockets past the socket limit. Those of descriptors
	// that are not read (PartialPIDs) cannot be counted.
	LeftOut int
}

var tcpStates = [...]string{
	0: "closed", 1: "listen", 2: "syn-sent", 3: "syn-received", 4: "established",
	5: "close-wait", 6: "fin-wait-1", 7: "closing", 8: "last-ack", 9: "fin-wait-2", 10: "time-wait",
}

func tcpState(s int) string {
	if s >= 0 && s < len(tcpStates) {
		return tcpStates[s]
	}
	return "unknown"
}

// Snapshot lists the connections of the given processes. A process that
// cannot be read is counted in Unread of SnapshotInfo and skipped here.
func Snapshot(pids []int) ([]Conn, error) {
	r, err := SnapshotInfo(pids)
	return r.Conns, err
}

// SnapshotAll lists the connections of every process the caller may read.
func SnapshotAll() ([]Conn, error) {
	r, err := SnapshotAllInfo()
	return r.Conns, err
}

// SnapshotAllInfo is SnapshotAll with the count of processes it could not read
// and the truncation flag.
func SnapshotAllInfo() (Result, error) {
	buf := make([]C.int, maxPIDs)
	n := int(C.preen_pids((*C.int)(unsafe.Pointer(&buf[0])), C.int(len(buf))))
	if n < 0 {
		return Result{}, errors.New("netmon: cannot list processes")
	}
	if n > len(buf) {
		n = len(buf)
	}
	pids := make([]int, 0, n)
	for _, p := range buf[:n] {
		if p > 0 {
			pids = append(pids, int(p))
		}
	}
	return SnapshotInfo(pids)
}

// SnapshotInfo is Snapshot with the count of processes it could not read and
// the truncation flag.
func SnapshotInfo(pids []int) (Result, error) {
	var r Result
	for _, pid := range pids {
		if pid <= 0 {
			continue
		}
		if !readProc(pid, &r) {
			r.Unread++
		}
	}
	return r, nil
}

// readProc adds the sockets of pid to r. It returns false when the process's
// descriptors could not be read (it ended, or the caller may not read it).
func readProc(pid int, r *Result) bool {
	var cerr C.int
	need := int(C.preen_fd_bytes(C.int(pid), &cerr))
	if need < 0 {
		return false
	}
	if need == 0 {
		return true
	}
	if max := maxFDsPerProc * fdInfoSize; need > max {
		need = max
		r.PartialPIDs++
		r.Truncated = true
	}
	buf := make([]byte, need)
	n := int(C.preen_fds(C.int(pid), unsafe.Pointer(&buf[0]), C.int(need), &cerr))
	if n < 0 {
		return false
	}
	if n > maxFDsPerProc {
		n = maxFDsPerProc
	}
	for i := 0; i < n; i++ {
		if C.preen_fd_is_socket(unsafe.Pointer(&buf[0]), C.int(i)) == 0 {
			continue
		}
		var s C.preen_sock
		if C.preen_sock_read(C.int(pid), C.preen_fd_number(unsafe.Pointer(&buf[0]), C.int(i)), &s) != 1 {
			continue
		}
		c, ok := connOf(pid, &s)
		if !ok {
			continue
		}
		if len(r.Conns) >= maxSockets {
			r.Truncated = true
			r.LeftOut++
			continue
		}
		r.Conns = append(r.Conns, c)
	}
	return true
}

func v4Mapped(b [16]byte) bool {
	for i := 0; i < 10; i++ {
		if b[i] != 0 {
			return false
		}
	}
	return b[10] == 0xff && b[11] == 0xff
}

func unspecified(b [16]byte) bool { return b == [16]byte{} }

// addrsOf gives the family and the two addresses of a socket. An IPv6 socket
// is family 6, except when it speaks IPv4: both ends are IPv4-mapped, or one
// is mapped and the other is the unspecified address (which then becomes
// 0.0.0.0, so that family and address agree).
func addrsOf(l, f [16]byte, v6 bool) (int, netip.Addr, netip.Addr) {
	if !v6 {
		return 4, netip.AddrFrom4([4]byte(l[:4])), netip.AddrFrom4([4]byte(f[:4]))
	}
	lm, fm := v4Mapped(l), v4Mapped(f)
	if (lm || fm) && (lm || unspecified(l)) && (fm || unspecified(f)) {
		conv := func(b [16]byte) netip.Addr {
			if unspecified(b) {
				return netip.IPv4Unspecified()
			}
			return netip.AddrFrom16(b).Unmap()
		}
		return 4, conv(l), conv(f)
	}
	return 6, netip.AddrFrom16(l), netip.AddrFrom16(f)
}

// connOf turns a raw socket into a Conn, keeping it only when it has a remote
// address or is a TCP socket in LISTEN.
func connOf(pid int, s *C.preen_sock) (Conn, bool) {
	fam, lip, rip := addrsOf(*(*[16]byte)(unsafe.Pointer(&s.laddr[0])), *(*[16]byte)(unsafe.Pointer(&s.faddr[0])), s.v6 != 0)
	c := Conn{
		PID:        pid,
		Family:     fam,
		LocalIP:    lip,
		RemoteIP:   rip,
		LocalPort:  uint16(s.lport),
		RemotePort: uint16(s.fport),
	}
	listen := false
	if s.proto == 6 {
		c.Proto = "tcp"
		c.State = tcpState(int(s.state))
		listen = s.state == 1
	} else {
		c.Proto = "udp"
	}
	if c.RemoteIP.IsUnspecified() && !listen {
		return Conn{}, false
	}
	return c, true
}
