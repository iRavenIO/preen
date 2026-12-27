package helper

import (
	"context"
	"slices"
	"sync"
)

// Listener takes connections for an Acceptor until its context ends. The real one
// is the XPC listener (xpc_darwin.go); a build with the preentest tag has an
// in-process pipe in its place (pipe_test_tag.go).
type Listener interface {
	Serve(ctx context.Context) error
}

// PeerConn is one connection of a client. Handle answers one message with one
// reply, or nil when the connection is closed; event is for pushes. Close is
// called when the client goes away.
type PeerConn interface {
	Handle(raw []byte, event func([]byte)) []byte
	Close()
}

// Acceptor makes the connection object of a peer, so that a listener does not
// know which client it serves: *Handler for the app, *MonitorHub for the
// monitor, *FilterHub for the network filter. On an error the PeerConn is nil.
type Acceptor interface {
	Accept(peer Peer) (PeerConn, error)
}

// ListenConfig is what a listener needs.
type ListenConfig struct {
	// Service is the Mach service name (ServiceName, MonitorServiceName or NetworkServiceName).
	Service string
	// Requirement is the code-signing requirement every peer must meet,
	// from AppRequirement, MonitorRequirement or
	// NetworkRequirement. The listener sets it on each peer connection before
	// the connection is resumed, so that no message of a peer that fails it is
	// ever read.
	Requirement string
	// Accept serves the peers that this service lets in.
	Accept Acceptor
}

// inOrder is a PeerConn whose messages are handled one after another, in the
// order they came. The others are handled side by side.
type inOrder interface{ InOrder() }

// jumper is an inOrder connection some of whose messages do not wait.
type jumper interface{ Jumps(raw []byte) bool }

// line puts work in the order in which next was called.
type line struct{ last chan struct{} }

// next gives what to wait for, nil for the first, and what to call at the end.
// The caller guards it.
func (l *line) next() (wait <-chan struct{}, done func()) {
	before, mine := l.last, make(chan struct{})
	l.last = mine
	return before, func() { close(mine) }
}

// turn gives a message its place in the line of its connection. The caller
// guards the line.
func turn(l *line, c PeerConn, raw []byte) (wait <-chan struct{}, done func()) {
	_, ordered := c.(inOrder)
	if j, ok := c.(jumper); !ordered || ok && j.Jumps(raw) {
		return nil, func() {}
	}
	return l.next()
}

// maxUnsent is how much may be on its way to one client. XPC queues what is not
// read, without end, in the memory of root.
const maxUnsent = 8 << 20

// window counts the bytes given to a connection and not yet gone.
type window struct {
	mu     sync.Mutex
	room   *sync.Cond
	used   int
	closed bool
}

func newWindow() *window {
	w := &window{}
	w.room = sync.NewCond(&w.mu)
	return w
}

// take waits until n bytes fit and counts them. It is false once the
// connection ended. A message larger than the window goes alone.
func (w *window) take(n int) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for !w.closed && w.used > 0 && w.used+n > maxUnsent {
		w.room.Wait()
	}
	if w.closed {
		return false
	}
	w.used += n
	return true
}

func (w *window) give(n int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.used = max(w.used-n, 0)
	w.room.Broadcast()
}

// close wakes whoever waits for room.
func (w *window) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	w.room.Broadcast()
}

// maxSilent is how many connections of one user may be open with nothing sent.
// A peer is not checked before its first message, and each one costs root
// memory and a port.
const maxSilent = 64

// silent are those connections, oldest first for each user. The caller guards
// it.
type silent map[uint32][]uintptr

// add takes a new connection and gives the one to end in its place, so that the
// app can always connect.
func (s silent) add(uid uint32, id uintptr) (oldest uintptr, full bool) {
	list := append(s[uid], id)
	if len(list) > maxSilent {
		oldest, full, list = list[0], true, list[1:]
	}
	s[uid] = list
	return oldest, full
}

// remove takes a connection that sent its first message, or ended.
func (s silent) remove(uid uint32, id uintptr) {
	if i := slices.Index(s[uid], id); i >= 0 {
		s[uid] = slices.Delete(s[uid], i, i+1)
	}
	if len(s[uid]) == 0 {
		delete(s, uid)
	}
}
