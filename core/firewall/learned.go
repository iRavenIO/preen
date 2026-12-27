package firewall

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"
)

const (
	// learnedMaxFile is the largest file of learned addresses Begin reads.
	learnedMaxFile = 8 << 20
	// learnedMaxAge is how long an address is kept after it was last seen.
	learnedMaxAge = 30 * 24 * time.Hour
	// learnedPerName is the most addresses one name keeps.
	learnedPerName = 256
	// learnedMaxAddrs is the most addresses the file keeps.
	learnedMaxAddrs = 50000
	// learnedTouch is how old the time of an address must be before a new
	// sighting moves it: the file is not written again for every refresh.
	learnedTouch = time.Hour
)

type learnedAddr struct {
	A string `json:"a"`
	T int64  `json:"t"`
}

type learnedName struct {
	Name       string        `json:"name"`
	Subdomains bool          `json:"subdomains"`
	Addrs      []learnedAddr `json:"addrs"`
}

type learnedFile struct {
	Version int           `json:"version"`
	Names   []learnedName `json:"names"`
}

type learnedKey struct {
	name       string
	subdomains bool
}

type learnedEntry struct {
	addrs map[netip.Addr]int64 // address to the second it was last seen
	asked uint64               // the order it was asked in since Begin; 0 when not asked
}

// Learned keeps the addresses seen for the names the rules ask for, in a root
// file. It is not safe for concurrent use: the service calls it under its lock.
type Learned struct {
	Path string
	// Now is the clock; time.Now when nil.
	Now func() time.Time

	entries map[learnedKey]*learnedEntry
	// loaded is the file as Begin read it, or the empty set when there was no
	// file. nil when the file failed a check: Flush then replaces it.
	loaded []byte
	seq    uint64
	// askedTotal is the number of addresses held by the entries asked since
	// Begin.
	askedTotal int
	// unreadable is set when the file exists but the system refused to open or
	// read it (not when its content fails a check). Flush then writes nothing:
	// a file that could not be read is never replaced.
	unreadable bool
}

func (l *Learned) now() time.Time {
	if l.Now == nil {
		return time.Now()
	}
	return l.Now()
}

// Begin loads the file. A missing file is an empty set. A file that fails a
// check is an error: Begin returns it and holds an empty set, and Flush will
// then replace the file, unless the system refused to read it (permission,
// input error): that file is left as it is. Learned addresses are derived
// data: they may be dropped, and are never trusted when they fail a check.
func (l *Learned) Begin() error {
	l.entries = map[learnedKey]*learnedEntry{}
	l.seq = 0
	l.askedTotal = 0
	l.loaded = nil
	l.unreadable = false
	b, err := l.read()
	if err != nil {
		l.entries = map[learnedKey]*learnedEntry{}
		l.unreadable = errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EIO)
		return err
	}
	if b == nil {
		l.loaded = encodeLearned(learnedFile{Version: 1, Names: []learnedName{}})
		return nil
	}
	if err := l.parse(b); err != nil {
		l.entries = map[learnedKey]*learnedEntry{}
		return err
	}
	l.loaded = b
	return nil
}

// read gives the bytes of the file, nil when there is none, with the checks of
// the store's Load: no link, a regular file, at most 8 MiB, and as root owned by
// root and closed to writes by the group and others.
func (l *Learned) read() ([]byte, error) {
	f, err := os.OpenFile(l.Path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("firewall: cannot open the learned addresses: %w", err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("firewall: cannot read the learned addresses: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return nil, refuse("the learned addresses are not a regular file")
	}
	if fi.Size() > learnedMaxFile {
		return nil, refuse("the learned addresses are larger than 8 MiB")
	}
	if isRoot() {
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != 0 || fi.Mode().Perm()&0o022 != 0 {
			return nil, refuse("the learned addresses are not owned by root or others can write them")
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, learnedMaxFile+1))
	if err != nil {
		return nil, fmt.Errorf("firewall: cannot read the learned addresses: %w", err)
	}
	if len(b) > learnedMaxFile {
		return nil, refuse("the learned addresses are larger than 8 MiB")
	}
	if b == nil {
		b = []byte{}
	}
	return b, nil
}

// parse checks the whole file and fills the entries. Any fault refuses the
// whole file. Addresses older than 30 days are dropped; a time in the future
// counts as now.
func (l *Learned) parse(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var f learnedFile
	if err := dec.Decode(&f); err != nil {
		return fmt.Errorf("firewall: the learned addresses are not valid: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return refuse("the learned addresses have data after their end")
	}
	if f.Version != 1 {
		return refuse("the learned addresses version is not 1")
	}
	now := l.now().Unix()
	total := 0
	for _, n := range f.Names {
		if h, ok := canonicalHost(n.Name); !ok || h != n.Name {
			return refuse("the learned addresses hold a name that is not valid")
		}
		k := learnedKey{n.Name, n.Subdomains}
		if l.entries[k] != nil {
			return refuse("the learned addresses hold a name twice")
		}
		if len(n.Addrs) > learnedPerName {
			return refuse("the learned addresses hold too many addresses for a name")
		}
		total += len(n.Addrs)
		if total > learnedMaxAddrs {
			return refuse("the learned addresses hold too many addresses")
		}
		e := &learnedEntry{addrs: make(map[netip.Addr]int64, len(n.Addrs))}
		for _, la := range n.Addrs {
			a, err := netip.ParseAddr(la.A)
			if err != nil || a.Zone() != "" || a.Unmap() != a || a.String() != la.A {
				return refuse("the learned addresses hold an address that is not valid")
			}
			if la.T <= 0 {
				return refuse("the learned addresses hold a time that is not valid")
			}
			if _, dup := e.addrs[a]; dup {
				return refuse("the learned addresses hold an address twice")
			}
			e.addrs[a] = min(la.T, now)
		}
		l.entries[k] = e
		l.expire(e, now)
	}
	return nil
}

// expire drops the addresses of e last seen 30 days or more ago.
func (l *Learned) expire(e *learnedEntry, now int64) {
	limit := now - int64(learnedMaxAge/time.Second)
	for a, t := range e.addrs {
		if t <= limit {
			delete(e.addrs, a)
		}
	}
}

// dropOldest drops the oldest addresses of e until it holds at most n.
func dropOldest(e *learnedEntry, n int) {
	if n < 0 {
		n = 0
	}
	if len(e.addrs) <= n {
		return
	}
	all := make([]netip.Addr, 0, len(e.addrs))
	for a := range e.addrs {
		all = append(all, a)
	}
	sort.Slice(all, func(i, j int) bool {
		ti, tj := e.addrs[all[i]], e.addrs[all[j]]
		if ti != tj {
			return ti < tj
		}
		return all[i].Less(all[j])
	})
	for _, a := range all[:len(all)-n] {
		delete(e.addrs, a)
	}
}

// Resolve adds live to the entry of (name, subdomains) with the time now,
// marks the entry asked, and returns its addresses, sorted. An address older
// than 30 days is dropped. An entry keeps at most 256 addresses (the oldest go
// first), and the entries asked keep at most 50,000 together: an entry asked
// later gets only the room the earlier ones left. A name that is not in
// canonical form gives nothing and is not kept.
func (l *Learned) Resolve(name string, subdomains bool, live []netip.Addr) []netip.Addr {
	if h, ok := canonicalHost(name); !ok || h != name {
		return nil
	}
	if l.entries == nil {
		l.entries = map[learnedKey]*learnedEntry{}
	}
	now := l.now().Unix()
	k := learnedKey{name, subdomains}
	e := l.entries[k]
	if e == nil {
		e = &learnedEntry{addrs: map[netip.Addr]int64{}}
		l.entries[k] = e
	}
	before := 0
	if e.asked == 0 {
		l.seq++
		e.asked = l.seq
	} else {
		before = len(e.addrs)
	}
	for _, a := range live {
		if !a.IsValid() {
			continue
		}
		a = a.Unmap().WithZone("")
		if t, ok := e.addrs[a]; !ok || now-t >= int64(learnedTouch/time.Second) {
			e.addrs[a] = now
		}
	}
	l.expire(e, now)
	dropOldest(e, learnedPerName)
	dropOldest(e, learnedMaxAddrs-(l.askedTotal-before))
	l.askedTotal += len(e.addrs) - before
	out := make([]netip.Addr, 0, len(e.addrs))
	for a := range e.addrs {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Less(out[j]) })
	return out
}

// Names gives the names of the entries of this kind (with or without their
// subdomains) that hold an address. Resolve gives nothing new for any other
// name unless live addresses are added.
func (l *Learned) Names(subdomains bool) []string {
	var out []string
	for k, e := range l.entries {
		if k.subdomains == subdomains && len(e.addrs) > 0 {
			out = append(out, k.name)
		}
	}
	return out
}

// encodeLearned gives the one form the file is written in.
func encodeLearned(f learnedFile) []byte {
	b, _ := json.Marshal(f)
	return append(b, '\n')
}

// content gives the file of the entries asked since Begin that hold an
// address, sorted by name, subdomains and address.
func (l *Learned) content() []byte {
	f := learnedFile{Version: 1, Names: []learnedName{}}
	for k, e := range l.entries {
		if e.asked == 0 || len(e.addrs) == 0 {
			continue
		}
		n := learnedName{Name: k.name, Subdomains: k.subdomains, Addrs: make([]learnedAddr, 0, len(e.addrs))}
		all := make([]netip.Addr, 0, len(e.addrs))
		for a := range e.addrs {
			all = append(all, a)
		}
		sort.Slice(all, func(i, j int) bool { return all[i].Less(all[j]) })
		for _, a := range all {
			n.Addrs = append(n.Addrs, learnedAddr{A: a.String(), T: e.addrs[a]})
		}
		f.Names = append(f.Names, n)
	}
	sort.Slice(f.Names, func(i, j int) bool {
		if f.Names[i].Name != f.Names[j].Name {
			return f.Names[i].Name < f.Names[j].Name
		}
		return !f.Names[i].Subdomains && f.Names[j].Subdomains
	})
	return encodeLearned(f)
}

// Flush drops every entry not asked since Begin (a removed rule forgets its
// addresses) and writes the file when its content changed: a new 0600 file
// next to it, flushed to disk, then renamed into place. It makes the firewall
// folder (0700) when it is missing, under the folder check.
func (l *Learned) Flush() (changed bool, err error) {
	for k, e := range l.entries {
		if e.asked == 0 {
			delete(l.entries, k)
		}
	}
	if l.unreadable {
		return false, nil
	}
	b := l.content()
	if l.loaded != nil && bytes.Equal(b, l.loaded) {
		return false, nil
	}
	if err := ensureFolder(l.Path, 0o700); err != nil {
		return false, fmt.Errorf("firewall: cannot write the learned addresses: %w", err)
	}
	if err := writeLearned(l.Path, b); err != nil {
		return false, err
	}
	l.loaded = b
	return true, nil
}

// writeLearned writes b to path as the store's Save writes the rule file.
func writeLearned(path string, b []byte) error {
	dir := filepath.Dir(path)
	tmp := filepath.Join(dir, "."+filepath.Base(path)+"."+NewID()+".tmp")
	fail := func(err error) error { return fmt.Errorf("firewall: cannot write the learned addresses: %w", err) }
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return fail(err)
	}
	done := false
	defer func() {
		if !done {
			f.Close()
			os.Remove(tmp)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		return fail(err)
	}
	if _, err := f.Write(b); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		done = true
		return fail(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		done = true
		return fail(err)
	}
	done = true
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}
