package vitals

/*
#cgo LDFLAGS: -framework CoreFoundation -framework IOKit
#include <CoreFoundation/CoreFoundation.h>
#include <IOKit/ps/IOPowerSources.h>
#include <IOKit/ps/IOPSKeys.h>
#include <ifaddrs.h>
#include <net/if.h>
#include <net/if_dl.h>
#include <mach/mach.h>
#include <mach/mach_host.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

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
	char condition[64];
} preen_batt;

static int preen_num(CFDictionaryRef d, CFStringRef k, int *out) {
	CFNumberRef n = CFDictionaryGetValue(d, k);
	if (n == NULL || CFGetTypeID(n) != CFNumberGetTypeID()) {
		return 0;
	}
	return CFNumberGetValue(n, kCFNumberIntType, out);
}

static int preen_battery(preen_batt *b) {
	memset(b, 0, sizeof(*b));
	b->minutes = -1;
	CFTypeRef info = IOPSCopyPowerSourcesInfo();
	if (info == NULL) {
		return 0;
	}
	CFArrayRef list = IOPSCopyPowerSourcesList(info);
	if (list != NULL) {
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
			if (b->on_battery && preen_num(d, CFSTR(kIOPSTimeToEmptyKey), &mins) && mins >= 0) {
				b->minutes = mins;
			}
			CFStringRef cond = CFDictionaryGetValue(d, CFSTR("BatteryHealth"));
			if (cond != NULL) {
				CFStringGetCString(cond, b->condition, sizeof(b->condition), kCFStringEncodingUTF8);
			}
			break;
		}
		CFRelease(list);
	}
	CFRelease(info);
	return 0;
}

typedef struct {
	char name[IFNAMSIZ];
	uint64_t in;
	uint64_t out;
} preen_if;

// preen_ifs fills at most max entries and returns the count, or -1.
static int preen_ifs(preen_if *out, int max) {
	struct ifaddrs *all = NULL;
	if (getifaddrs(&all) != 0) {
		return -1;
	}
	int n = 0;
	for (struct ifaddrs *a = all; a != NULL && n < max; a = a->ifa_next) {
		if (a->ifa_addr == NULL || a->ifa_addr->sa_family != AF_LINK || a->ifa_data == NULL) {
			continue;
		}
		if ((a->ifa_flags & IFF_LOOPBACK) || !(a->ifa_flags & IFF_UP)) {
			continue;
		}
		struct if_data *d = (struct if_data *)a->ifa_data;
		strlcpy(out[n].name, a->ifa_name, IFNAMSIZ);
		out[n].in = d->ifi_ibytes;
		out[n].out = d->ifi_obytes;
		n++;
	}
	freeifaddrs(all);
	return n;
}
*/
import "C"

import (
	"context"
	"errors"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/disk"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/memory"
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
			C.preen_battery(&b)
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
			out.Condition = C.GoString(&b.condition[0])
			return out, nil
		},
		Net: func() ([]IfCounter, error) {
			buf := make([]C.preen_if, maxIfs)
			n := int(C.preen_ifs((*C.preen_if)(unsafe.Pointer(&buf[0])), maxIfs))
			if n < 0 {
				return nil, errors.New("vitals: getifaddrs failed")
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
