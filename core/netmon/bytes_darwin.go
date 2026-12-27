package netmon

/*
#include <errno.h>
#include <sys/sysctl.h>

// The two lists are named here and nowhere else, so the Go side cannot ask
// for another one. which is 0 for TCP and 1 for UDP.
static const char *preen_pcb_name(int which) {
	return which == 0 ? "net.inet.tcp.pcblist_n" : "net.inet.udp.pcblist_n";
}

// preen_pcb_size returns the room the list needs, or -1.
static long preen_pcb_size(int which) {
	size_t len = 0;
	if (sysctlbyname(preen_pcb_name(which), NULL, &len, NULL, 0) != 0) {
		return -1;
	}
	return (long)len;
}

// preen_pcb_read fills buf (size bytes) with the list, read only, and returns
// how many bytes were written, -2 when the list grew past size, or -1.
static long preen_pcb_read(int which, void *buf, size_t size) {
	size_t len = size;
	errno = 0;
	if (sysctlbyname(preen_pcb_name(which), buf, &len, NULL, 0) != 0) {
		return errno == ENOMEM ? -2 : -1;
	}
	if (len > size) {
		return -2;
	}
	return (long)len;
}
*/
import "C"

import "unsafe"

// maxPCBBuffer bounds the memory of one read of a list.
const maxPCBBuffer = 64 << 20

// SocketBytes reads the byte counts of the system's TCP and UDP sockets, the
// source netstat -b uses. It only reads. Run as a person, the system lists
// only that person's own sockets; whether root sees every socket is not
// checked here. Any failure is ErrNoSizes.
func SocketBytes() (map[FlowKey]Bytes, error) {
	out := map[FlowKey]Bytes{}
	for which, proto := range [...]string{"tcp", "udp"} {
		b, err := readPCB(which)
		if err != nil {
			return nil, err
		}
		m, err := parsePCBList(b, proto)
		if err != nil {
			return nil, err
		}
		for k, v := range m {
			out[k] = v
		}
	}
	return out, nil
}

func readPCB(which int) ([]byte, error) {
	for try := 0; try < 3; try++ {
		n := int64(C.preen_pcb_size(C.int(which)))
		if n < 0 {
			return nil, noSizes("the list cannot be read")
		}
		// Room for sockets made between the two calls.
		n += n/4 + 4096
		if n > maxPCBBuffer {
			return nil, noSizes("the list is too large")
		}
		buf := make([]byte, n)
		got := int64(C.preen_pcb_read(C.int(which), unsafe.Pointer(&buf[0]), C.size_t(n)))
		if got == -2 {
			continue
		}
		if got < 0 || got > n {
			return nil, noSizes("the list cannot be read")
		}
		return buf[:got], nil
	}
	return nil, noSizes("the list keeps growing")
}
