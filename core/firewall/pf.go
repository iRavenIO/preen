package firewall

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/datafile"
)

// The pf engine. It writes the rule set to files in a folder only root can
// write and hands pfctl their names, or the text on standard input when a file
// cannot be written. Every argument list is built here from constants and from
// a file name this package made.

// Anchor is the pf anchor that holds Preen's rules. The stock /etc/pf.conf
// already loads every anchor under com.apple.
const Anchor = "com.apple/250.Preen"

// The files Apply writes in PF.Dir.
const (
	anchorFile = "anchor.conf"
	tokenFile  = "token"
	// clearFailedFile is the marker of a Clear that failed. It stays until a
	// Clear works, so a restart of the helper does not forget it.
	clearFailedFile = "clear-failed"
	outsideFile     = "turned-off-outside"
	tableExt        = ".table"
)

// maxAnchorLines is the most lines the anchor text may have.
// MaxRules port rules make fewer than 8,200.
const maxAnchorLines = 10000

// maxDetail is the most bytes of pfctl's error text an error carries.
const maxDetail = 200

// maxTokenFile is the largest token file State reads.
const maxTokenFile = 64

// Runner runs /sbin/pfctl with one of the fixed argument lists of this file.
// Exit 0 is success. An error means pfctl did not run to its end.
type Runner interface {
	Run(ctx context.Context, args []string) (stdout, stderr string, exit int, err error)
}

// InputRunner is a Runner that can also give pfctl a text on its standard
// input, for a load whose file cannot be written.
type InputRunner interface {
	RunInput(ctx context.Context, args []string, input []byte) (stdout, stderr string, exit int, err error)
}

// pfHeld is what a folder that cannot be written does not say: a token not yet
// written down, a token given back whose file is still there, and rules loaded
// without their file. By folder, for as long as the process runs.
type pfHeld struct {
	token, boot, released string
	loaded                bool
	// outside says that somebody else turned pf off; asked is when pf was last
	// asked whether it is on.
	outside bool
	asked   time.Time
	// replaced and lost are what verify found last.
	replaced, lost bool
}

var (
	heldMu sync.Mutex
	heldBy = map[string]pfHeld{}
)

func (p PF) held() pfHeld {
	heldMu.Lock()
	defer heldMu.Unlock()
	return heldBy[p.Dir]
}

func (p PF) hold(change func(*pfHeld)) {
	heldMu.Lock()
	defer heldMu.Unlock()
	h := heldBy[p.Dir]
	change(&h)
	heldBy[p.Dir] = h
}

// writePF is PF.write. A variable so that a test can fill the disk.
var writePF = PF.write

// stored says that Dir/name holds b: it did already, or it was written now.
func (p PF) stored(name string, b []byte) (bool, error) {
	path := filepath.Join(p.Dir, name)
	if fi, err := os.Lstat(path); err == nil && fi.Mode().IsRegular() && fi.Size() == int64(len(b)) && ownFile(fi) {
		if f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0); err == nil {
			have, err := io.ReadAll(io.LimitReader(f, int64(len(b))+1))
			f.Close()
			if err == nil && bytes.Equal(have, b) {
				return true, nil
			}
		}
	}
	if err := writePF(p, name, b); err != nil {
		return false, err
	}
	return true, nil
}

// ownFile says, as root, that only root can write the file.
func ownFile(fi os.FileInfo) bool {
	if !isRoot() {
		return true
	}
	sys, ok := fi.Sys().(*syscall.Stat_t)
	return ok && sys.Uid == 0 && fi.Mode().Perm()&0o022 == 0
}

// load hands pfctl the file Dir/name, or the text itself when the file cannot
// be written.
func (p PF) load(ctx context.Context, name string, b []byte, args func(path string) []string, what string) error {
	ok, werr := p.stored(name, b)
	if ok {
		return p.run(ctx, args(filepath.Join(p.Dir, name)), what)
	}
	in, can := p.Runner.(InputRunner)
	if !can {
		return werr
	}
	stdout, stderr, exit, err := in.RunInput(ctx, args("-"), append([]byte{}, b...))
	_, _, err = result(stdout, stderr, exit, err, what)
	return err
}

// Persist writes down a token that is held in memory only. Nothing otherwise.
func (p PF) Persist() {
	h := p.held()
	if h.token == "" || p.checkDir(true) != nil {
		return
	}
	if writePF(p, tokenFile, []byte(h.token+" "+h.boot+"\n")) == nil {
		p.hold(func(h *pfHeld) { h.token, h.boot, h.released = "", "", "" })
	}
}

// PF loads Preen's rule set into pf.
type PF struct {
	Runner Runner
	// Dir is a folder only root can write; the helper passes
	// "/Library/Application Support/Preen/firewall".
	Dir string
}

// bootID names this start of the Mac by the kernel's id of the boot, which
// does not move when the clock is set. pf forgets every enable reference at a
// restart, so a token counts only with the boot it was given in.
var bootID = func() (string, error) {
	id, err := unix.Sysctl("kern.bootsessionuuid")
	if err != nil || !validBoot(id) {
		return "", fmt.Errorf("the id of this start of the Mac could not be read: %v", err)
	}
	return id, nil
}

// PFState is what the files of PF.Dir say. Token "" means Preen holds no
// enable reference of pf: there is no token file, or its token is from
// before the last restart.
type PFState struct {
	Loaded bool
	Token  string
}

// tableNames are the tables Apply loads, in the order it loads them.
var tableNames = []string{TableOut, TableIn}

// The argument lists. They are the only ones this package builds.
func tableArgs(path, table string) []string {
	return []string{"-a", Anchor, "-t", table, "-T", "replace", "-f", path}
}

func anchorArgs(path string) []string { return []string{"-a", Anchor, "-f", path} }

func enableArgs() []string { return []string{"-E"} }

func infoArgs() []string { return []string{"-s", "info"} }

func flushArgs() []string { return []string{"-a", Anchor, "-F", "all"} }

func releaseArgs(token string) []string { return []string{"-X", token} }

func mainRulesArgs() []string { return []string{"-s", "rules"} }

func anchorRulesArgs() []string { return []string{"-a", Anchor, "-s", "rules"} }

// verify asks whether pf still evaluates Preen's anchor and whether the anchor
// holds the rules. A read that fails says nothing and changes nothing.
func (p PF) verify(ctx context.Context) {
	const what = "the rules of pf could not be read"
	main, _, err := p.runOut(ctx, mainRulesArgs(), what)
	if err != nil {
		return
	}
	replaced := true
	for _, l := range strings.Split(main, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), `anchor "com.apple/*"`) {
			replaced = false
		}
	}
	p.hold(func(h *pfHeld) { h.replaced = replaced })
	own, _, err := p.runOut(ctx, anchorRulesArgs(), what)
	if err != nil {
		return
	}
	p.hold(func(h *pfHeld) { h.lost = !strings.Contains(own, "<"+TableOut+">") })
}

// Replaced says that the main rules of pf no longer lead to Preen's anchor.
func (p PF) Replaced() bool { return p.held().replaced }

// Lost says that Preen's anchor does not hold its rules.
func (p PF) Lost() bool { return p.held().lost }

// Apply loads the tables and the anchor, and turns pf on when Preen holds no
// enable reference yet, or pf says it is off although a token is written down.
// An Output with no anchor (the firewall is off) clears. The first failure
// stops it; nothing is run when a check of the content, the folder or the
// token file fails.
func (p PF) Apply(ctx context.Context, out Output) error {
	if out.Anchor == "" {
		return p.Clear(ctx)
	}
	tables, err := checkedTables(out.Tables)
	if err != nil {
		return err
	}
	if err := checkAnchor(out.Anchor); err != nil {
		return err
	}
	// A folder that cannot be made on a full or read-only disk does not stop the
	// load; one that fails its checks does.
	if err := p.checkDir(true); err != nil && !diskRefused(err) {
		return err
	}
	st, err := p.usableState()
	if err != nil {
		return err
	}
	for _, name := range tableNames {
		if err := p.load(ctx, name+tableExt, []byte(tables[name]), func(path string) []string { return tableArgs(path, name) },
			"the block table could not be loaded"); err != nil {
			return err
		}
	}
	if err := p.load(ctx, anchorFile, []byte(out.Anchor), anchorArgs, "the rules could not be loaded; the earlier rules still apply"); err != nil {
		return err
	}
	ran := p.held().loaded
	p.hold(func(h *pfHeld) { h.loaded = true })
	// Somebody else turned pf off: the rules are loaded, and pf stays off until
	// the person turns the firewall on.
	if p.Outside() {
		return nil
	}
	if st.Token != "" {
		on, off := p.ask(ctx)
		if on {
			p.verify(ctx)
			return nil
		}
		// With no answer the token stays, so that Turn Off still gives it back.
		if !off {
			return errors.New("pf did not say whether it is on")
		}
		// Seen while this process was at work: not at a start, so it was
		// turned off by hand.
		if ran {
			p.markOutside()
			return nil
		}
		// The token in the file does not hold pf: it was given back and the file
		// stayed, or pf was turned off. It is not believed again.
		p.hold(func(h *pfHeld) { h.token, h.boot, h.released = "", "", st.Token })
		_ = removeFile(filepath.Join(p.Dir, tokenFile))
	}
	boot, err := bootID()
	if err != nil {
		return err
	}
	// The token is read even when the run ended in an error: pfctl may have
	// taken the reference before it was stopped.
	stdout, stderr, runErr := p.runOut(ctx, enableArgs(), "pf could not be turned on")
	tok, ok := parseToken(stderr)
	if !ok {
		tok, ok = parseToken(stdout)
	}
	if !ok {
		if runErr != nil {
			return runErr
		}
		return errors.New("pf was turned on but gave no token")
	}
	p.hold(func(h *pfHeld) { h.released, h.asked = "", pfClock() }) // a new reference, whatever its digits
	if err := writePF(p, tokenFile, []byte(tok+" "+boot+"\n")); err != nil {
		// pf stays on: the reference is held in memory and written later.
		p.hold(func(h *pfHeld) { h.token, h.boot = tok, boot })
	}
	if runErr == nil {
		p.verify(ctx)
	}
	return runErr
}

// askAfter is how old an answer of pf may be before a view asks again.
const askAfter = time.Minute

var pfClock = time.Now

// ask asks pf itself whether it is on. on and off are what it said; both are
// false when it gave no answer.
func (p PF) ask(ctx context.Context) (on, off bool) {
	out, _, err := p.runOut(ctx, infoArgs(), "the state of pf could not be read")
	p.hold(func(h *pfHeld) { h.asked = pfClock() })
	if err != nil {
		return false, false
	}
	return strings.Contains(out, "Status: Enabled"), strings.Contains(out, "Status: Disabled")
}

// Check asks pf when Preen holds an enable reference and the last answer is at
// least maxAge old. A pf that says it is off was turned off by somebody else.
func (p PF) Check(ctx context.Context, maxAge time.Duration) {
	if p.Runner == nil || pfClock().Sub(p.held().asked) < maxAge {
		return
	}
	if st, err := p.State(); err != nil || st.Token == "" {
		return
	}
	switch on, off := p.ask(ctx); {
	case off:
		p.markOutside()
	case on:
		p.verify(ctx)
	}
}

// markOutside drops the reference, which is gone with pf, and writes down the
// boot in which pf was turned off, so that a helper that starts again does not
// turn it on by itself.
func (p PF) markOutside() {
	st, _ := p.State()
	p.hold(func(h *pfHeld) { h.outside, h.token, h.boot, h.released = true, "", "", st.Token })
	_ = removeFile(filepath.Join(p.Dir, tokenFile))
	if boot, err := bootID(); err == nil {
		_ = writePF(p, outsideFile, []byte(boot+"\n"))
	}
}

// Outside says whether pf was turned off by somebody else since this start of
// the Mac, and the person has not turned the firewall on again.
func (p PF) Outside() bool {
	if p.held().outside {
		return true
	}
	path := filepath.Join(p.Dir, outsideFile)
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || !ownFile(fi) || fi.Size() > maxTokenFile {
		return false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	boot, err := bootID()
	return err == nil && string(b) == boot+"\n"
}

// ForgetOutside is the person's Turn On or Turn Off: pf may be turned on again.
func (p PF) ForgetOutside() {
	p.hold(func(h *pfHeld) { h.outside, h.loaded = false, false })
	_ = removeFile(filepath.Join(p.Dir, outsideFile))
}

// Clear flushes the anchor and releases the enable reference Preen holds. The
// token file is removed only when pf took the release. Then the files Apply
// wrote are removed.
//
// A Clear that fails leaves a marker in Dir, and the marker is removed only
// after a Clear worked. ClearPending says whether it is there, so that a
// helper that restarts knows pf may still hold Preen's rules.
func (p PF) Clear(ctx context.Context) error {
	if err := p.clear(ctx); err != nil {
		if merr := p.markClearFailed(); merr != nil {
			return fmt.Errorf("%w; %v", err, merr)
		}
		return err
	}
	return removeFile(filepath.Join(p.Dir, clearFailedFile))
}

// ClearPending says whether a Clear failed and no Clear has worked since.
func (p PF) ClearPending() bool {
	if p.Dir == "" || !filepath.IsAbs(p.Dir) {
		return false
	}
	fi, err := os.Lstat(filepath.Join(p.Dir, clearFailedFile))
	return err == nil && fi.Mode().IsRegular()
}

// markClearFailed writes the marker: a small file, mode 0600, in Dir.
func (p PF) markClearFailed() error {
	if err := p.checkDir(true); err != nil {
		return err
	}
	return p.write(clearFailedFile, []byte("a Clear failed\n"))
}

func (p PF) clear(ctx context.Context) error {
	if err := p.checkDir(false); err != nil {
		return err
	}
	if err := p.run(ctx, flushArgs(), "the rules could not be removed"); err != nil {
		return err
	}
	st, err := p.usableState()
	if err != nil {
		return err
	}
	if st.Token != "" {
		if err := p.run(ctx, releaseArgs(st.Token), "pf could not be given back"); err != nil {
			return err
		}
	}
	// pf holds nothing of Preen's now, whatever the files still say.
	token := st.Token
	p.hold(func(h *pfHeld) { *h = pfHeld{released: token} })
	for _, name := range []string{outsideFile, tokenFile, TableOut + tableExt, TableIn + tableExt, anchorFile} {
		if err := removeFile(filepath.Join(p.Dir, name)); err != nil && !diskRefused(err) {
			return err
		}
	}
	return nil
}

// State reads the files of Dir. It runs nothing. Loaded says that Apply wrote
// an anchor that Clear has not removed. A token file that is not 1 to 20
// decimal digits, a space and the boot it was given in is an error. A token
// of an earlier boot is not held any more: Token stays "" and it is never
// given to pfctl.
func (p PF) State() (PFState, error) {
	st, err := p.fileState()
	h := p.held()
	if h.released != "" && st.Token == h.released {
		st.Token, st.Loaded = "", false
	}
	if h.loaded {
		st.Loaded = true
	}
	if h.token != "" {
		if now, berr := bootID(); berr == nil && h.boot == now {
			st.Token, err = h.token, nil
		}
	}
	return st, err
}

// errBadToken is a token file of the right owner that holds no token.
var errBadToken = errors.New("the pf token file does not hold a token; it was not used")

// usableState is State for Apply and Clear: a token file that holds no token is
// removed and counts as none. A link or another owner stays refused.
func (p PF) usableState() (PFState, error) {
	st, err := p.State()
	if !errors.Is(err, errBadToken) {
		return st, err
	}
	st.Token = ""
	return st, removeFile(filepath.Join(p.Dir, tokenFile))
}

// fileState is State as the files of Dir alone say it.
func (p PF) fileState() (PFState, error) {
	var st PFState
	if fi, err := os.Lstat(filepath.Join(p.Dir, anchorFile)); err == nil && fi.Mode().IsRegular() {
		st.Loaded = true
	}
	path := filepath.Join(p.Dir, tokenFile)
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, fmt.Errorf("the pf token file could not be read: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return st, errors.New("the pf token file is not a regular file")
	}
	if isRoot() {
		if sys, ok := fi.Sys().(*syscall.Stat_t); !ok || sys.Uid != 0 || fi.Mode().Perm()&0o022 != 0 {
			return st, errors.New("the pf token file is not owned by root or can be written by others")
		}
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return st, fmt.Errorf("the pf token file could not be read: %w", err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxTokenFile+1))
	if err != nil {
		return st, fmt.Errorf("the pf token file could not be read: %w", err)
	}
	tok, boot, ok := strings.Cut(strings.TrimSuffix(string(b), "\n"), " ")
	if len(b) > maxTokenFile || !ok || !validToken(tok) || !validBoot(boot) {
		return st, errBadToken
	}
	now, err := bootID()
	if err != nil {
		return st, err
	}
	if boot == now {
		st.Token = tok
	}
	return st, nil
}

// validToken says whether s is 1 to 20 decimal digits.
func validToken(s string) bool {
	if len(s) < 1 || len(s) > 20 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// validBoot says whether s can name a boot: an id, or the seconds an older
// Preen wrote, which match no id and so count as another boot.
func validBoot(s string) bool {
	return len(s) >= 1 && len(s) <= 40 && s[0] != '-' && strings.Trim(s, "0123456789abcdefABCDEF-") == ""
}

// parseToken finds the digits after "Token : " in pfctl's output.
func parseToken(s string) (string, bool) {
	const mark = "Token : "
	for _, line := range strings.Split(s, "\n") {
		i := strings.Index(line, mark)
		if i < 0 {
			continue
		}
		rest := line[i+len(mark):]
		n := 0
		for n < len(rest) && rest[n] >= '0' && rest[n] <= '9' {
			n++
		}
		if tok := rest[:n]; validToken(tok) && (n == len(rest) || strings.TrimSpace(rest[n:]) == "") {
			return tok, true
		}
	}
	return "", false
}

// checkedTables checks every entry again and gives the text of each table,
// one entry per line. An unknown table or a bad entry refuses the whole set.
func checkedTables(in map[string][]string) (map[string]string, error) {
	out := map[string]string{}
	for name := range in {
		if name != TableOut && name != TableIn {
			return nil, fmt.Errorf("the rule set names an unknown table %q", clean(name))
		}
	}
	for _, name := range tableNames {
		var sb strings.Builder
		for _, e := range in[name] {
			if !validEntry(e) {
				return nil, fmt.Errorf("the rule set holds a bad table entry %q; nothing was loaded", clean(e))
			}
			sb.WriteString(e)
			sb.WriteByte('\n')
		}
		out[name] = sb.String()
	}
	return out, nil
}

// validEntry accepts an address or a range, with an optional "!" before it.
func validEntry(e string) bool {
	e = strings.TrimPrefix(e, "!")
	if e == "" || strings.ContainsAny(e, "% \t") {
		return false
	}
	if _, err := netip.ParsePrefix(e); err == nil {
		return true
	}
	_, err := netip.ParseAddr(e)
	return err == nil
}

// checkAnchor refuses an anchor text with a pass line, a byte outside
// printable ASCII and newline, or more than maxAnchorLines lines.
func checkAnchor(s string) error {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c != '\n' && (c < 0x20 || c > 0x7e) {
			return errors.New("the rule set holds a character pf is not given; nothing was loaded")
		}
	}
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	if len(lines) > maxAnchorLines {
		return fmt.Errorf("the rule set has more than %d lines; nothing was loaded", maxAnchorLines)
	}
	for _, l := range lines {
		if strings.HasPrefix(strings.TrimLeft(l, " "), "pass") {
			return errors.New("the rule set holds a pass rule; nothing was loaded")
		}
	}
	return nil
}

// checkDir checks Dir: an absolute, clean path to a real folder (no link),
// and as root owned by root and closed to writes by the group and others.
// With create set, a missing folder is made (0700) when its parent passes the
// same check. Without it a missing folder is fine.
func (p PF) checkDir(create bool) error {
	if p.Dir == "" || !filepath.IsAbs(p.Dir) || filepath.Clean(p.Dir) != p.Dir {
		return errors.New("the firewall folder is not an absolute path")
	}
	err := checkFolder(p.Dir)
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !create {
		return nil
	}
	if err := checkFolder(filepath.Dir(p.Dir)); err != nil {
		return err
	}
	if err := os.Mkdir(p.Dir, 0o700); err != nil {
		return fmt.Errorf("the firewall folder could not be made: %w", err)
	}
	return checkFolder(p.Dir)
}

func checkFolder(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return err
		}
		return fmt.Errorf("the firewall folder could not be read: %w", err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a folder", path)
	}
	if isRoot() {
		sys, ok := fi.Sys().(*syscall.Stat_t)
		if !ok || sys.Uid != 0 {
			return fmt.Errorf("%s is not owned by root", path)
		}
		if fi.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("%s can be written by the group or others", path)
		}
	}
	return nil
}

// write puts b in Dir/name: a new temporary file (O_EXCL, O_NOFOLLOW, 0600),
// flushed to disk, then renamed over the name. A link at the name is replaced,
// never followed.
func (p PF) write(name string, b []byte) error {
	path := filepath.Join(p.Dir, name)
	tmp := filepath.Join(p.Dir, "."+name+"."+NewID()+".tmp")
	fail := func(err error) error { return fmt.Errorf("the file %s could not be written: %w", name, err) }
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
	if d, err := os.Open(p.Dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}

func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("the file %s could not be removed: %w", filepath.Base(path), err)
	}
	return nil
}

// run runs one argument list and turns a failure into an error that starts
// with what, in plain words.
func (p PF) run(ctx context.Context, args []string, what string) error {
	_, _, err := p.runOut(ctx, args, what)
	return err
}

func (p PF) runOut(ctx context.Context, args []string, what string) (string, string, error) {
	if p.Runner == nil {
		return "", "", errors.New(what + ": pfctl cannot be run")
	}
	stdout, stderr, exit, err := p.Runner.Run(ctx, args)
	return result(stdout, stderr, exit, err, what)
}

// diskRefused says that a write or removal failed because the disk is full or
// cannot be written.
func diskRefused(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) || errors.Is(err, syscall.EROFS) ||
		errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EIO)
}

// result turns one run of pfctl into its output or an error in plain words.
func result(stdout, stderr string, exit int, err error, what string) (string, string, error) {
	if err != nil {
		return stdout, stderr, errors.New(what + ": " + clean(err.Error()))
	}
	if exit != 0 {
		d := clean(firstLine(stderr))
		if d == "" {
			d = "pfctl ended with status " + strconv.Itoa(exit)
		}
		return stdout, stderr, errors.New(what + ": " + d)
	}
	return stdout, stderr, nil
}

func firstLine(s string) string {
	s = strings.TrimLeft(s, "\r\n")
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}

// clean removes control and format characters and invalid bytes and cuts the text at
// maxDetail bytes, on a character boundary.
func clean(s string) string {
	var sb strings.Builder
	for _, r := range s {
		if r == utf8.RuneError || datafile.DropsRune(r) {
			continue
		}
		if sb.Len()+utf8.RuneLen(r) > maxDetail {
			break
		}
		sb.WriteRune(r)
	}
	return strings.TrimSpace(sb.String())
}
