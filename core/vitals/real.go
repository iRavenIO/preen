package vitals

/*
#cgo LDFLAGS: -framework CoreFoundation -framework IOKit
#include <CoreFoundation/CoreFoundation.h>
#include <IOKit/ps/IOPowerSources.h>
#include <IOKit/ps/IOPSKeys.h>
#include <errno.h>
#include <sys/sysctl.h>
#include <sys/socket.h>
#include <net/route.h>
#include <net/if.h>
#include <net/if_dl.h>
#include <mach/mach.h>
#include <mach/mach_host.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "ifs.h"

static int preen_cpu(uint64_t *busy, uint64_t *total) {
	host_cpu_load_info_data_t info;
	mach_msg_type_number_t n = HOST_CPU_LOAD_INFO_COUNT;
	if (host_statistics(mach_host_self(), HOST_CPU_LOAD_INFO, (host_info_t)&info, &n) != KERN_SUCCESS) {
		return -1;
	}
	uint64_t b = 0, t = 0;
	for (int i = 0; i < CPU_STATE_MAX; i++) {
		t += info.cpu_ticks[i];
		if (i != CPU_STATE_IDLE) {
			b += info.cpu_ticks[i];
		}
	}
	*busy = b;
	*total = t;
	return 0;
}

typedef struct {
	int present;
	int percent;
	int charging;
	int on_battery;
	int minutes;
} preen_batt;

static int preen_num(CFDictionaryRef d, CFStringRef k, int *out) {
	CFNumberRef n = CFDictionaryGetValue(d, k);
	if (n == NULL || CFGetTypeID(n) != CFNumberGetTypeID()) {
		return 0;
	}
	return CFNumberGetValue(n, kCFNumberIntType, out);
}

// preen_battery returns -1 when the power sources cannot be read. A Mac without
// a battery is no error: present stays 0.
static int preen_battery(preen_batt *b) {
	memset(b, 0, sizeof(*b));
	b->minutes = -1;
	CFTypeRef info = IOPSCopyPowerSourcesInfo();
	if (info == NULL) {
		return -1;
	}
	CFArrayRef list = IOPSCopyPowerSourcesList(info);
	if (list == NULL) {
		CFRelease(info);
		return -1;
	}
	for (CFIndex i = 0; i < CFArrayGetCount(list); i++) {
		CFDictionaryRef d = IOPSGetPowerSourceDescription(info, CFArrayGetValueAtIndex(list, i));
		if (d == NULL) {
			continue;
		}
		CFStringRef type = CFDictionaryGetValue(d, CFSTR(kIOPSTypeKey));
		if (type == NULL || !CFEqual(type, CFSTR(kIOPSInternalBatteryType))) {
			continue;
		}
		int cur = 0, max = 0;
		b->present = 1;
		if (preen_num(d, CFSTR(kIOPSCurrentCapacityKey), &cur) && preen_num(d, CFSTR(kIOPSMaxCapacityKey), &max) && max > 0) {
			b->percent = cur * 100 / max;
		}
		CFBooleanRef ch = CFDictionaryGetValue(d, CFSTR(kIOPSIsChargingKey));
		b->charging = ch != NULL && CFBooleanGetValue(ch);
		CFStringRef st = CFDictionaryGetValue(d, CFSTR(kIOPSPowerSourceStateKey));
		b->on_battery = st != NULL && CFEqual(st, CFSTR(kIOPSBatteryPowerValue));
		int mins = 0;
		CFStringRef left = b->on_battery ? CFSTR(kIOPSTimeToEmptyKey) : CFSTR(kIOPSTimeToFullChargeKey);
		if ((b->on_battery || b->charging) && preen_num(d, left, &mins) && mins >= 0) {
			b->minutes = mins;
		}
		break;
	}
	CFRelease(list);
	CFRelease(info);
	return 0;
}

// preen_ifs fills at most max entries and returns the count, or -1.
// It reads the 64-bit counters from the routing table.
static int preen_ifs(preen_if *out, int max) {
	int mib[6] = {CTL_NET, PF_ROUTE, 0, 0, NET_RT_IFLIST2, 0};
	for (int attempt = 0; attempt < 2; attempt++) {
		size_t len = 0;
		if (sysctl(mib, 6, NULL, &len, NULL, 0) != 0) {
			return -1;
		}
		len += len / 8 + 4096;
		char *buf = malloc(len);
		if (buf == NULL) {
			return -1;
		}
		if (sysctl(mib, 6, buf, &len, NULL, 0) != 0) {
			int again = errno == ENOMEM;
			free(buf);
			if (again && attempt == 0) {
				continue;
			}
			return -1;
		}
		int n = preen_parse_ifs(buf, len, out, max);
		free(buf);
		return n;
	}
	return -1;
}
*/
import "C"

import (
	"context"
	"errors"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/disk"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/memory"
)

const maxIfs = 64

func realSys() Sys {
	return Sys{
		Memory: memory.ReadStats,
		Disk: func(path string) (int64, int64, error) {
			var st unix.Statfs_t
			if err := unix.Statfs(path, &st); err != nil {
				return 0, 0, err
			}
			return int64(st.Blocks) * int64(st.Bsize), int64(st.Bavail) * int64(st.Bsize), nil
		},
		Purgeable: func(path string) (int64, error) {
			_, purg, err := disk.Free(path)
			return purg, err
		},
		CPU: func() (CPUTicks, error) {
			var b, t C.uint64_t
			if C.preen_cpu(&b, &t) != 0 {
				return CPUTicks{}, errors.New("vitals: host_statistics failed")
			}
			return CPUTicks{Busy: uint64(b), Total: uint64(t)}, nil
		},
		Boot: func() (time.Time, error) {
			tv, err := unix.SysctlTimeval("kern.boottime")
			if err != nil {
				return time.Time{}, err
			}
			return time.Unix(int64(tv.Sec), int64(tv.Usec)*1000), nil
		},
		Battery: func() (BatteryReading, error) {
			var b C.preen_batt
			if C.preen_battery(&b) != 0 {
				return BatteryReading{}, errors.New("vitals: reading the power sources failed")
			}
			out := BatteryReading{Present: b.present != 0}
			if !out.Present {
				return out, nil
			}
			out.Percent = int(b.percent)
			out.Charging = b.charging != 0
			out.OnBattery = b.on_battery != 0
			if b.minutes >= 0 {
				m := int(b.minutes)
				out.MinutesLeft = &m
			}
			return out, nil
		},
		Net: func() ([]IfCounter, error) {
			buf := make([]C.preen_if, maxIfs)
			n := int(C.preen_ifs((*C.preen_if)(unsafe.Pointer(&buf[0])), maxIfs))
			if n < 0 {
				return nil, errors.New("vitals: reading the interface counters failed")
			}
			out := make([]IfCounter, 0, n)
			for _, e := range buf[:n] {
				out = append(out, IfCounter{Name: C.GoString(&e.name[0]), In: uint64(e.in), Out: uint64(e.out)})
			}
			return out, nil
		},
		Trash: measureTrash,
		Now:   time.Now,
	}
}

// measureTrash sizes the Trash with the bounded measure that follows no link.
// An error from opening it is returned as it is, so that the caller can tell
// a missing permission from the rest.
func measureTrash(ctx context.Context, path string) (fsx.Usage, error) {
	probe, err := fsx.OpenRoot(path)
	if err != nil {
		return fsx.Usage{}, err
	}
	probe.Close()
	parent, err := fsx.OpenRoot(parentOf(path))
	if err != nil {
		return fsx.Usage{}, err
	}
	defer parent.Close()
	return parent.Measure(ctx, baseOf(path), nil)
}
