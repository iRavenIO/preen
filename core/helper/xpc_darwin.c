//go:build !preentest

// The XPC side of preen-helper. It only receives a message, copies its bytes,
// calls one Go function and sends what Go returns. It decides nothing but the
// requirement on each peer.

#include <dispatch/dispatch.h>
#include <xpc/xpc.h>
#include <Security/Security.h>
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>
#include <string.h>

#include "_cgo_export.h"
#include "xpc_darwin.h"

static xpc_connection_t listener;
static const char *json_key = "json";

int preen_own_team(char *buf, size_t n) {
	SecCodeRef self = NULL;
	CFDictionaryRef info = NULL;
	int rc = 1;
	if (SecCodeCopySelf(kSecCSDefaultFlags, &self) != errSecSuccess) {
		return 1;
	}
	if (SecCodeCheckValidity(self, kSecCSDefaultFlags, NULL) != errSecSuccess) {
		CFRelease(self);
		return 1;
	}
	if (SecCodeCopySigningInformation((SecStaticCodeRef)self, kSecCSSigningInformation, &info) == errSecSuccess && info != NULL) {
		CFStringRef team = CFDictionaryGetValue(info, kSecCodeInfoTeamIdentifier);
		if (team == NULL) {
			rc = 2;
		} else if (CFStringGetCString(team, buf, (CFIndex)n, kCFStringEncodingUTF8)) {
			rc = 0;
		}
	}
	if (info != NULL) {
		CFRelease(info);
	}
	CFRelease(self);
	return rc;
}

// preen_check_requirement parses the requirement string with the Security
// framework, which this file already uses for the program's own signature. It
// returns 0 when the string is a valid requirement, else the OSStatus (never 0).
int preen_check_requirement(const char *requirement) {
	CFStringRef text = CFStringCreateWithCString(NULL, requirement, kCFStringEncodingUTF8);
	if (text == NULL) {
		return -1;
	}
	SecRequirementRef parsed = NULL;
	OSStatus st = SecRequirementCreateWithString(text, kSecCSDefaultFlags, &parsed);
	CFRelease(text);
	if (parsed != NULL) {
		CFRelease(parsed);
	}
	return st == errSecSuccess ? 0 : (st != 0 ? (int)st : -1);
}

static void handle_peer(xpc_connection_t peer, const char *requirement) {
	// The requirement is set before the connection is resumed. Setting it checks
	// nothing by itself: the system checks each message as it arrives, drops
	// the message of a peer that fails, and tells this side with an error event
	// (XPC_ERROR_PEER_CODE_SIGNING_REQUIREMENT). So Go is told of the peer only
	// to remember its user id; it makes its connection object, and counts the
	// peer as holding the helper, when the first message arrives.
	if (xpc_connection_set_peer_code_signing_requirement(peer, requirement) != 0) {
		xpc_connection_cancel(peer);
		return;
	}
	uid_t euid = xpc_connection_get_euid(peer);
	// This retain is given up by preen_xpc_release, which goOnClose calls for
	// every peer goOnConnect was told of (also when no message ever came), and
	// by goOnConnect itself when it cannot keep the peer.
	xpc_retain(peer);
	goOnConnect((GoUintptr)peer, (GoUint32)euid);
	xpc_connection_set_event_handler(peer, ^(xpc_object_t ev) {
		xpc_type_t t = xpc_get_type(ev);
		if (t == XPC_TYPE_DICTIONARY) {
			size_t n = 0;
			const void *p = xpc_dictionary_get_data(ev, json_key, &n);
			if (p == NULL) {
				return;
			}
			xpc_object_t reply = xpc_dictionary_create_reply(ev);
			goOnMessage((GoUintptr)peer, (void *)p, (GoInt)n, (GoUintptr)reply);
		} else if (t == XPC_TYPE_ERROR) {
			if (ev == XPC_ERROR_PEER_CODE_SIGNING_REQUIREMENT) {
				// The peer failed the requirement: end the connection.
				xpc_connection_cancel(peer);
			}
			goOnClose((GoUintptr)peer);
		}
	});
	xpc_connection_resume(peer);
}

int preen_xpc_listen(const char *service, const char *requirement) {
	char *req = strdup(requirement);
	if (req == NULL) {
		return 1;
	}
	listener = xpc_connection_create_mach_service(service, NULL, XPC_CONNECTION_MACH_SERVICE_LISTENER);
	if (listener == NULL) {
		free(req);
		return 1;
	}
	xpc_connection_set_event_handler(listener, ^(xpc_object_t ev) {
		if (xpc_get_type(ev) == XPC_TYPE_CONNECTION) {
			handle_peer((xpc_connection_t)ev, req);
		}
	});
	xpc_connection_resume(listener);
	return 0;
}

void preen_xpc_stop(void) {
	if (listener != NULL) {
		xpc_connection_cancel(listener);
	}
}

void preen_xpc_send(uintptr_t conn, const void *bytes, size_t n) {
	xpc_object_t d = xpc_dictionary_create(NULL, NULL, 0);
	xpc_dictionary_set_data(d, json_key, bytes, n);
	xpc_connection_send_message((xpc_connection_t)conn, d);
	xpc_release(d);
}

void preen_xpc_reply(uintptr_t reply, const void *bytes, size_t n) {
	xpc_object_t r = (xpc_object_t)reply;
	if (r == NULL) {
		return;
	}
	if (bytes != NULL) {
		xpc_dictionary_set_data(r, json_key, bytes, n);
		xpc_connection_t c = xpc_dictionary_get_remote_connection(r);
		if (c != NULL) {
			xpc_connection_send_message(c, r);
		}
	}
	xpc_release(r);
}

void preen_xpc_release(uintptr_t conn) {
	xpc_release((xpc_object_t)conn);
}
