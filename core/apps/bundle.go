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
