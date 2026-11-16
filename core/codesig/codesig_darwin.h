#ifndef PREEN_CODESIG_DARWIN_H
#define PREEN_CODESIG_DARWIN_H

#include <stdlib.h>
#include <stddef.h>

typedef struct {
	int status;        // validity result, 0 when valid
	int adhoc, apple, appstore, devid;
	char ident[256];
	char team[32];
	unsigned char cdhash[64];
	int cdhash_n;
	unsigned char leaf[6144];
	int leaf_n;
} preen_sig;

// preen_codesig reads the signing facts of path. It returns 0 when the path
// could be opened as static code (the verdict is in out->status), else the
// OSStatus of the failed call (never 0).
int preen_codesig(const char *path, int deep, preen_sig *out);

#endif
