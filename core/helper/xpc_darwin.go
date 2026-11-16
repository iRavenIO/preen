//go:build darwin && !preentest

package helper

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <stdlib.h>
#include "xpc_darwin.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"unsafe"
)

// OwnTeam reads the team id from this program's own signature. A program with
// no valid signature, or an ad hoc one, has none: the helper then exits (the
// team id is never a constant of the repo).
func OwnTeam() (string, error) {
	buf := make([]byte, 64)
	switch C.preen_own_team((*C.char)(unsafe.Pointer(&buf[0])), C.size_t(len(buf))) {
	case 0:
		for i, b := range buf {
			if b == 0 {
				return string(buf[:i]), nil
			}
		}
		return "", errors.New("helper: the team id is too long")
	case 2:
		return "", errors.New("helper: this program has no team in its signature (an ad hoc build)")
	}
	return "", errors.New("helper: this program has no valid signature of its own")
}

// CheckRequirement parses the requirement string with the Security framework,
// so that a string the system would reject is found at the start and not by a
// silent refusal of every peer.
func CheckRequirement(req string) error {
	cs := C.CString(req)
	defer C.free(unsafe.Pointer(cs))
	if rc := C.preen_check_requirement(cs); rc != 0 {
		return fmt.Errorf("helper: the code-signing requirement does not parse (status %d)", int(rc))
	}
	return nil
}

// NewListener makes the XPC listener of the Mach service.
func NewListener(cfg ListenConfig) (Listener, error) {
	if cfg.Handler == nil || cfg.Service == "" || cfg.Requirement == "" {
		return nil, errors.New("helper: a listener needs a handler, a service name and a requirement")
	}
	return &xpcListener{cfg: cfg}, nil
}

type xpcListener struct{ cfg ListenConfig }

// peers are the connections now open, by the address of their XPC object. A
// peer is entered when the system hands it over (with its user id) and gets its
// Conn at its first message.
var (
	peerMu sync.Mutex
	peers  = map[uintptr]*peerState{}
	active *Handler
)

type peerState struct {
	uid  uint32
	conn *Conn // made at the first message
	wg   sync.WaitGroup
}

func (l *xpcListener) Serve(ctx context.Context) error {
	peerMu.Lock()
	if active != nil {
		peerMu.Unlock()
		return errors.New("helper: one listener per program")
	}
	active = l.cfg.Handler
	peerMu.Unlock()
	svc := C.CString(l.cfg.Service)
	req := C.CString(l.cfg.Requirement)
	defer C.free(unsafe.Pointer(svc))
	defer C.free(unsafe.Pointer(req))
	if rc := C.preen_xpc_listen(svc, req); rc != 0 {
		return fmt.Errorf("helper: the listener for %s could not start", l.cfg.Service)
	}
	<-ctx.Done()
	C.preen_xpc_stop()
	return nil
}

//export goOnConnect
func goOnConnect(conn C.uintptr_t, euid C.uint) {
	peerMu.Lock()
	h := active
	if h != nil {
		peers[uintptr(conn)] = &peerState{uid: uint32(euid)}
	}
	peerMu.Unlock()
	if h == nil {
		// No handler to serve it: give the retain of the C side up.
		C.preen_xpc_release(conn)
	}
	// Nothing is trusted here and nothing holds the helper: the system checks
	// each message against the requirement as it arrives, and the Conn is made
	// when the first one gets through (goOnMessage).
}

//export goOnMessage
func goOnMessage(conn C.uintptr_t, data unsafe.Pointer, n C.size_t, reply C.uintptr_t) {
	peerMu.Lock()
	ps := peers[uintptr(conn)]
	h := active
	if ps != nil && ps.conn == nil && h != nil {
		// A message reached us, so the system found the peer to meet the
		// requirement. Only now does the peer count as holding the helper.
		if c, err := h.Connect(Peer{UID: ps.uid, Trusted: true}); err == nil {
			ps.conn = c
		}
	}
	if ps != nil && ps.conn != nil {
		ps.wg.Add(1)
	}
	peerMu.Unlock()
	if ps == nil || ps.conn == nil {
		C.preen_xpc_reply(reply, nil, 0)
		return
	}
	var raw []byte
	if n > 0 && int(n) <= MaxMessage {
		raw = C.GoBytes(data, C.int(n))
	} else {
		raw = []byte{} // too long or empty: Decode refuses it as bad-request
	}
	go func() {
		defer ps.wg.Done()
		out := ps.conn.Handle(raw, func(b []byte) {
			if len(b) > 0 {
				C.preen_xpc_send(conn, unsafe.Pointer(&b[0]), C.size_t(len(b)))
			}
		})
		if len(out) == 0 {
			C.preen_xpc_reply(reply, nil, 0)
			return
		}
		C.preen_xpc_reply(reply, unsafe.Pointer(&out[0]), C.size_t(len(out)))
	}()
}

//export goOnClose
func goOnClose(conn C.uintptr_t) {
	peerMu.Lock()
	ps := peers[uintptr(conn)]
	delete(peers, uintptr(conn))
	peerMu.Unlock()
	if ps == nil {
		return
	}
	if ps.conn != nil {
		ps.conn.Close()
	}
	go func() {
		// The connection object is given up only when no request of it is left
		// that could still send on it.
		ps.wg.Wait()
		C.preen_xpc_release(conn)
	}()
}
