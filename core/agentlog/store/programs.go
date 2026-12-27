package store

// The programs that ran in the trees of the agents, as core/agentlog/seen saw
// them. A program is one line in the day of its start; it is written again in
// full when it ends or reaches another host, and the last line of an ID counts.
// So the keeping time, the size limit, Clear and the file rights hold for it as
// they do for every line. Two more lines of the same kind hold no program:
// "watch:..." says when programs were watched, and "left:..." how many were not
// kept.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	watcher "github.com/iRavenIO/preen/core/agentlog/seen"
)

const (
	// MaxPrograms is the most programs of one day that are kept.
	MaxPrograms = 100_000
	// connEvery is how often the line of a program is written for new hosts.
	connEvery = 10 * time.Second
	maxHost   = 253

	markWatch = "watch:"
	markLeft  = "left:"
	markFile  = "file:"
	markMon   = "mon:"
)

// programLine is a program in a day file. No field is named as a field of an
// action is, so that no search for a session or an agent finds a program.
type programLine struct {
	Root      string    `json:"root,omitempty"`
	Parent    string    `json:"parent,omitempty"`
	PID       int       `json:"pid,omitempty"`
	Of        string    `json:"of,omitempty"`
	Path      string    `json:"path,omitempty"`
	Folder    string    `json:"folder,omitempty"`
	Args      string    `json:"args,omitempty"`
	SIDs      []string  `json:"sids,omitempty"`
	Start     time.Time `json:"start,omitzero"`
	End       time.Time `json:"end,omitzero"`
	Early     bool      `json:"early,omitempty"`
	Masked    bool      `json:"masked,omitempty"`
	Cut       bool      `json:"cut,omitempty"`
	Hosts     []Host    `json:"hosts,omitempty"`
	MoreHosts int       `json:"more_hosts,omitempty"`
	// Since is of a "watch:" line, Left of a "left:" line.
	Since time.Time `json:"since,omitzero"`
	Left  int       `json:"left,omitempty"`
	// Told says that the monitor named the program, Exit is its exit code.
	Told bool `json:"told,omitempty"`
	Exit *int `json:"exit,omitempty"`
	// File is of a "file:" line; Since and End are of a "mon:" line.
	File *fileLine `json:"file_seen,omitempty"`
}

// Host is one remote end a program was seen to talk to.
type Host struct {
	Host    string    `json:"host,omitempty"`
	Address string    `json:"address"`
	Port    uint16    `json:"port"`
	Proto   string    `json:"proto"`
	First   time.Time `json:"first"`
	Last    time.Time `json:"last"`
}

func isMarker(id string) bool {
	return strings.HasPrefix(id, markWatch) || strings.HasPrefix(id, markLeft) ||
		strings.HasPrefix(id, markFile) || strings.HasPrefix(id, markMon)
}

var hostName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

type programDay struct {
	ids    map[uint64]bool
	left   int
	marked bool
}

type programBook struct {
	mu    sync.Mutex
	known bool
	gen   int64
	nonce string
	days  map[string]*programDay
	// wrote is when each living program was last written, waiting what is held
	// back until then, and names the host names that were known once.
	wrote   map[string]time.Time
	waiting map[string]watcher.Program
	names   map[netip.Addr]string
	// files are the joined file lines, filesOf the number of lines of one
	// agent's tree and day.
	files   map[string]*fileBook
	filesOf map[string]int
}

func (b *programBook) reset() {
	b.known, b.days, b.wrote, b.waiting, b.names, b.files, b.filesOf = false, nil, nil, nil, nil, nil, nil
}

// ForgetPrograms drops what PutPrograms remembers. A caller that starts a new
// watcher, after Clear or after the log was off, calls it.
func (s *Store) ForgetPrograms() {
	s.programs.mu.Lock()
	defer s.programs.mu.Unlock()
	s.programs.reset()
}

// Generation counts the calls of Clear, so that a watch can tell that the log
// was cleared, also by another process.
func (s *Store) Generation() (int64, error) {
	d, err := s.folder(false)
	if errors.Is(err, unix.ENOENT) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer d.Close()
	c, err := d.cleared()
	return c.Gen, err
}

// PutPrograms stores what one tick of a watcher found. names gives the host
// name of an address when one is known, and may be nil. With "keep only
// actions" no arguments are kept. A call whose changes were read before a Clear
// stores nothing.
func (s *Store) PutPrograms(ctx context.Context, ch watcher.Changes, names func(netip.Addr) string) error {
	d, err := s.folder(false)
	if errors.Is(err, unix.ENOENT) {
		return ErrOff
	}
	if err != nil {
		return err
	}
	defer d.Close()
	unlock, err := d.lock(ctx, writeLock, lockWait)
	if err != nil {
		return err
	}
	defer unlock()
	set := d.setting()
	if !set.On {
		return ErrOff
	}
	c, err := d.cleared()
	if err != nil {
		return err
	}
	b := s.programs
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.known && b.gen != c.Gen {
		b.reset()
		return nil
	}
	if !b.known {
		id := make([]byte, 6)
		if _, err := rand.Read(id); err != nil {
			return err
		}
		b.known, b.gen, b.nonce = true, c.Gen, hex.EncodeToString(id)
		b.days, b.wrote = map[string]*programDay{}, map[string]time.Time{}
		b.waiting, b.names = map[string]watcher.Program{}, map[netip.Addr]string{}
		b.files, b.filesOf = map[string]*fileBook{}, map[string]int{}
	}

	now := s.o.Now().UTC()
	oldest := dayStart(dayName(now.AddDate(0, 0, -Days+1)))
	if dropped := d.loadState().Dropped; dropped.After(oldest) {
		oldest = dropped
	}
	out := map[string][]byte{}
	add := func(day, id string, at time.Time, p *programLine) error {
		enc, err := encode(&line{K: lineProgram, At: at.UnixNano(), ID: id, P: p})
		if err != nil {
			return err
		}
		out[day] = append(out[day], enc...)
		return nil
	}
	dayOf := func(name string) (*programDay, error) {
		if v := b.days[name]; v != nil {
			return v, nil
		}
		v := &programDay{ids: map[uint64]bool{}}
		_, _, err := d.scan(ctx, name, 0, func(_ []byte, _ int64, kind byte, _ int64, id []byte) bool {
			if kind == lineProgram[0] && !isMarker(string(id)) {
				v.ids[hashOf(string(id))] = true
			}
			return true
		})
		if err != nil {
			return nil, err
		}
		b.days[name] = v
		return v, nil
	}

	today := dayName(now)
	t, err := dayOf(today)
	if err != nil {
		return err
	}
	if !t.marked {
		if err := add(today, markWatch+b.nonce+":"+today, now, &programLine{Since: now}); err != nil {
			return err
		}
	}
	left := ch.LeftOut

	put := func(g watcher.Program) error {
		at := g.Start.UTC()
		if at.Before(oldest) || at.Before(c.At) {
			// A program that ran before the watch is kept from when it was seen.
			if !g.Early {
				return nil
			}
			at = now
		}
		day, err := dayOf(dayName(at))
		if err != nil {
			return err
		}
		if h := hashOf(g.ID); !day.ids[h] {
			if len(day.ids) >= s.o.maxPrograms {
				left++
				return nil
			}
			day.ids[h] = true
		}
		p := &programLine{Root: g.Root, Parent: g.Parent, PID: g.PID, Of: g.Agent, Path: g.Path, Folder: g.Folder,
			Args: g.Args, SIDs: g.SessionIDs, Start: g.Start.UTC(), End: g.End.UTC(), Early: g.Early,
			Masked: g.Masked, Cut: g.Cut, MoreHosts: g.MoreConns, Told: g.Told, Exit: g.Code}
		if g.End.IsZero() {
			p.End = time.Time{}
		}
		if set.Keep != KeepEverything {
			p.Args, p.Cut = "", false
		}
		if !plainText(g.ID, p.Root, p.Parent, p.Of, p.Path, p.Folder, p.Args) {
			return nil
		}
		for _, v := range g.Conns {
			name := b.names[v.Addr]
			if name == "" && names != nil {
				if n := names(v.Addr); len(n) <= maxHost && hostName.MatchString(n) {
					name = n
					b.names[v.Addr] = n
				}
			}
			p.Hosts = append(p.Hosts, Host{name, v.Addr.String(), v.Port, v.Proto, v.First.UTC(), v.Last.UTC()})
		}
		b.wrote[g.ID] = now
		delete(b.waiting, g.ID)
		return add(dayName(at), g.ID, at, p)
	}
	for _, g := range ch.New {
		if err := put(g); err != nil {
			return err
		}
	}
	for _, g := range ch.Conns {
		b.waiting[g.ID] = g
	}
	for _, g := range ch.Ended {
		if err := put(g); err != nil {
			return err
		}
		delete(b.wrote, g.ID)
		delete(b.waiting, g.ID)
	}
	for id, g := range b.waiting {
		if now.Sub(b.wrote[id]) >= connEvery {
			if err := put(g); err != nil {
				return err
			}
		}
	}
	if !ch.CoveredTo.IsZero() {
		id := markMon + b.nonce + ":" + strconv.FormatInt(ch.CoveredFrom.UnixNano(), 10)
		if ch.CoveredTo.Sub(b.wrote[id]) >= connEvery || b.wrote[id].IsZero() {
			b.wrote[id] = ch.CoveredTo
			if err := add(today, id, now, &programLine{Since: ch.CoveredFrom.UTC(), End: ch.CoveredTo.UTC()}); err != nil {
				return err
			}
		}
	}
	more, err := b.putFiles(ch.Files, now, oldest, c.At, add)
	if err != nil {
		return err
	}
	left += more
	if left > 0 {
		t.left += left
		if err := add(today, markLeft+b.nonce+":"+today, now, &programLine{Left: t.left}); err != nil {
			return err
		}
	}
	if len(out) == 0 {
		return nil
	}

	segs, err := d.segments()
	if err != nil {
		return err
	}
	var total, size int64
	for _, g := range segs {
		total += g.size
	}
	for _, v := range out {
		size += int64(len(v))
	}
	switch {
	case total >= s.limit(set.Keep):
		// What was not written is forgotten, so that it is not taken as kept.
		b.reset()
		return ErrFull
	case !s.room(d, size):
		b.reset()
		return ErrNoRoom
	}
	for name, lines := range out {
		if err := d.appendLines(name, lines); err != nil {
			b.reset()
			return err
		}
	}
	t.marked = true
	return nil
}

func decodeProgram(b []byte) (*programLine, bool) {
	var l line
	if json.Unmarshal(b, &l) != nil || l.P == nil {
		return nil, false
	}
	return l.P, true
}
