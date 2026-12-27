// Package codesig reads who signed a program or a bundle and whether the
// signature still checks out on disk. It only reads: it never changes a
// signature, an attribute or a quarantine flag, and it starts no program (no
// codesign). The calls into the Security framework are behind a seam, so tests
// never touch the real framework except in one test that reads this Mac's own
// programs.
package codesig

import (
	"context"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// Kind is how a program or bundle is signed.
type Kind string

const (
	Apple       Kind = "apple"        // anchored in Apple's own root
	DeveloperID Kind = "developer-id" // a Developer ID certificate
	AppStore    Kind = "app-store"    // the Mac App Store
	AdHoc       Kind = "ad-hoc"       // signed with no identity
	Unsigned    Kind = "unsigned"     // no signature at all
	Broken      Kind = "broken"       // a signature that does not verify
	Unknown     Kind = "unknown"      // not read, or signed in a way not named here
)

// Bounds. One program is read at a time; a snapshot reads at most MaxPerSnapshot
// programs and answers Unknown for the rest. A program file larger than
// MaxProgramBytes is not read.
const (
	PerProgramTimeout = 2 * time.Second
	MaxPerSnapshot    = 200
	MaxProgramBytes   = 512 << 20
	// StrictTimeout bounds one VerifyStrict.
	StrictTimeout = 5 * time.Minute
)

var (
	ErrLink       = errors.New("codesig: the path is a link")
	ErrNotFile    = errors.New("codesig: the path is not a regular file")
	ErrNotDir     = errors.New("codesig: the bundle is not a folder")
	ErrTooLarge   = errors.New("codesig: the program is larger than the bound")
	ErrBudget     = errors.New("codesig: this snapshot has read as many programs as it may")
	ErrBusy       = errors.New("codesig: an earlier read is still running")
	ErrTimeout    = errors.New("codesig: the signature check took too long")
	ErrChanged    = errors.New("codesig: the path changed during the check")
	ErrNotDarwin  = errors.New("codesig: signatures are read on macOS only")
	ErrBadRequest = errors.New("codesig: the path is empty or not absolute")
)

// Facts are the signing facts of one program or bundle.
type Facts struct {
	Kind       Kind   `json:"signature"`
	SignedBy   string `json:"signed_by,omitempty"` // organisation of the leaf certificate
	Identifier string `json:"identifier,omitempty"`
	CDHash     string `json:"cdhash,omitempty"` // hex of the code directory hash
	Valid      bool   `json:"valid"`            // the signature verifies on disk
	// team is for the root record only (Team). It is a pointer so that fmt,
	// which cannot call String on a value held in an unexported field, prints
	// an address and not the id; json ignores it as unexported.
	team *string
}

// Team is the team id of the signature. The root record and the row of a
// plug-in call it.
func (f Facts) Team() string {
	if f.team == nil {
		return ""
	}
	return *f.team
}

func teamPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// String is the form that is safe to log: no team id.
func (f Facts) String() string {
	return fmt.Sprintf("signature=%s signed_by=%q identifier=%q valid=%t", f.Kind, f.SignedBy, f.Identifier, f.Valid)
}

// GoString keeps %#v from printing the team id.
func (f Facts) GoString() string { return "codesig.Facts{" + f.String() + "}" }

// Info is what one Security framework read returns. The seam fills it; Go
// decides the kind from it.
type Info struct {
	Status     int32 // result of the validity check: 0 valid, else the OSStatus
	Adhoc      bool  // the signature flags say ad hoc
	Apple      bool  // meets "anchor apple"
	AppStore   bool  // meets the Mac App Store requirement
	DeveloperI bool  // meets the Developer ID requirement
	Identifier string
	team       *string // see Facts
	CDHash     []byte
	Leaf       []byte // DER of the leaf certificate, may be empty
}

// String is the form that is safe to log: no team id and no raw bytes.
func (i Info) String() string {
	return fmt.Sprintf("status=%d identifier=%q", i.Status, i.Identifier)
}

// GoString keeps %#v from printing the team id.
func (i Info) GoString() string { return "codesig.Info{" + i.String() + "}" }

// OSStatus values of the validity check that the kind depends on.
const (
	StatusUnsigned     int32 = -67062 // errSecCSUnsigned
	StatusBadFormat    int32 = -67049 // errSecCSBadObjectFormat: not code
	StatusNotSupported int32 = -67063 // errSecCSNotSupported
)

// Reader is the seam: one read of one path. deep asks for the resources to be
// validated too. A non-nil error is a framework failure (the path could not be
// opened as code, a call failed), not a verdict on the signature.
type Reader func(path string, deep bool) (Info, error)

// Checker reads signing facts with the bounds. One Checker is one snapshot.
type Checker struct {
	busy    chan struct{} // one slot; only the reader goroutine gives it back
	read    Reader
	timeout time.Duration
	left    int
	maxFile int64
	// VerifyStrict has its own slot, reader and bound: a long check of a new
	// app neither waits for a snapshot nor spends its budget.
	strictBusy    chan struct{}
	strictRead    Reader
	strictTimeout time.Duration
}

// New returns a Checker over the real Security framework with the design's
// bounds.
func New() *Checker { return newWith(realReader, PerProgramTimeout, MaxPerSnapshot, MaxProgramBytes) }

// newWith is New with a seam and other bounds (tests).
func newWith(r Reader, timeout time.Duration, perSnapshot int, maxFile int64) *Checker {
	return &Checker{busy: make(chan struct{}, 1), read: r, timeout: timeout, left: perSnapshot, maxFile: maxFile,
		strictBusy: make(chan struct{}, 1), strictRead: realStrict, strictTimeout: StrictTimeout}
}

// Program reads the facts of one program file. A path inside an app bundle is
// checked as part of that bundle. Resources are not validated.
func (c *Checker) Program(path string) (Facts, error) { return c.program(path, false) }

// Bundle reads the facts of a bundle (a folder), resources not validated.
func (c *Checker) Bundle(path string) (Facts, error) { return c.bundle(path, false) }

// VerifyBundle is Bundle with the resources validated too: the check after a
// Restore.
func (c *Checker) VerifyBundle(path string) (Facts, error) { return c.bundle(path, true) }

// VerifyStrict checks a bundle as Gatekeeper does: strict, every nested
// program, every file, all processors. It takes up to StrictTimeout, the wait
// for an earlier check included. When it is cancelled or runs out of time the
// framework call goes on, and keeps the slot until it returns.
func (c *Checker) VerifyStrict(ctx context.Context, path string) (Facts, error) {
	if err := cleanAbs(path); err != nil {
		return unknown(), err
	}
	before, err := lookChain(path)
	if err != nil {
		return unknown(), err
	}
	if !before.isDir() {
		return unknown(), ErrNotDir
	}
	if err := ctx.Err(); err != nil {
		return unknown(), err
	}
	limit := time.NewTimer(c.strictTimeout)
	defer limit.Stop()
	// A cancelled check may still hold the slot: waiting beats failing.
	select {
	case c.strictBusy <- struct{}{}:
	case <-limit.C:
		return unknown(), ErrTimeout
	case <-ctx.Done():
		return unknown(), ctx.Err()
	}
	type result struct {
		info Info
		err  error
	}
	// The wait may have been long: the path is looked at again.
	if before, err = lookChain(path); err != nil || !before.isDir() {
		<-c.strictBusy
		return unknown(), ErrChanged
	}
	ch := make(chan result, 1)
	go func() {
		i, e := c.strictRead(path, true)
		ch <- result{i, e}
		<-c.strictBusy
	}()
	select {
	case res := <-ch:
		return answer(path, before, res.info, res.err)
	case <-limit.C:
		return unknown(), ErrTimeout
	case <-ctx.Done():
		return unknown(), ctx.Err()
	}
}

func unknown() Facts { return Facts{Kind: Unknown} }

func (c *Checker) program(path string, deep bool) (Facts, error) {
	if err := cleanAbs(path); err != nil {
		return unknown(), err
	}
	e, err := lookChain(path)
	if err != nil {
		return unknown(), err
	}
	if !e.isRegular() {
		return unknown(), ErrNotFile
	}
	if e.size > c.maxFile {
		return unknown(), ErrTooLarge
	}
	target, te := path, e
	if b := enclosingBundle(path); b != "" {
		// lookChain refused a link anywhere in the path, bundle included.
		if te, err = lookChain(b); err != nil {
			return unknown(), err
		}
		target = b
	}
	return c.run(target, deep, te)
}

func (c *Checker) bundle(path string, deep bool) (Facts, error) {
	if err := cleanAbs(path); err != nil {
		return unknown(), err
	}
	e, err := lookChain(path)
	if err != nil {
		return unknown(), err
	}
	if !e.isDir() {
		return unknown(), ErrNotDir
	}
	return c.run(path, deep, e)
}

// run reads target with the seam. One read is alive at a time: the busy slot
// is taken here and given back only by the reader goroutine when the framework
// call returns, so a read that ran out of time still counts as running. A call
// that finds the slot taken returns ErrBusy and spends none of the budget.
func (c *Checker) run(target string, deep bool, before entry) (Facts, error) {
	select {
	case c.busy <- struct{}{}:
	default:
		return unknown(), ErrBusy
	}
	if c.left <= 0 {
		<-c.busy
		return unknown(), ErrBudget
	}
	c.left--
	type result struct {
		info Info
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		i, e := c.read(target, deep)
		ch <- result{i, e}
		<-c.busy
	}()
	var res result
	select {
	case res = <-ch:
	case <-time.After(c.timeout):
		return unknown(), ErrTimeout
	}
	return answer(target, before, res.info, res.err)
}

// answer turns a read of target into facts, when target is still what it was.
func answer(target string, before entry, i Info, err error) (Facts, error) {
	if err != nil {
		return unknown(), err
	}
	after, err := lookChain(target)
	if err != nil || !before.same(after) {
		return unknown(), ErrChanged
	}
	return classify(i), nil
}

// classify decides the kind from one read.
func classify(i Info) Facts {
	f := Facts{Identifier: i.Identifier, team: i.team, SignedBy: organisation(i.Leaf)}
	if len(i.CDHash) > 0 {
		f.CDHash = hex.EncodeToString(i.CDHash)
	}
	switch {
	case i.Status == StatusUnsigned:
		return Facts{Kind: Unsigned}
	case i.Status == StatusBadFormat || i.Status == StatusNotSupported:
		return unknown()
	case i.Status != 0:
		f.Kind = Broken
		return f
	}
	f.Valid = true
	switch {
	case i.Adhoc:
		f.Kind = AdHoc
		f.SignedBy = ""
	case i.Apple:
		f.Kind = Apple
	case i.AppStore:
		f.Kind = AppStore
	case i.DeveloperI:
		f.Kind = DeveloperID
	default:
		f.Kind = Unknown
	}
	return f
}

// organisation is the organisation of a certificate, as the certificate gives it.
func organisation(der []byte) string {
	if len(der) == 0 {
		return ""
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil || len(cert.Subject.Organization) == 0 {
		return ""
	}
	return cert.Subject.Organization[0]
}

func cleanAbs(p string) error {
	if p == "" || !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return ErrBadRequest
	}
	return nil
}

// enclosingBundle returns the innermost ".app" folder that is followed by
// "Contents" and holds path, or "". A login item inside an app is its own
// bundle.
func enclosingBundle(path string) string {
	parts := strings.Split(path, string(filepath.Separator))
	for i := len(parts) - 3; i >= 0; i-- {
		if strings.HasSuffix(parts[i], ".app") && parts[i+1] == "Contents" {
			return strings.Join(parts[:i+1], string(filepath.Separator))
		}
	}
	return ""
}
