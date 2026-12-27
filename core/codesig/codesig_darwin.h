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
// mode is one of these.
#define PREEN_QUICK 0  // resources are not validated
#define PREEN_DEEP 1   // resources are validated
#define PREEN_STRICT 2 // as Gatekeeper does it
int preen_codesig(const char *path, int mode, preen_sig *out);

#endif
