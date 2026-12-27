//go:build preentest

package vitals

/*
#include <stdlib.h>
#include <string.h>
#include "ifs.h"

// preen_sample_ifs parses a hand-built buffer for the test: one interface
// message with counters above 4 GB, one message of another type, one message
// with a bad length, and a good message after it that must not be read.
static int preen_sample_ifs(preen_if *out, int max) {
	size_t each = sizeof(struct if_msghdr2);
	size_t total = each * 4;
	char *buf = calloc(1, total);
	if (buf == NULL) {
		return -1;
	}
	unsigned int idx = if_nametoindex("lo0");
	for (int i = 0; i < 4; i++) {
		struct if_msghdr2 m;
		memset(&m, 0, sizeof(m));
		m.ifm_msglen = (unsigned short)each;
		m.ifm_version = RTM_VERSION;
		m.ifm_type = RTM_IFINFO2;
		m.ifm_index = (unsigned short)idx;
		m.ifm_flags = IFF_UP;
		m.ifm_data.ifi_ibytes = 5ULL * 1024 * 1024 * 1024 + (uint64_t)i;
		m.ifm_data.ifi_obytes = 6ULL * 1024 * 1024 * 1024 + (uint64_t)i;
		if (i == 1) {
			m.ifm_type = RTM_IFINFO;
		}
		if (i == 2) {
			m.ifm_msglen = (unsigned short)(each * 8);
		}
		memcpy(buf + each * i, &m, sizeof(m));
	}
	int n = preen_parse_ifs(buf, total, out, max);
	free(buf);
	return n;
}
*/
import "C"

import "unsafe"

// sampleIfCounters runs the buffer parser on a hand-built buffer. Only the
// test uses it, because cgo cannot be used in a test file.
func sampleIfCounters() []IfCounter {
	buf := make([]C.preen_if, maxIfs)
	n := int(C.preen_sample_ifs((*C.preen_if)(unsafe.Pointer(&buf[0])), maxIfs))
	out := []IfCounter{}
	for i := 0; i < n; i++ {
		out = append(out, IfCounter{Name: C.GoString(&buf[i].name[0]), In: uint64(buf[i].in), Out: uint64(buf[i].out)})
	}
	return out
}
