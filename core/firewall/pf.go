package firewall

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// The pf engine (design section 3 and 10). It writes the rule set to files in
// a folder only root can write and hands pfctl the names of those files:
// owner.Run gives a program no standard input. Every argument list is built
// here from constants and from a file name this package made.

// Anchor is the pf anchor that holds Preen's rules. The stock /etc/pf.conf
// already loads every anchor under com.apple.
const Anchor = "com.apple/250.Preen"

// The files Apply writes in PF.Dir.
const (
	anchorFile = "anchor.conf"
	tokenFile  = "token"
	tableExt   = ".table"
)

// maxAnchorLines is the most lines the anchor text may have.
const maxAnchorLines = 4096

// maxDetail is the most bytes of pfctl's error text an error carries.
const maxDetail = 200

// maxTokenFile is the largest token file State reads.
const maxTokenFile = 64

// Runner runs /sbin/pfctl with one of the fixed argument lists of this file.
// Exit 0 is success. An error means pfctl did not run to its end.
type Runner interface {
	Run(ctx context.Context, args []string) (stdout, stderr string, exit int, err error)
}

// PF loads Preen's rule set into pf.
type PF struct {
	Runner Runner
	// Dir is a folder only root can write; the helper passes
	// "/Library/Application Support/Preen/firewall".
	Dir string
}

// bootID names this start of the Mac: the second the kernel started. pf
// forgets every enable reference at a restart, so a token counts only with
// the boot it was given in.
var bootID = func() (string, error) {
	tv, err := unix.SysctlTimeval("kern.boottime")
	if err != nil {
		return "", fmt.Errorf("the start time of the Mac could not be read: %w", err)
	}
	return strconv.FormatInt(int64(tv.Sec), 10), nil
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

func flushArgs() []string { return []string{"-a", Anchor, "-F", "all"} }

func releaseArgs(token string) []string { return []string{"-X", token} }

// Apply loads the tables and the anchor, and turns pf on when Preen holds no
// enable reference yet. An Output with no anchor (the firewall is off) clears.
// The first failure stops it; nothing is run when a check of the content, the
// folder or the token file fails.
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
	if err := p.checkDir(true); err != nil {
		return err
	}
	st, err := p.State()
	if err != nil {
		return err
	}
	for _, name := range tableNames {
		if err := p.write(name+tableExt, []byte(tables[name])); err != nil {
			return err
		}
	}
	if err := p.write(anchorFile, []byte(out.Anchor)); err != nil {
		return err
	}
	for _, name := range tableNames {
		if err := p.run(ctx, tableArgs(filepath.Join(p.Dir, name+tableExt), name), "the block table could not be loaded"); err != nil {
			return err
		}
	}
	if err := p.run(ctx, anchorArgs(filepath.Join(p.Dir, anchorFile)), "the rules could not be loaded; the earlier rules still apply"); err != nil {
		return err
	}
	if st.Token != "" {
		return nil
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
	if err := p.write(tokenFile, []byte(tok+" "+boot+"\n")); err != nil {
		// A reference that is not written down could never be given back.
		if rerr := p.run(ctx, releaseArgs(tok), "pf could not be given back"); rerr != nil {
			return fmt.Errorf("%w; %v", err, rerr)
		}
		return err
	}
	return runErr
}

// Clear flushes the anchor and releases the enable reference Preen holds. The
// token file is removed only when pf took the release. Then the files Apply
// wrote are removed.
func (p PF) Clear(ctx context.Context) error {
	if err := p.checkDir(false); err != nil {
		return err
	}
	if err := p.run(ctx, flushArgs(), "the rules could not be removed"); err != nil {
		return err
	}
	st, err := p.State()
	if err != nil {
		return err
	}
	if st.Token != "" {
		if err := p.run(ctx, releaseArgs(st.Token), "pf could not be given back"); err != nil {
			return err
		}
	}
	for _, name := range []string{tokenFile, TableOut + tableExt, TableIn + tableExt, anchorFile} {
		if err := removeFile(filepath.Join(p.Dir, name)); err != nil {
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
	if len(b) > maxTokenFile || !ok || !validToken(tok) || !validToken(boot) {
		return st, errors.New("the pf token file does not hold a token; it was not used")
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
		if r == utf8.RuneError || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		if sb.Len()+utf8.RuneLen(r) > maxDetail {
			break
		}
		sb.WriteRune(r)
	}
	return strings.TrimSpace(sb.String())
}
