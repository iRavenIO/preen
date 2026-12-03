#ifndef PREEN_PLISTCF_H
#define PREEN_PLISTCF_H
// preen_plist_reads returns 1 when CoreFoundation reads the bytes as a
// property list, 0 when it refuses them, -1 when it could not be asked.
int preen_plist_reads(const unsigned char *p, long n);
#endif
