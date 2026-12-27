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
	"sync/atomic"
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
		return "", errors.New("helper: the team id has no end")
	case 3:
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

// NewListener makes the XPC listener of one Mach service.
func NewListener(cfg ListenConfig) (Listener, error) {
	if cfg.Accept == nil || cfg.Service == "" || cfg.Requirement == "" {
		return nil, errors.New("helper: a listener needs an acceptor, a service name and a requirement")
	}
	return &xpcListener{cfg: cfg}, nil
}

type xpcListener struct{ cfg ListenConfig }

// xpcSlots is how many services one program can serve at a time: the app's, the
// monitor's and the network filter's. It is the size of the C side's array too.
const xpcSlots = C.PREEN_XPC_SLOTS

// peers are the connections now open, by the address of their XPC object. A
// peer is entered when the system hands it over (with its user id and the
// acceptor of the listener that let it in) and gets its conn at its first
// message. served are the listeners now running, by the tag the C side knows
// them by.
var (
	peerMu sync.Mutex
	peers  = map[uintptr]*peerState{}
	served [xpcSlots]*ListenConfig
	quiet  [xpcSlots]silent
	// ends has, for each listener that runs, what its end closes.
	ends   = map[uint64]chan struct{}{}
	serial uint64
)

type peerState struct {
	pid    int32
	uid    uint32
	accept Acceptor // of the listener that let the peer in, never changed
	conn   PeerConn // made at the first message
	wg     sync.WaitGroup
	// line orders the messages of a connection that asks for it.
	line line
	tag  int
	// out bounds what waits to be sent.
	out *window
}

// claim takes a free tag for the listener. A service is served once.
func claim(cfg ListenConfig) (int, error) {
	peerMu.Lock()
	defer peerMu.Unlock()
	tag := -1
	for i, c := range served {
		switch {
		case c == nil:
			if tag < 0 {
				tag = i
			}
		case c.Service == cfg.Service:
			return 0, fmt.Errorf("helper: %s is already served", cfg.Service)
		}
	}
	if tag < 0 {
		return 0, errors.New("helper: no room for another listener")
	}
	served[tag] = &cfg
	quiet[tag] = silent{}
	return tag, nil
}

func unclaim(tag int) {
	peerMu.Lock()
	served[tag] = nil
	peerMu.Unlock()
}

func (l *xpcListener) Serve(ctx context.Context) error {
	tag, err := claim(l.cfg)
	if err != nil {
		return err
	}
	defer unclaim(tag)
	svc := C.CString(l.cfg.Service)
	req := C.CString(l.cfg.Requirement)
	defer C.free(unsafe.Pointer(svc))
	defer C.free(unsafe.Pointer(req))
	ended := make(chan struct{})
	peerMu.Lock()
	serial++
	mine := serial
	ends[mine] = ended
	peerMu.Unlock()
	defer func() {
		peerMu.Lock()
		delete(ends, mine)
		peerMu.Unlock()
	}()
	if rc := C.preen_xpc_listen(svc, req, C.int(tag), C.uint64_t(mine)); rc != 0 {
		return fmt.Errorf("helper: the listener for %s could not start", l.cfg.Service)
	}
	select {
	case <-ctx.Done():
	case <-ended:
	}
	C.preen_xpc_stop(C.int(tag))
	if ctx.Err() == nil {
		return fmt.Errorf("helper: the listener for %s ended", l.cfg.Service)
	}
	return nil
}

//export goOnListenerEnd
func goOnListenerEnd(serial C.uint64_t) {
	peerMu.Lock()
	defer peerMu.Unlock()
	if ended := ends[uint64(serial)]; ended != nil {
		delete(ends, uint64(serial))
		close(ended)
	}
}

//export goOnSent
func goOnSent(conn C.uintptr_t, n C.size_t) {
	peerMu.Lock()
	ps := peers[uintptr(conn)]
	peerMu.Unlock()
	if ps != nil {
		ps.out.give(int(n))
	}
}

// goOnConnect answers 1 when the peer is kept and 0 when nothing serves it.
//
//export goOnConnect
func goOnConnect(conn C.uintptr_t, euid C.uint, pid C.int, tag C.int) C.int {
	peerMu.Lock()
	defer peerMu.Unlock()
	if tag < 0 || int(tag) >= len(served) || served[tag] == nil {
		return 0
	}
	peers[uintptr(conn)] = &peerState{uid: uint32(euid), pid: int32(pid), accept: served[tag].Accept, tag: int(tag), out: newWindow()}
	// The one to end is of this listener, so it is retained already: a listener
	// hands over one peer at a time. It stays in peers until its last event, and
	// goOnClose takes peerMu before it releases.
	if oldest, full := quiet[tag].add(uint32(euid), uintptr(conn)); full {
		C.preen_xpc_cancel(C.uintptr_t(oldest))
	}
	// Nothing is trusted here and nothing holds the helper: the system checks
	// each message against the requirement as it arrives, and the conn is made
	// when the first one gets through (goOnMessage).
	return 1
}

//export goOnMessage
func goOnMessage(conn C.uintptr_t, data unsafe.Pointer, n C.size_t, reply C.uintptr_t) {
	var raw []byte
	if n > 0 && int(n) <= MaxMessage {
		raw = C.GoBytes(data, C.int(n))
	} else {
		raw = []byte{} // too long or empty: Decode refuses it as bad-request
	}
	peerMu.Lock()
	ps := peers[uintptr(conn)]
	if ps != nil && ps.conn == nil {
		// A message reached us, so the system found the peer to meet the
		// requirement. Only now does the peer count as holding the helper.
		if c, err := ps.accept.Accept(Peer{UID: ps.uid, PID: ps.pid, Trusted: true}); err == nil {
			ps.conn = c
			quiet[ps.tag].remove(ps.uid, uintptr(conn))
		}
	}
	var wait <-chan struct{}
	done := func() {}
	if ps != nil && ps.conn != nil {
		ps.wg.Add(1)
		wait, done = turn(&ps.line, ps.conn, raw)
	}
	peerMu.Unlock()
	if ps == nil || ps.conn == nil {
		C.preen_xpc_reply(reply, nil, 0, 0)
		return
	}
	go func() {
		defer ps.wg.Done()
		defer done()
		if wait != nil {
			<-wait
		}
		// The reply can overtake the last events, so it says how many there are.
		var sent atomic.Uint64
		out := ps.conn.Handle(raw, func(b []byte) {
			if len(b) > 0 && ps.out.take(len(b)) {
				sent.Add(1)
				C.preen_xpc_send(conn, unsafe.Pointer(&b[0]), C.size_t(len(b)))
			}
		})
		if len(out) == 0 {
			C.preen_xpc_reply(reply, nil, 0, 0)
			return
		}
		C.preen_xpc_reply(reply, unsafe.Pointer(&out[0]), C.size_t(len(out)), C.uint64_t(sent.Load()))
	}()
}

//export goOnClose
func goOnClose(conn C.uintptr_t) {
	peerMu.Lock()
	ps := peers[uintptr(conn)]
	delete(peers, uintptr(conn))
	if ps != nil {
		quiet[ps.tag].remove(ps.uid, uintptr(conn))
	}
	peerMu.Unlock()
	if ps == nil {
		return
	}
	// First, so that a push that waits for room ends before Close waits for it.
	ps.out.close()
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
