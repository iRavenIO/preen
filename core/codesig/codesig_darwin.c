#include <Security/Security.h>
#include <CoreFoundation/CoreFoundation.h>
#include <string.h>

#include "codesig_darwin.h"

static int meets(SecStaticCodeRef code, SecCSFlags flags, const char *text) {
	CFStringRef s = CFStringCreateWithCString(NULL, text, kCFStringEncodingUTF8);
	SecRequirementRef req = NULL;
	int ok = 0;
	if (s != NULL && SecRequirementCreateWithString(s, kSecCSDefaultFlags, &req) == errSecSuccess && req != NULL) {
		ok = SecStaticCodeCheckValidity(code, flags, req) == errSecSuccess;
	}
	if (req != NULL) CFRelease(req);
	if (s != NULL) CFRelease(s);
	return ok;
}

int preen_codesig(const char *path, int mode, preen_sig *out) {
	memset(out, 0, sizeof(*out));
	CFURLRef url = CFURLCreateFromFileSystemRepresentation(NULL, (const UInt8 *)path, (CFIndex)strlen(path), false);
	if (url == NULL) {
		return -1;
	}
	SecStaticCodeRef code = NULL;
	OSStatus st = SecStaticCodeCreateWithPath(url, kSecCSDefaultFlags, &code);
	CFRelease(url);
	if (st != errSecSuccess || code == NULL) {
		return st != 0 ? (int)st : -1;
	}
	SecCSFlags flags = mode == PREEN_DEEP ? kSecCSDefaultFlags : kSecCSDoNotValidateResources;
	// The strict check of a new app: every nested program, every file, all
	// processors, and nothing beside the signed files.
	SecCSFlags check = flags;
	if (mode == PREEN_STRICT) {
		check = kSecCSStrictValidate | kSecCSCheckNestedCode | kSecCSCheckAllArchitectures |
			kSecCSRestrictSymlinks | kSecCSRestrictSidebandData;
	}
	out->status = (int)SecStaticCodeCheckValidity(code, check, NULL);
	if (out->status == -67062) { // unsigned
		CFRelease(code);
		return 0;
	}
	CFDictionaryRef info = NULL;
	if (SecCodeCopySigningInformation(code, kSecCSSigningInformation, &info) == errSecSuccess && info != NULL) {
		CFNumberRef fl = CFDictionaryGetValue(info, kSecCodeInfoFlags);
		int v = 0;
		if (fl != NULL && CFGetTypeID(fl) == CFNumberGetTypeID() && CFNumberGetValue(fl, kCFNumberIntType, &v)) {
			out->adhoc = (v & kSecCodeSignatureAdhoc) != 0;
		}
		CFStringRef s = CFDictionaryGetValue(info, kSecCodeInfoIdentifier);
		if (s != NULL && CFGetTypeID(s) == CFStringGetTypeID()) {
			CFStringGetCString(s, out->ident, sizeof(out->ident), kCFStringEncodingUTF8);
		}
		s = CFDictionaryGetValue(info, kSecCodeInfoTeamIdentifier);
		if (s != NULL && CFGetTypeID(s) == CFStringGetTypeID()) {
			CFStringGetCString(s, out->team, sizeof(out->team), kCFStringEncodingUTF8);
		}
		CFDataRef h = CFDictionaryGetValue(info, kSecCodeInfoUnique);
		if (h != NULL && CFGetTypeID(h) == CFDataGetTypeID() && CFDataGetLength(h) > 0 && CFDataGetLength(h) <= (CFIndex)sizeof(out->cdhash)) {
			out->cdhash_n = (int)CFDataGetLength(h);
			memcpy(out->cdhash, CFDataGetBytePtr(h), (size_t)out->cdhash_n);
		}
		CFArrayRef certs = CFDictionaryGetValue(info, kSecCodeInfoCertificates);
		if (certs != NULL && CFGetTypeID(certs) == CFArrayGetTypeID() && CFArrayGetCount(certs) > 0) {
			SecCertificateRef leaf = (SecCertificateRef)CFArrayGetValueAtIndex(certs, 0);
			CFDataRef der = SecCertificateCopyData(leaf);
			if (der != NULL) {
				if (CFDataGetLength(der) > 0 && CFDataGetLength(der) <= (CFIndex)sizeof(out->leaf)) {
					out->leaf_n = (int)CFDataGetLength(der);
					memcpy(out->leaf, CFDataGetBytePtr(der), (size_t)out->leaf_n);
				}
				CFRelease(der);
			}
		}
		CFRelease(info);
	}
	if (out->status == 0 && !out->adhoc) {
		out->apple = meets(code, flags, "anchor apple");
		out->appstore = meets(code, flags, "anchor apple generic and certificate leaf[field.1.2.840.113635.100.6.1.9]");
		out->devid = meets(code, flags, "anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] and certificate leaf[field.1.2.840.113635.100.6.1.13]");
	}
	CFRelease(code);
	return 0;
}
