#include <CoreFoundation/CoreFoundation.h>
#include "plistcf_darwin.h"

int preen_plist_reads(const unsigned char *p, long n) {
	CFDataRef d = CFDataCreate(NULL, p, (CFIndex)n);
	if (d == NULL) {
		return -1;
	}
	CFErrorRef err = NULL;
	CFPropertyListRef pl = CFPropertyListCreateWithData(NULL, d, kCFPropertyListImmutable, NULL, &err);
	int rc = pl != NULL ? 1 : 0;
	if (pl != NULL) {
		CFRelease(pl);
	}
	if (err != NULL) {
		CFRelease(err);
	}
	CFRelease(d);
	return rc;
}
