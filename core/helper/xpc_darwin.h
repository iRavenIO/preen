//go:build !preentest

#ifndef PREEN_XPC_DARWIN_H
#define PREEN_XPC_DARWIN_H

#include <stddef.h>
#include <stdint.h>

// preen_own_team writes the team id of this program's own signature into buf
// (at most n bytes, with the end mark). It returns 0 on success, 1 when the
// program has no valid signature of its own and 2 when the signature has no
// team (an ad hoc signature), 3 when the team does not fit.
int preen_own_team(char *buf, size_t n);

// preen_check_requirement parses a code-signing requirement string. It returns
// 0 when the string is valid and a non-zero status when it is not.
int preen_check_requirement(const char *requirement);

// PREEN_XPC_SLOTS is how many listeners one program can have at a time.
#define PREEN_XPC_SLOTS 3

// preen_xpc_listen starts the listener of a Mach service under a tag, a number
// below PREEN_XPC_SLOTS that no running listener has. Each peer gets the
// listener's own code-signing requirement before it is resumed; a peer for
// which the system cannot set it is cancelled and never read. The system checks
// each message against the requirement and tells the listener of a peer that
// fails. goOnConnect gets the tag with each peer. goOnListenerEnd gets serial
// when the listener ends, also after preen_xpc_stop. It returns 0 on success.
int preen_xpc_listen(const char *service, const char *requirement, int tag, uint64_t serial);

// preen_xpc_stop cancels the listener of the tag and frees the tag.
void preen_xpc_stop(int tag);

// preen_xpc_send sends an event on a peer connection and calls goOnSent with its
// size once it has gone. preen_xpc_reply sends the
// reply for one request (bytes may be NULL: the reply is dropped) and gives the
// reply object up. sent is how many events of this request went out before it: the
// system does not promise that they arrive first, so the reply carries the number
// beside its text and the app waits for them. preen_xpc_release gives the connection up, after Go has
// finished with it.
void preen_xpc_send(uintptr_t conn, const void *bytes, size_t n);
void preen_xpc_reply(uintptr_t reply, const void *bytes, size_t n, uint64_t sent);
void preen_xpc_release(uintptr_t conn);

// preen_xpc_cancel ends a connection; its last event follows.
void preen_xpc_cancel(uintptr_t conn);

#endif
