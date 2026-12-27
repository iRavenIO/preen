//go:build preentest

package helper

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// The in-process pipe that stands in for XPC in a test build. A peer is dialled
// with a PeerSpec; the pipe plays the part of the system as XPC does: any local
// process may connect, a peer that does not meet the requirement gets its
// messages dropped (no reply, nothing reaches the handler), and the handler
// makes its connection object only when the first message of a peer that meets
// the requirement arrives. A peer that connects and sends nothing, or fails the
// requirement, holds the helper for no time.

var (
	pipeMu    sync.Mutex
	pipes     = map[string]*pipeListener{}
	ownTeam   = func() (string, error) { return "", errors.New("helper: no team in a test build") }
	ownTeamMu sync.Mutex
)

// SetOwnTeamForTest sets what OwnTeam answers. It exists only in test builds.
func SetOwnTeamForTest(team string, err error) (restore func()) {
	ownTeamMu.Lock()
	prev := ownTeam
	ownTeam = func() (string, error) { return team, err }
	ownTeamMu.Unlock()
	return func() { ownTeamMu.Lock(); ownTeam = prev; ownTeamMu.Unlock() }
}

// OwnTeam answers what SetOwnTeamForTest set.
func OwnTeam() (string, error) {
	ownTeamMu.Lock()
	f := ownTeam
	ownTeamMu.Unlock()
	return f()
}

// CheckRequirement stands for the parse of the requirement string: the pipe
// accepts any text that is not empty.
func CheckRequirement(req string) error {
	if req == "" {
		return errors.New("helper: the code-signing requirement does not parse (empty)")
	}
	return nil
}

// ErrDropped is what a call on a connection the system dropped returns: no
// reply, as XPC does for a peer that fails the requirement.
var ErrDropped = errors.New("helper: the connection was dropped, no reply")

type pipeListener struct {
	cfg  ListenConfig
	mu   sync.Mutex
	open bool
}

// NewListener makes the in-process listener and registers it under its service
// name.
func NewListener(cfg ListenConfig) (Listener, error) {
	if cfg.Accept == nil || cfg.Service == "" || cfg.Requirement == "" {
		return nil, errors.New("helper: a listener needs an acceptor, a service name and a requirement")
	}
	return &pipeListener{cfg: cfg}, nil
}

func (l *pipeListener) Serve(ctx context.Context) error {
	pipeMu.Lock()
	if _, taken := pipes[l.cfg.Service]; taken {
		pipeMu.Unlock()
		return fmt.Errorf("helper: %s is already served", l.cfg.Service)
	}
	pipes[l.cfg.Service] = l
	pipeMu.Unlock()
	l.mu.Lock()
	l.open = true
	l.mu.Unlock()
	<-ctx.Done()
	pipeMu.Lock()
	delete(pipes, l.cfg.Service)
	pipeMu.Unlock()
	l.mu.Lock()
	l.open = false
	l.mu.Unlock()
	return nil
}

// PeerSpec is a client that dials the pipe.
type PeerSpec struct {
	UID uint32
	// Meets is the requirement string the client's signature meets. The pipe
	// accepts the client only when it equals the listener's requirement.
	Meets string
}

// Client is the client end of one pipe connection.
type Client struct {
	accept  Acceptor
	uid     uint32
	dropped bool
	wg      sync.WaitGroup

	mu     sync.Mutex
	conn   PeerConn
	closed bool
	// line orders the messages of a connection that asks for it, as XPC's side
	// does.
	line line
}

// connect makes the connection object at the first message.
func (c *Client) connect() (PeerConn, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, ErrDropped
	}
	if c.conn == nil {
		conn, err := c.accept.Accept(Peer{UID: c.uid, Trusted: true})
		if err != nil {
			return nil, err
		}
		c.conn = conn
	}
	return c.conn, nil
}

// Dial connects to the service. A peer that does not meet the requirement
// connects too, and every call of its Client is ErrDropped.
func Dial(service string, spec PeerSpec) (*Client, error) {
	pipeMu.Lock()
	l := pipes[service]
	pipeMu.Unlock()
	if l == nil {
		return nil, fmt.Errorf("helper: nobody serves %s", service)
	}
	if spec.Meets != l.cfg.Requirement {
		return &Client{dropped: true}, nil
	}
	return &Client{accept: l.cfg.Accept, uid: spec.UID}, nil
}

// Call is one request in flight.
type Call struct {
	done   chan struct{}
	mu     sync.Mutex
	events [][]byte
	reply  []byte
}

// Go sends a message and returns at once. Use Wait for the reply.
func (c *Client) Go(raw []byte) *Call {
	call := &Call{done: make(chan struct{})}
	if c.dropped {
		close(call.done)
		return call
	}
	conn, err := c.connect()
	if err != nil {
		close(call.done)
		return call
	}
	c.wg.Add(1)
	c.mu.Lock()
	wait, done := turn(&c.line, conn, raw)
	c.mu.Unlock()
	go func() {
		defer c.wg.Done()
		defer done()
		if wait != nil {
			<-wait
		}
		call.reply = conn.Handle(raw, func(b []byte) {
			call.mu.Lock()
			call.events = append(call.events, append([]byte(nil), b...))
			call.mu.Unlock()
		})
		close(call.done)
	}()
	return call
}

// Wait waits for the reply and returns it with the events that came before it.
// A dropped connection, or one that closed, gives ErrDropped.
func (call *Call) Wait() (reply []byte, events [][]byte, err error) {
	<-call.done
	call.mu.Lock()
	defer call.mu.Unlock()
	if call.reply == nil {
		return nil, call.events, ErrDropped
	}
	return call.reply, call.events, nil
}

// Call sends a message and waits for the reply.
func (c *Client) Call(raw []byte) ([]byte, [][]byte, error) { return c.Go(raw).Wait() }

// Close drops the connection, as a client that goes away does, and waits for
// the requests of it to return.
func (c *Client) Close() {
	c.mu.Lock()
	c.closed = true
	conn := c.conn
	c.mu.Unlock()
	if conn != nil {
		conn.Close()
		c.wg.Wait()
	}
}
