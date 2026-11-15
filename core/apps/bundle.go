package apps

/*
#cgo LDFLAGS: -framework CoreFoundation
#include <stdlib.h>
#include <string.h>
#include <CoreFoundation/CoreFoundation.h>

// preen_copy_string copies the UTF-8 form of a string into a malloc'd buffer.
// It returns 0 and sets *out, or 1 when v is not a string, or 2 when the
// string cannot be converted or holds a NUL character.
static int preen_copy_string(CFTypeRef v, char **out) {
	*out = NULL;
	if (v == NULL || CFGetTypeID(v) != CFStringGetTypeID()) {
		return 1;
	}
	CFStringRef s = (CFStringRef)v;
	CFIndex len = CFStringGetLength(s);
	CFIndex size = CFStringGetMaximumSizeForEncoding(len, kCFStringEncodingUTF8) + 1;
	char *buf = malloc((size_t)size);
	if (buf == NULL) {
		return 2;
	}
	CFIndex used = 0;
	CFIndex got = CFStringGetBytes(s, CFRangeMake(0, len), kCFStringEncodingUTF8, 0, false,
		(UInt8 *)buf, size - 1, &used);
	if (got != len || memchr(buf, 0, (size_t)used) != NULL) {
		free(buf);
		return 2;
	}
	buf[used] = 0;
	*out = buf;
	return 0;
}

// preen_parse_info parses the bytes of an Info.plist in memory. It returns
//   0 the bytes are a dictionary; *id is the identifier or NULL if the key is
//     missing; *name and *display are the names or NULL
//   1 the bytes are not a property list, or not a dictionary
//   2 CFBundleIdentifier is present and is not a string
//   3 CFBundleIdentifier is a string that holds a NUL or cannot be converted
// No path is involved.
static int preen_parse_info(const UInt8 *bytes, long n, char **id, char **name, char **display) {
	*id = NULL;
	*name = NULL;
	*display = NULL;
	CFDataRef data = CFDataCreate(kCFAllocatorDefault, bytes, (CFIndex)n);
	if (data == NULL) {
		return 1;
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
	CFDictionaryRef dict = (CFDictionaryRef)plist;
	int rc = 0;
	CFTypeRef v = CFDictionaryGetValue(dict, CFSTR("CFBundleIdentifier"));
	if (v != NULL) {
		int r = preen_copy_string(v, id);
		if (r == 1) {
			rc = 2;
		} else if (r == 2) {
			rc = 3;
		}
	}
	if (rc == 0) {
		// A name that cannot be used is left out; it never decides anything.
		preen_copy_string(CFDictionaryGetValue(dict, CFSTR("CFBundleName")), name);
		preen_copy_string(CFDictionaryGetValue(dict, CFSTR("CFBundleDisplayName")), display);
	}
	CFRelease(plist);
	return rc;
}

// preen_parse_string_key parses the bytes of a property list in memory and
// copies the string value of one top-level key. It returns
//   0 the key is a string; *out holds it
//   1 the bytes are not a property list, or not a dictionary
//   2 the key is missing
//   3 the key is present and is not a string
//   4 the string holds a NUL or cannot be converted
// No path is involved.
static int preen_parse_string_key(const UInt8 *bytes, long n, const char *key, char **out) {
	*out = NULL;
	CFDataRef data = CFDataCreate(kCFAllocatorDefault, bytes, (CFIndex)n);
	if (data == NULL) {
		return 1;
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
	CFStringRef k = CFStringCreateWithCString(kCFAllocatorDefault, key, kCFStringEncodingUTF8);
	if (k == NULL) {
		CFRelease(plist);
		return 4;
	}
	int rc = 0;
	CFTypeRef v = CFDictionaryGetValue((CFDictionaryRef)plist, k);
	if (v == NULL) {
		rc = 2;
	} else {
		int r = preen_copy_string(v, out);
		if (r == 1) {
			rc = 3;
		} else if (r == 2) {
			rc = 4;
		}
	}
	CFRelease(k);
	CFRelease(plist);
	return rc;
}

// preen_parse_programs parses the bytes of a launchd property list in memory
// and copies the program it names: Program, the first entry of
// ProgramArguments and BundleProgram, each NULL when missing or not usable
// (not a string, a NUL, an empty array). It returns 0 for a dictionary and 1
// for bytes that are not a property list or not a dictionary.
static int preen_parse_programs(const UInt8 *bytes, long n, char **program, char **arg0, char **bundle) {
	*program = NULL;
	*arg0 = NULL;
	*bundle = NULL;
	CFDataRef data = CFDataCreate(kCFAllocatorDefault, bytes, (CFIndex)n);
	if (data == NULL) {
		return 1;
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
	CFDictionaryRef dict = (CFDictionaryRef)plist;
	preen_copy_string(CFDictionaryGetValue(dict, CFSTR("Program")), program);
	preen_copy_string(CFDictionaryGetValue(dict, CFSTR("BundleProgram")), bundle);
	CFTypeRef args = CFDictionaryGetValue(dict, CFSTR("ProgramArguments"));
	if (args != NULL && CFGetTypeID(args) == CFArrayGetTypeID() && CFArrayGetCount((CFArrayRef)args) > 0) {
		preen_copy_string(CFArrayGetValueAtIndex((CFArrayRef)args, 0), arg0);
	}
	CFRelease(plist);
	return 0;
}

// preen_parse_dict_keys parses the bytes of a property list in memory and
// copies the keys of the dictionary held by one top-level key into a malloc'd
// array of malloc'd strings (a key that holds a NUL or cannot be converted is
// left out). It returns
//   0 the key is a dictionary, or is missing; *keys holds *count strings
//   1 the bytes are not a property list, or not a dictionary
//   2 the key is present and is not a dictionary, or memory ran out
static int preen_parse_dict_keys(const UInt8 *bytes, long n, const char *key, char ***keys, long *count) {
	*keys = NULL;
	*count = 0;
	CFDataRef data = CFDataCreate(kCFAllocatorDefault, bytes, (CFIndex)n);
	if (data == NULL) {
		return 1;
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
	CFStringRef k = CFStringCreateWithCString(kCFAllocatorDefault, key, kCFStringEncodingUTF8);
	if (k == NULL) {
		CFRelease(plist);
		return 2;
	}
	CFTypeRef v = CFDictionaryGetValue((CFDictionaryRef)plist, k);
	CFRelease(k);
	if (v == NULL) {
		CFRelease(plist);
		return 0;
	}
	if (CFGetTypeID(v) != CFDictionaryGetTypeID()) {
		CFRelease(plist);
		return 2;
	}
	CFIndex m = CFDictionaryGetCount((CFDictionaryRef)v);
	if (m == 0) {
		CFRelease(plist);
		return 0;
	}
	const void **ks = calloc((size_t)m, sizeof(void *));
	char **out = calloc((size_t)m, sizeof(char *));
	if (ks == NULL || out == NULL) {
		free(ks);
		free(out);
		CFRelease(plist);
		return 2;
	}
	CFDictionaryGetKeysAndValues((CFDictionaryRef)v, ks, NULL);
	long used = 0;
	for (CFIndex i = 0; i < m; i++) {
		char *s = NULL;
		if (preen_copy_string((CFTypeRef)ks[i], &s) == 0) {
			out[used++] = s;
		}
	}
	free(ks);
	CFRelease(plist);
	*keys = out;
	*count = used;
	return 0;
}

// preen_launch holds what preen_parse_launch_keys copies. Only the keys named
// in the function are ever copied; nothing else of the property list leaves
// it.
typedef struct {
	char *label, *program, *arg0, *script, *spaced, *bundle;
	int disabled;     // -1 key missing, 0 false, 1 true, 2 present and not a boolean
	int run_at_load;  // 1 only for a boolean true
	int keep_alive;   // 1 for a boolean true or a dictionary with entries
	long long interval;
	int calendar;     // 1 when StartCalendarInterval holds a dictionary or a list
	int watch;        // 1 when WatchPaths holds a list with entries
	char **assoc;
	long nassoc;
	int assoc_bad;    // AssociatedBundleIdentifiers is not a string or a list of strings
} preen_launch;

static void preen_free_launch(preen_launch *l) {
	free(l->label);
	free(l->program);
	free(l->arg0);
	free(l->script);
	free(l->spaced);
	free(l->bundle);
	for (long i = 0; i < l->nassoc; i++) {
		free(l->assoc[i]);
	}
	free(l->assoc);
	memset(l, 0, sizeof *l);
}

static int preen_bool_value(CFTypeRef v, int *out) {
	if (v == NULL || CFGetTypeID(v) != CFBooleanGetTypeID()) {
		return 0;
	}
	*out = CFBooleanGetValue((CFBooleanRef)v) ? 1 : 0;
	return 1;
}

// preen_path_ok says whether an argument can be shown as the script of an
// interpreter: an absolute path of at most 1024 bytes with no white space,
// no control character and none of ? = @ : after the first character. Text
// that holds a space is a command line, and one that holds those marks may
// hold a secret. With allow_space a plain space (0x20) is let through as well;
// every other white space and control character still is not.
static int preen_path_ok(const char *s, int allow_space) {
	size_t n = strlen(s);
	if (n == 0 || n > 1024 || s[0] != '/') {
		return 0;
	}
	for (size_t i = 0; i < n; i++) {
		unsigned char c = (unsigned char)s[i];
		if (c == 0x20 && allow_space) {
			continue;
		}
		if (c <= 0x20 || c == 0x7f) {
			return 0;
		}
		if (i > 0 && (c == '?' || c == '=' || c == '@' || c == ':')) {
			return 0;
		}
	}
	return 1;
}

static int preen_script_ok(const char *s) { return preen_path_ok(s, 0); }

// preen_parse_launch_keys parses the bytes of a launchd property list in
// memory and copies these top-level keys and no others: Label, Program,
// BundleProgram, the first entry of ProgramArguments (arg0), the first later
// entry of ProgramArguments that preen_script_ok accepts (script) and the
// first one before it that only a plain space keeps from passing (spaced), Disabled,
// RunAtLoad, KeepAlive (only whether it is on), StartInterval,
// StartCalendarInterval and WatchPaths (only whether they are set) and
// AssociatedBundleIdentifiers. A value of the wrong type is left out. It
// returns 0 for a dictionary and 1 for bytes that are not a property list or
// not a dictionary. The caller frees out with preen_free_launch.
static int preen_parse_launch_keys(const UInt8 *bytes, long n, preen_launch *out) {
	memset(out, 0, sizeof *out);
	out->disabled = -1;
	CFDataRef data = CFDataCreate(kCFAllocatorDefault, bytes, (CFIndex)n);
	if (data == NULL) {
		return 1;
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
	CFDictionaryRef dict = (CFDictionaryRef)plist;
	preen_copy_string(CFDictionaryGetValue(dict, CFSTR("Label")), &out->label);
	preen_copy_string(CFDictionaryGetValue(dict, CFSTR("Program")), &out->program);
	preen_copy_string(CFDictionaryGetValue(dict, CFSTR("BundleProgram")), &out->bundle);

	CFTypeRef args = CFDictionaryGetValue(dict, CFSTR("ProgramArguments"));
	if (args != NULL && CFGetTypeID(args) == CFArrayGetTypeID()) {
		CFIndex m = CFArrayGetCount((CFArrayRef)args);
		if (m > 0) {
			preen_copy_string(CFArrayGetValueAtIndex((CFArrayRef)args, 0), &out->arg0);
		}
		if (m > 4096) {
			m = 4096;
		}
		for (CFIndex i = 1; i < m && out->script == NULL; i++) {
			char *s = NULL;
			if (preen_copy_string(CFArrayGetValueAtIndex((CFArrayRef)args, i), &s) == 0) {
				if (preen_script_ok(s)) {
					out->script = s;
				} else if (out->spaced == NULL && preen_path_ok(s, 1)) {
					// Kept only as a candidate that is told from a command
					// line by looking for the file; see ParseLaunchKeysFound.
					out->spaced = s;
				} else {
					free(s);
				}
			}
		}
	}

	CFTypeRef v = CFDictionaryGetValue(dict, CFSTR("Disabled"));
	if (v != NULL) {
		int b = 0;
		out->disabled = preen_bool_value(v, &b) ? b : 2;
	}
	int b = 0;
	if (preen_bool_value(CFDictionaryGetValue(dict, CFSTR("RunAtLoad")), &b)) {
		out->run_at_load = b;
	}
	v = CFDictionaryGetValue(dict, CFSTR("KeepAlive"));
	if (preen_bool_value(v, &b)) {
		out->keep_alive = b;
	} else if (v != NULL && CFGetTypeID(v) == CFDictionaryGetTypeID() && CFDictionaryGetCount((CFDictionaryRef)v) > 0) {
		out->keep_alive = 1;
	}
	v = CFDictionaryGetValue(dict, CFSTR("StartInterval"));
	if (v != NULL && CFGetTypeID(v) == CFNumberGetTypeID()) {
		long long iv = 0;
		if (CFNumberGetValue((CFNumberRef)v, kCFNumberLongLongType, &iv) && iv > 0) {
			out->interval = iv;
		}
	}
	v = CFDictionaryGetValue(dict, CFSTR("StartCalendarInterval"));
	if (v != NULL && (CFGetTypeID(v) == CFDictionaryGetTypeID() || CFGetTypeID(v) == CFArrayGetTypeID())) {
		out->calendar = 1;
	}
	v = CFDictionaryGetValue(dict, CFSTR("WatchPaths"));
	if (v != NULL && CFGetTypeID(v) == CFArrayGetTypeID() && CFArrayGetCount((CFArrayRef)v) > 0) {
		out->watch = 1;
	}
	v = CFDictionaryGetValue(dict, CFSTR("AssociatedBundleIdentifiers"));
	if (v != NULL) {
		if (CFGetTypeID(v) == CFStringGetTypeID()) {
			char *s = NULL;
			if (preen_copy_string(v, &s) == 0) {
				out->assoc = calloc(1, sizeof(char *));
				if (out->assoc == NULL) {
					free(s);
					out->assoc_bad = 1;
				} else {
					out->assoc[0] = s;
					out->nassoc = 1;
				}
			} else {
				out->assoc_bad = 1;
			}
		} else if (CFGetTypeID(v) == CFArrayGetTypeID()) {
			CFIndex m = CFArrayGetCount((CFArrayRef)v);
			if (m > 256) {
				m = 256;
				out->assoc_bad = 1;
			}
			out->assoc = calloc(m > 0 ? (size_t)m : 1, sizeof(char *));
			if (out->assoc == NULL) {
				out->assoc_bad = 1;
			} else {
				for (CFIndex i = 0; i < m; i++) {
					char *s = NULL;
					if (preen_copy_string(CFArrayGetValueAtIndex((CFArrayRef)v, i), &s) == 0) {
						out->assoc[out->nassoc++] = s;
					} else {
						out->assoc_bad = 1;
					}
				}
			}
		} else {
			out->assoc_bad = 1;
		}
	}
	CFRelease(plist);
	return 0;
}

// preen_parse_string_map parses the bytes of a property list in memory and
// copies the entries of the top-level dictionary whose key and value are both
// strings, into two malloc'd arrays of malloc'd strings. An entry with
// anything else, or one that cannot be converted, is counted in *skipped. It
// returns
//   0 a dictionary; *count entries are copied
//   1 the bytes are not a property list, or not a dictionary
//   2 the dictionary has more than max entries, or memory ran out
static int preen_parse_string_map(const UInt8 *bytes, long n, long max, char ***keys, char ***vals, long *count, long *skipped) {
	*keys = NULL;
	*vals = NULL;
	*count = 0;
	*skipped = 0;
	CFDataRef data = CFDataCreate(kCFAllocatorDefault, bytes, (CFIndex)n);
	if (data == NULL) {
		return 1;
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
	CFIndex m = CFDictionaryGetCount((CFDictionaryRef)plist);
	if (m > max) {
		CFRelease(plist);
		return 2;
	}
	if (m == 0) {
		CFRelease(plist);
		return 0;
	}
	const void **ks = calloc((size_t)m, sizeof(void *));
	const void **vs = calloc((size_t)m, sizeof(void *));
	char **ok = calloc((size_t)m, sizeof(char *));
	char **ov = calloc((size_t)m, sizeof(char *));
	if (ks == NULL || vs == NULL || ok == NULL || ov == NULL) {
		free(ks);
		free(vs);
		free(ok);
		free(ov);
		CFRelease(plist);
		return 2;
	}
	CFDictionaryGetKeysAndValues((CFDictionaryRef)plist, ks, vs);
	long used = 0, skip = 0;
	for (CFIndex i = 0; i < m; i++) {
		char *k = NULL;
		char *v = NULL;
		if (preen_copy_string((CFTypeRef)ks[i], &k) == 0 && preen_copy_string((CFTypeRef)vs[i], &v) == 0) {
			ok[used] = k;
			ov[used] = v;
			used++;
		} else {
			free(k);
			free(v);
			skip++;
		}
	}
	free(ks);
	free(vs);
	CFRelease(plist);
	*keys = ok;
	*vals = ov;
	*count = used;
	*skipped = skip;
	return 0;
}

// preen_free_args frees an array that preen_parse_args made.
static void preen_free_args(char **args, long count) {
	if (args == NULL) {
		return;
	}
	for (long i = 0; i < count; i++) {
		free(args[i]);
	}
	free(args);
}

// preen_parse_args parses the bytes of a launchd property list in memory and
// copies every entry of ProgramArguments, in order, into a malloc'd array of
// malloc'd strings. It returns
//   0 a dictionary; *args holds *count strings, none when the key is missing
//   1 the bytes are not a property list, or not a dictionary
//   2 ProgramArguments is not an array, has more than max entries, or has an
//     entry that is not a string, holds a NUL or cannot be converted
static int preen_parse_args(const UInt8 *bytes, long n, long max, char ***args, long *count) {
	*args = NULL;
	*count = 0;
	CFDataRef data = CFDataCreate(kCFAllocatorDefault, bytes, (CFIndex)n);
	if (data == NULL) {
		return 1;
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
	CFTypeRef v = CFDictionaryGetValue((CFDictionaryRef)plist, CFSTR("ProgramArguments"));
	if (v == NULL) {
		CFRelease(plist);
		return 0;
	}
	if (CFGetTypeID(v) != CFArrayGetTypeID() || CFArrayGetCount((CFArrayRef)v) > max) {
		CFRelease(plist);
		return 2;
	}
	CFIndex m = CFArrayGetCount((CFArrayRef)v);
	char **out = calloc(m > 0 ? (size_t)m : 1, sizeof(char *));
	if (out == NULL) {
		CFRelease(plist);
		return 2;
	}
	for (CFIndex i = 0; i < m; i++) {
		if (preen_copy_string(CFArrayGetValueAtIndex((CFArrayRef)v, i), &out[i]) != 0) {
			preen_free_args(out, (long)m);
			CFRelease(plist);
			return 2;
		}
	}
	CFRelease(plist);
	*args = out;
	*count = (long)m;
	return 0;
}
*/
import "C"

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/fsx"
)

// maxPlist is the largest Info.plist that is read. A larger file counts as
// unreadable.
const maxPlist = 1 << 20

// ErrNoPlist means a bundle folder holds no Info.plist in any layout. It is
// not a failure: such a bundle simply has no id.
var ErrNoPlist = errors.New("apps: no Info.plist")

// Info is what a bundle's Info.plist says about it.
type Info struct {
	// ID is CFBundleIdentifier, empty when the key is missing. Name and
	// Display are CFBundleName and CFBundleDisplayName.
	ID      string
	Name    string
	Display string
}

// ReadInfo reads the Info.plist of the bundle folder d is open on. The file is
// reached through d one component at a time with no link allowed, opened with
// no link allowed, read to at most 1 MiB and parsed in memory: no path is
// handed to CoreFoundation, so a swap between a check and the read cannot
// lead it to another file. It tries Contents/Info.plist, then Info.plist,
// then Resources/Info.plist, then Versions/<v>/Resources/Info.plist for each
// version that is a real folder (the Current link is never followed).
//
// It returns an error wrapping ErrNoPlist when there is no plist at all. Any
// other error means a plist or one of its folders exists and cannot be used:
// it is a link, cannot be read, is too large, cannot be parsed, or holds an
// identifier that is not a string. A later step calls it again on an open
// bundle handle right before the bundle is moved.
func ReadInfo(d *fsx.Dir) (Info, error) {
	for _, c := range [][]string{
		{"Contents", "Info.plist"},
		{"Info.plist"},
		{"Resources", "Info.plist"},
	} {
		if c[0] == "Resources" {
			// A framework's Resources is usually a link to
			// Versions/Current/Resources. It is not followed; the versions
			// below are read under their own names. Without a real Versions
			// folder the link hides a plist, and that is an error.
			if id, _, err := d.Lstat("Resources"); err == nil && id.Type == unix.S_IFLNK {
				if vid, _, verr := d.Lstat("Versions"); verr == nil && vid.Type == unix.S_IFDIR {
					continue
				}
				return Info{}, errors.New("Resources is a link")
			}
		}
		data, found, err := readPlist(d, c...)
		if err != nil {
			return Info{}, err
		}
		if found {
			return parseInfo(data, strings.Join(c, "/"))
		}
	}
	versions, err := openChild(d, "Versions")
	if err != nil {
		return Info{}, fmt.Errorf("Versions: %w", err)
	}
	if versions != nil {
		defer versions.Close()
		names, err := versions.Names()
		if err != nil {
			return Info{}, fmt.Errorf("Versions cannot be listed: %w", err)
		}
		sort.Strings(names)
		for _, v := range names {
			// A link, Current above all, is skipped: its target is a folder
			// of Versions that is read under its own name.
			id, _, err := versions.Lstat(v)
			if err != nil {
				if notThere(err) {
					continue
				}
				return Info{}, fmt.Errorf("Versions/%s: %w", v, err)
			}
			if id.Type != unix.S_IFDIR {
				continue
			}
			vd, err := openChild(versions, v)
			if err != nil {
				return Info{}, fmt.Errorf("Versions/%s: %w", v, err)
			}
			if vd == nil {
				continue
			}
			data, found, err := readPlist(vd, "Resources", "Info.plist")
			vd.Close()
			if err != nil {
				return Info{}, fmt.Errorf("Versions/%s/%w", v, err)
			}
			if found {
				return parseInfo(data, "Versions/"+v+"/Resources/Info.plist")
			}
		}
	}
	return Info{}, ErrNoPlist
}

// ReadID is ReadInfo for callers that need only the bundle id.
func ReadID(d *fsx.Dir) (string, error) {
	in, err := ReadInfo(d)
	return in.ID, err
}

// readPlist reads the file at comps below d, at most maxPlist bytes. See
// readPlistMax.
func readPlist(d *fsx.Dir, comps ...string) (data []byte, found bool, err error) {
	return readPlistMax(d, maxPlist, comps...)
}

// readPlistMax reads the file at comps below d. found is false when a
// component is missing. A link anywhere on the way, a file that is not a
// regular file, a file larger than limit bytes, or a read error is an error.
func readPlistMax(d *fsx.Dir, limit int64, comps ...string) (data []byte, found bool, err error) {
	cur := d
	defer func() {
		if cur != d {
			cur.Close()
		}
	}()
	where := strings.Join(comps, "/")
	for _, c := range comps[:len(comps)-1] {
		next, err := openChild(cur, c)
		if cur != d {
			cur.Close()
		}
		cur = d
		if err != nil {
			if errors.Is(err, fsx.ErrLink) {
				return nil, false, fmt.Errorf("%s is a link", c)
			}
			return nil, false, fmt.Errorf("%s cannot be read: %w", where, err)
		}
		if next == nil {
			return nil, false, nil
		}
		cur = next
	}
	name := comps[len(comps)-1]
	id, _, err := cur.Lstat(name)
	if err != nil {
		if notThere(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("%s cannot be read: %w", where, err)
	}
	switch id.Type {
	case unix.S_IFLNK:
		return nil, false, fmt.Errorf("%s is a link", where)
	case unix.S_IFREG:
	default:
		return nil, false, fmt.Errorf("%s is not a regular file", where)
	}
	// The file is opened through the folder's handle: no path is involved,
	// so the depth of the bundle does not matter.
	f, err := cur.OpenFile(name)
	if err != nil {
		return nil, false, fmt.Errorf("%s cannot be read: %w", where, err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, false, fmt.Errorf("%s cannot be read: %w", where, err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Ino != id.Ino || uint64(uint32(st.Dev)) != id.Dev {
		return nil, false, fmt.Errorf("%s changed while it was opened", where)
	}
	if fi.Size() > limit {
		return nil, false, fmt.Errorf("%s is larger than %d bytes", where, limit)
	}
	data, err = io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, false, fmt.Errorf("%s cannot be read: %w", where, err)
	}
	if int64(len(data)) > limit {
		return nil, false, fmt.Errorf("%s is larger than %d bytes", where, limit)
	}
	return data, true, nil
}

// parseStringKey parses the bytes of a plist read from where and returns the
// string value of one top-level key. A missing key, a value that is not a
// string and bytes that are not a dictionary are errors.
func parseStringKey(data []byte, key, where string) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("%s is empty", where)
	}
	ck := C.CString(key)
	defer C.free(unsafe.Pointer(ck))
	var out *C.char
	rc := C.preen_parse_string_key((*C.UInt8)(unsafe.Pointer(&data[0])), C.long(len(data)), ck, &out)
	if out != nil {
		defer C.free(unsafe.Pointer(out))
	}
	switch rc {
	case 0:
		return C.GoString(out), nil
	case 2:
		return "", fmt.Errorf("%s has no %s", where, key)
	case 3:
		return "", fmt.Errorf("%s: %s is not a string", where, key)
	case 4:
		return "", fmt.Errorf("%s: %s cannot be used", where, key)
	}
	return "", fmt.Errorf("%s cannot be parsed", where)
}

// parseOptionalString parses the bytes of a plist read from where and returns
// the string value of one top-level key. found is false when the key is
// missing or does not hold a usable string; only bytes that are not a
// dictionary are an error.
func parseOptionalString(data []byte, key, where string) (val string, found bool, err error) {
	if len(data) == 0 {
		return "", false, fmt.Errorf("%s is empty", where)
	}
	ck := C.CString(key)
	defer C.free(unsafe.Pointer(ck))
	var out *C.char
	rc := C.preen_parse_string_key((*C.UInt8)(unsafe.Pointer(&data[0])), C.long(len(data)), ck, &out)
	if out != nil {
		defer C.free(unsafe.Pointer(out))
	}
	switch rc {
	case 0:
		return C.GoString(out), true, nil
	case 2, 3, 4:
		return "", false, nil
	}
	return "", false, fmt.Errorf("%s cannot be parsed", where)
}

// parseDictKeys parses the bytes of a plist read from where and returns the
// keys of the dictionary held by one top-level key: none when the key is
// missing. A value that is not a dictionary, and bytes that are not a
// dictionary, are errors.
func parseDictKeys(data []byte, key, where string) ([]string, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%s is empty", where)
	}
	ck := C.CString(key)
	defer C.free(unsafe.Pointer(ck))
	var keys **C.char
	var count C.long
	rc := C.preen_parse_dict_keys((*C.UInt8)(unsafe.Pointer(&data[0])), C.long(len(data)), ck, &keys, &count)
	switch rc {
	case 0:
	case 2:
		return nil, fmt.Errorf("%s: %s is not a dictionary", where, key)
	default:
		return nil, fmt.Errorf("%s cannot be parsed", where)
	}
	defer C.preen_free_args(keys, count)
	var out []string
	if keys != nil {
		for _, p := range unsafe.Slice(keys, int(count)) {
			out = append(out, C.GoString(p))
		}
	}
	return out, nil
}

// parseInfo parses the bytes of a plist read from where.
func parseInfo(data []byte, where string) (Info, error) {
	if len(data) == 0 {
		return Info{}, fmt.Errorf("%s is empty", where)
	}
	var id, name, display *C.char
	rc := C.preen_parse_info((*C.UInt8)(unsafe.Pointer(&data[0])), C.long(len(data)), &id, &name, &display)
	take := func(p *C.char) string {
		if p == nil {
			return ""
		}
		defer C.free(unsafe.Pointer(p))
		return strings.TrimSpace(C.GoString(p))
	}
	out := Info{ID: take(id), Name: take(name), Display: take(display)}
	switch rc {
	case 0:
		return out, nil
	case 2:
		return Info{}, fmt.Errorf("%s: CFBundleIdentifier is not a string", where)
	case 3:
		return Info{}, fmt.Errorf("%s: CFBundleIdentifier cannot be used", where)
	}
	return Info{}, fmt.Errorf("%s cannot be parsed", where)
}

// ParseStringKey parses the bytes of a property list that was read from where
// (a name for messages) and returns the string value of one top-level key. A
// missing key, a value that is not a string and bytes that are not a
// dictionary are errors. Nothing is read from disk.
func ParseStringKey(data []byte, key, where string) (string, error) {
	return parseStringKey(data, key, where)
}

// ParsePrograms parses the bytes of a launchd property list read from where
// and returns the programs it names, in this order and without the ones that
// are missing: Program, the first entry of ProgramArguments, BundleProgram.
// Nothing is read from disk, and nothing is checked about the paths.
func ParsePrograms(data []byte, where string) ([]string, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%s is empty", where)
	}
	var prog, arg0, bundle *C.char
	rc := C.preen_parse_programs((*C.UInt8)(unsafe.Pointer(&data[0])), C.long(len(data)), &prog, &arg0, &bundle)
	var out []string
	for _, p := range []*C.char{prog, arg0, bundle} {
		if p != nil {
			out = append(out, C.GoString(p))
			C.free(unsafe.Pointer(p))
		}
	}
	if rc != 0 {
		return nil, fmt.Errorf("%s cannot be parsed", where)
	}
	return out, nil
}

// maxProgramArguments is the most entries of ProgramArguments that are read.
const maxProgramArguments = 4096

// ParseProgramArguments parses the bytes of a launchd property list read from
// where and returns every entry of ProgramArguments, in order; none when the
// key is missing. ProgramArguments that is not an array of strings, or has
// more than 4096 entries, is an error, as are bytes that are not a
// dictionary. Nothing is read from disk.
func ParseProgramArguments(data []byte, where string) ([]string, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%s is empty", where)
	}
	var args **C.char
	var count C.long
	rc := C.preen_parse_args((*C.UInt8)(unsafe.Pointer(&data[0])), C.long(len(data)), C.long(maxProgramArguments), &args, &count)
	switch rc {
	case 0:
	case 2:
		return nil, fmt.Errorf("%s: ProgramArguments is not a list of strings", where)
	default:
		return nil, fmt.Errorf("%s cannot be parsed", where)
	}
	defer C.preen_free_args(args, count)
	var out []string
	if args != nil {
		for _, p := range unsafe.Slice(args, int(count)) {
			out = append(out, C.GoString(p))
		}
	}
	return out, nil
}

// LaunchKeys is what ParseLaunchKeys returns: the keys of a launchd property
// list that the startup list shows or decides by, and nothing else. The
// environment, every argument but the program and the script, and every
// other key are never copied out of the parsed list.
type LaunchKeys struct {
	// Label is the Label key, empty when it is missing or not a string.
	Label string
	// Program is the Program key, else the first entry of ProgramArguments,
	// empty when neither is a string. BundleProgram is the BundleProgram key.
	Program       string
	BundleProgram string
	// ProgramHidden is set when a program was named and is not kept, because
	// it is not shown by the rule of ShownPath: for example a whole command
	// line in one string.
	ProgramHidden bool
	// Script is the first later entry of ProgramArguments that is an absolute
	// path with no white space, and only when the interpreter test accepted
	// Program. Otherwise it is empty.
	Script string
	// Disabled is the Disabled key when it is a boolean. DisabledBad is set
	// when the key is there and is not a boolean.
	Disabled    *bool
	DisabledBad bool
	// RunAtLoad is true for a boolean true. KeepAlive is true for a boolean
	// true or a dictionary with entries. Interval is StartInterval in seconds,
	// 0 when it is missing or not above zero. Calendar and WatchPaths say only
	// that the key is set.
	RunAtLoad  bool
	KeepAlive  bool
	Interval   int64
	Calendar   bool
	WatchPaths bool
	// Associated is AssociatedBundleIdentifiers (a string or a list of
	// strings), without the entries that are not strings. AssociatedBad is set
	// when the key is there and something in it was not usable.
	Associated    []string
	AssociatedBad bool
}

// ParseLaunchKeys parses the bytes of a launchd property list read from where
// and returns the named keys of LaunchKeys. interp says whether a program is
// an interpreter; the script is kept only when it says yes, so that the
// arguments of any other program are dropped before they reach Go. Nothing is
// read from disk. Bytes that are not a dictionary are an error. A key of the
// wrong type is left out, never an error.
func ParseLaunchKeys(data []byte, where string, interp func(program string) bool) (LaunchKeys, error) {
	return ParseLaunchKeysFound(data, where, interp, nil)
}

// ParseLaunchKeysFound is ParseLaunchKeys with one more rule: a program or a
// script that holds plain spaces, and passes the rule of ShownPath in every
// other way, is kept when found says that a file exists at exactly that path.
// A path with spaces that found does not confirm, or any path when found is
// nil, is dropped as before. found is asked only about such paths.
func ParseLaunchKeysFound(data []byte, where string, interp func(program string) bool, found func(path string) bool) (LaunchKeys, error) {
	if len(data) == 0 {
		return LaunchKeys{}, fmt.Errorf("%s is empty", where)
	}
	var l C.preen_launch
	rc := C.preen_parse_launch_keys((*C.UInt8)(unsafe.Pointer(&data[0])), C.long(len(data)), &l)
	defer C.preen_free_launch(&l)
	if rc != 0 {
		return LaunchKeys{}, fmt.Errorf("%s cannot be parsed", where)
	}
	str := func(p *C.char) string {
		if p == nil {
			return ""
		}
		return C.GoString(p)
	}
	out := LaunchKeys{
		Label:         str(l.label),
		Program:       str(l.program),
		BundleProgram: str(l.bundle),
		RunAtLoad:     l.run_at_load != 0,
		KeepAlive:     l.keep_alive != 0,
		Interval:      int64(l.interval),
		Calendar:      l.calendar != 0,
		WatchPaths:    l.watch != 0,
		AssociatedBad: l.assoc_bad != 0,
	}
	if out.Program == "" {
		out.Program = str(l.arg0)
	}
	if out.Program != "" && !ShownPath(out.Program) && !(found != nil && spacedPath(out.Program) && found(out.Program)) {
		out.Program, out.ProgramHidden = "", true
	}
	switch l.disabled {
	case 0:
		f := false
		out.Disabled = &f
	case 1:
		t := true
		out.Disabled = &t
	case 2:
		out.DisabledBad = true
	}
	if out.Program != "" && interp != nil && interp(out.Program) {
		// The candidate with spaces stands before the plain script, so it is
		// the first later argument that is a path when its file is there.
		if sp := str(l.spaced); found != nil && spacedPath(sp) && found(sp) {
			out.Script = sp
		} else if ShownPath(str(l.script)) {
			out.Script = str(l.script)
		}
	}
	if l.assoc != nil {
		for _, p := range unsafe.Slice(l.assoc, int(l.nassoc)) {
			out.Associated = append(out.Associated, C.GoString(p))
		}
	}
	return out, nil
}

// maxStringMapEntries is the most entries ParseStringMap reads.
const maxStringMapEntries = 100000

// ParseStringMap parses the bytes of a property list read from where and
// returns the entries of its top-level dictionary whose key and value are both
// strings, and how many entries were left out because they were not. Bytes
// that are not a dictionary, and a dictionary with more than 100000 entries,
// are errors. Nothing is read from disk.
func ParseStringMap(data []byte, where string) (entries map[string]string, skipped int, err error) {
	if len(data) == 0 {
		return nil, 0, fmt.Errorf("%s is empty", where)
	}
	var keys, vals **C.char
	var count, skip C.long
	rc := C.preen_parse_string_map((*C.UInt8)(unsafe.Pointer(&data[0])), C.long(len(data)), C.long(maxStringMapEntries), &keys, &vals, &count, &skip)
	switch rc {
	case 0:
	case 2:
		return nil, 0, fmt.Errorf("%s has too many entries", where)
	default:
		return nil, 0, fmt.Errorf("%s cannot be parsed", where)
	}
	defer C.preen_free_args(keys, count)
	defer C.preen_free_args(vals, count)
	entries = map[string]string{}
	if keys != nil {
		ks := unsafe.Slice(keys, int(count))
		vs := unsafe.Slice(vals, int(count))
		for i := range ks {
			entries[C.GoString(ks[i])] = C.GoString(vs[i])
		}
	}
	return entries, int(skip), nil
}

// maxShownPath is the longest program or script that is kept.
const maxShownPath = 1024

// spacedPath says whether p is a path that ShownPath refuses only because it
// holds a plain space: absolute, at most 1024 bytes, at least one space, no
// other white space or control character, and none of ? = @ : after the
// first character.
func spacedPath(p string) bool {
	if !strings.Contains(p, " ") || len(p) > maxShownPath || p[0] != '/' {
		return false
	}
	return ShownPath(strings.ReplaceAll(p, " ", "_"))
}

// ShownPath says whether a program or a script may be stored and shown: an
// absolute path of at most 1024 bytes with no white space, no control
// character, and none of ? = @ : after the first character. Anything else,
// such as a command line in one string or a path with a token in it, is not
// stored.
func ShownPath(p string) bool {
	if p == "" || len(p) > maxShownPath || p[0] != '/' {
		return false
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c <= 0x20 || c == 0x7f {
			return false
		}
		if i > 0 && (c == '?' || c == '=' || c == '@' || c == ':') {
			return false
		}
	}
	return true
}
