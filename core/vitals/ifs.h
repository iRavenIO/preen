// The parser of the interface list, shared by real.go and the test build's sample buffer.
#include <net/if.h>
#include <net/if_dl.h>
#include <net/route.h>
#include <stdint.h>
#include <string.h>
#include <sys/socket.h>

typedef struct {
	char name[IFNAMSIZ];
	uint64_t in;
	uint64_t out;
} preen_if;

// preen_parse_ifs walks a NET_RT_IFLIST2 buffer and fills at most max entries.
// It returns the count. A message length of 0, or one that passes the end of
// the buffer, stops the walk. Messages of other types are skipped.
static int preen_parse_ifs(const char *buf, size_t len, preen_if *out, int max) {
	int n = 0;
	size_t off = 0;
	while (n < max && len - off >= sizeof(struct if_msghdr)) {
		struct if_msghdr hdr;
		memcpy(&hdr, buf + off, sizeof(hdr));
		size_t ml = hdr.ifm_msglen;
		if (ml == 0 || ml > len - off) {
			break;
		}
		if (hdr.ifm_type == RTM_IFINFO2 && ml >= sizeof(struct if_msghdr2)) {
			struct if_msghdr2 m;
			memcpy(&m, buf + off, sizeof(m));
			if (!(m.ifm_flags & IFF_LOOPBACK) && (m.ifm_flags & IFF_UP)) {
				char name[IFNAMSIZ];
				if (if_indextoname(m.ifm_index, name) != NULL) {
					strlcpy(out[n].name, name, IFNAMSIZ);
					out[n].in = m.ifm_data.ifi_ibytes;
					out[n].out = m.ifm_data.ifi_obytes;
					n++;
				}
			}
		}
		off += ml;
	}
	return n;
}
