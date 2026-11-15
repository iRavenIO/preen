package perms

/*
#cgo LDFLAGS: -framework CoreFoundation
#include <stdlib.h>
#include <string.h>
#include <CoreFoundation/CoreFoundation.h>

// preen_copy_string copies the UTF-8 form of a string into a malloc'd buffer.
// It returns 0 and sets *out, or 1 when v is not a string, or 2 when the
// string cannot be converted, is empty, holds a NUL character or is longer than 1,024 bytes.
static int preen_copy_string(CFTypeRef v, char **out) {
	*out = NULL;
	if (v == NULL || CFGetTypeID(v) != CFStringGetTypeID()) {
		return 1;
	}
	CFStringRef s = (CFStringRef)v;
	CFIndex len = CFStringGetLength(s);
	if (len == 0) {
		return 2;
	}
	CFIndex size = CFStringGetMaximumSizeForEncoding(len, kCFStringEncodingUTF8) + 1;
	char *buf = malloc((size_t)size);
	if (buf == NULL) {
		return 2;
	}
	CFIndex used = 0;
	CFIndex got = CFStringGetBytes(s, CFRangeMake(0, len), kCFStringEncodingUTF8, 0, false,
		(UInt8 *)buf, size - 1, &used);
	if (got != len || used > 1024 || memchr(buf, 0, (size_t)used) != NULL) {
		free(buf);
		return 2;
	}
	buf[used] = 0;
	*out = buf;
	return 0;
}

static void preen_free_ids(char **ids, long count) {
	if (ids == NULL) {
		return;
	}
	for (long i = 0; i < count; i++) {
		free(ids[i]);
	}
	free(ids);
}

// preen_entries reads the entries of a property list in memory. Mode 0 is the
// list of Location Services: a dictionary whose values are dictionaries, each
// with a string BundleId and a boolean Authorized. Mode 1 is the notification
// settings: a dictionary with the array "apps" of dictionaries, each with a
// string "bundle-id". Only those keys are looked at. In mode 0 a value that is
// not a dictionary is counted as skipped, as long as some value is a dictionary.
//
// It returns
//   0 ok: *ids holds *count ids and *auth the matching Authorized values
//     (1 true, 0 false, -1 missing or not a boolean); *skipped counts the entries
//     that have no usable id
//   1 the bytes are not a property list, or not a dictionary
//   2 the shape is not the expected one
//   3 more than max entries
//   4 out of memory
static int preen_entries(const UInt8 *bytes, long n, int mode, long max,
		char ***ids, signed char **auth, long *count, long *skipped) {
	*ids = NULL;
	*auth = NULL;
	*count = 0;
	*skipped = 0;
	CFDataRef data = CFDataCreate(kCFAllocatorDefault, bytes, (CFIndex)n);
	if (data == NULL) {
		return 4;
	}
	CFErrorRef err = NULL;
	CFPropertyListRef plist = CFPropertyListCreateWithData(kCFAllocatorDefault, data,
		kCFPropertyListImmutable, NULL, &err);
	CFRelease(data);
	if (err != NULL) {
		CFRelease(err);
	}
	if (plist == NULL) {
		return 1;
	}
	if (CFGetTypeID(plist) != CFDictionaryGetTypeID()) {
		CFRelease(plist);
		return 1;
	}
	CFIndex total = 0;
	const void **vals = NULL;
	CFArrayRef list = NULL;
	int rc = 0;
	if (mode == 0) {
		total = CFDictionaryGetCount((CFDictionaryRef)plist);
		if (total > max) {
			CFRelease(plist);
			return 3;
		}
		if (total > 0) {
			vals = malloc(sizeof(void *) * (size_t)total);
			if (vals == NULL) {
				CFRelease(plist);
				return 4;
			}
			CFDictionaryGetKeysAndValues((CFDictionaryRef)plist, NULL, vals);
		}
	} else {
		CFTypeRef a = CFDictionaryGetValue((CFDictionaryRef)plist, CFSTR("apps"));
		if (a == NULL || CFGetTypeID(a) != CFArrayGetTypeID()) {
			CFRelease(plist);
			return 2;
		}
		list = (CFArrayRef)a;
		total = CFArrayGetCount(list);
		if (total > max) {
			CFRelease(plist);
			return 3;
		}
	}
	char **out = calloc((size_t)(total > 0 ? total : 1), sizeof(char *));
	signed char *au = calloc((size_t)(total > 0 ? total : 1), 1);
	if (out == NULL || au == NULL) {
		free(out);
		free(au);
		free(vals);
		CFRelease(plist);
		return 4;
	}
	long m = 0, skip = 0, dicts = 0;
	CFStringRef idKey = mode == 0 ? CFSTR("BundleId") : CFSTR("bundle-id");
	for (CFIndex i = 0; i < total; i++) {
		CFTypeRef e = mode == 0 ? (CFTypeRef)vals[i] : CFArrayGetValueAtIndex(list, i);
		if (e != NULL && CFGetTypeID(e) != CFDictionaryGetTypeID() && mode == 0) {
			// Location Services keeps a number or two among its entries (the
			// real list has one float); such a value is no entry, and is counted.
			skip++;
			continue;
		}
		if (e == NULL || CFGetTypeID(e) != CFDictionaryGetTypeID()) {
			rc = 2;
			break;
		}
		dicts++;
		char *id = NULL;
		if (preen_copy_string(CFDictionaryGetValue((CFDictionaryRef)e, idKey), &id) != 0) {
			skip++;
			continue;
		}
		signed char a = -1;
		if (mode == 0) {
			CFTypeRef v = CFDictionaryGetValue((CFDictionaryRef)e, CFSTR("Authorized"));
			if (v != NULL && CFGetTypeID(v) == CFBooleanGetTypeID()) {
				a = CFBooleanGetValue((CFBooleanRef)v) ? 1 : 0;
			}
		}
		out[m] = id;
		au[m] = a;
		m++;
	}
	free(vals);
	CFRelease(plist);
	if (rc == 0 && total > 0 && dicts == 0) {
		rc = 2; // nothing in the list is an entry: not the shape of the list
	}
	if (rc != 0) {
		preen_free_ids(out, m);
		free(au);
		return rc;
	}
	*ids = out;
	*auth = au;
	*count = m;
	*skipped = skip;
	return 0;
}
*/
import "C"

import (
	"sort"
	"unsafe"
)

// Limits of the plists.
const (
	maxPlistBytes   = 8 << 20
	maxPlistEntries = 20000
)

// Kinds of list.
const (
	listLocation      = 0
	listNotifications = 1
)

// listEntry is one entry of a list: the id and, for Location Services, the
// value of Authorized (1, 0, or -1 when it is missing or not a boolean).
type listEntry struct {
	ID   string
	Auth int8
}

// Parse failures.
const (
	parseNotPlist = iota + 1
	parseShape
	parseTooMany
	parseMemory
)

// parseEntries reads the bytes of a list in memory and returns its entries
// sorted by id, and how many entries had no usable id. fail is zero when it
// worked, else one of the parse constants.
func parseEntries(data []byte, kind int) (entries []listEntry, skipped int, fail int) {
	if len(data) == 0 {
		return nil, 0, parseNotPlist
	}
	var ids **C.char
	var auth *C.schar
	var count, skip C.long
	rc := C.preen_entries((*C.UInt8)(unsafe.Pointer(&data[0])), C.long(len(data)), C.int(kind), C.long(maxPlistEntries),
		&ids, &auth, &count, &skip)
	if rc != 0 {
		return nil, 0, int(rc)
	}
	defer C.preen_free_ids(ids, count)
	defer C.free(unsafe.Pointer(auth))
	if ids != nil {
		is := unsafe.Slice(ids, int(count))
		as := unsafe.Slice((*int8)(unsafe.Pointer(auth)), int(count))
		for i := range is {
			entries = append(entries, listEntry{ID: C.GoString(is[i]), Auth: as[i]})
		}
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	return entries, int(skip), 0
}
