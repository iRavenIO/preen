//go:build !preentest

#ifndef PREEN_XPC_DARWIN_H
#define PREEN_XPC_DARWIN_H

#include <stddef.h>
#include <stdint.h>

// preen_own_team writes the team id of this program's own signature into buf
// (at most n bytes, with the end mark). It returns 0 on success, 1 when the
// program has no valid signature of its own and 2 when the signature has no
// team (an ad hoc signature).
int preen_own_team(char *buf, size_t n);

// preen_check_requirement parses a code-signing requirement string. It returns
// 0 when the string is valid and a non-zero status when it is not.
int preen_check_requirement(const char *requirement);

// preen_xpc_listen starts the listener of the Mach service. Each peer gets the
// code-signing requirement before it is resumed; a peer for which the system
// cannot set it is cancelled and never read. The system checks each message
// against the requirement and tells the listener of a peer that fails.
int preen_xpc_listen(const char *service, const char *requirement);

// preen_xpc_stop cancels the listener.
void preen_xpc_stop(void);

// preen_xpc_send sends an event on a peer connection. preen_xpc_reply sends the
// reply for one request (bytes may be NULL: the reply is dropped) and gives the
// reply object up. preen_xpc_release gives the connection up, after Go has
// finished with it.
void preen_xpc_send(uintptr_t conn, const void *bytes, size_t n);
void preen_xpc_reply(uintptr_t reply, const void *bytes, size_t n);
void preen_xpc_release(uintptr_t conn);

#endif
