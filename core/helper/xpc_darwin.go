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

// NewListener makes the XPC listener of the Mach service.
func NewListener(cfg ListenConfig) (Listener, error) {
	if cfg.Handler == nil || cfg.Service == "" || cfg.Requirement == "" {
		return nil, errors.New("helper: a listener needs a handler, a service name and a requirement")
	}
	return &xpcListener{cfg: cfg}, nil
}

type xpcListener struct{ cfg ListenConfig }

// peers are the connections now open, by the address of their XPC object.
var (
	peerMu sync.Mutex
	peers  = map[uintptr]*peerState{}
	active *Handler
)

type peerState struct {
	conn *Conn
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
	peerMu.Unlock()
	if h == nil {
		return
	}
	// The C side calls this only after the system accepted the requirement on
	// the peer, so the peer is trusted; its user id is the system's answer.
	c, err := h.Connect(Peer{UID: uint32(euid), Trusted: true})
	if err != nil {
		return
	}
	peerMu.Lock()
	peers[uintptr(conn)] = &peerState{conn: c}
	peerMu.Unlock()
}

//export goOnMessage
func goOnMessage(conn C.uintptr_t, data unsafe.Pointer, n C.size_t, reply C.uintptr_t) {
	peerMu.Lock()
	ps := peers[uintptr(conn)]
	if ps != nil {
		ps.wg.Add(1)
	}
	peerMu.Unlock()
	if ps == nil {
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
	ps.conn.Close()
	go func() {
		// The connection object is given up only when no request of it is left
		// that could still send on it.
		ps.wg.Wait()
		C.preen_xpc_release(conn)
	}()
}
